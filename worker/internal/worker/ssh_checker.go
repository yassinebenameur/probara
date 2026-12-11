package worker

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	"github.com/yassinebenameur/probara/shared/models"
)

// SSHChecker implements Checker for SSH servers: TCP connect through the dial
// guard, the SSH version exchange and key exchange, and optionally a login.
// It records the server's version string and host key, enforces a pinned
// host key, and never opens a session, runs a command, requests a subsystem
// or forwards anything: a successful login is closed straight away.
type SSHChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewSSHChecker creates a new SSH checker.
func NewSSHChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *SSHChecker {
	return &SSHChecker{blockPrivateIPs: blockPrivateIPs, allowedCIDRs: allowedCIDRs}
}

// sshMetrics lands in check_results.metrics_data under "ssh". It never holds
// a credential; authenticated, auth_method and auth_ms are set only when a
// login was attempted.
type sshMetrics struct {
	ServerVersion string `json:"server_version,omitempty"`
	HostKeyType   string `json:"host_key_type,omitempty"`
	HostKeySHA256 string `json:"host_key_sha256,omitempty"`
	Authenticated *bool  `json:"authenticated,omitempty"`
	AuthMethod    string `json:"auth_method,omitempty"`
	KexMs         *int64 `json:"kex_ms,omitempty"`
	AuthMs        *int64 `json:"auth_ms,omitempty"`
}

type sshMetricsEnvelope struct {
	SSH *sshMetrics `json:"ssh"`
}

// errSSHKexOnly ends a credential-less check inside the host key callback,
// once the key exchange is verified: the client never asks for the
// ssh-userauth service, so the server sees no login attempt at all (a
// "none" attempt is logged as "Invalid user …" and trips fail2ban).
var errSSHKexOnly = errors.New("ssh: key exchange only")

// sshHostKeyAlgorithms is OpenSSH's client preference order without the
// host certificate algorithms. The pinned fingerprint is the key ssh-keygen
// and known_hosts show (ed25519 first on a stock server); x/crypto's default
// prefers certificates, then ECDSA and RSA, and a certificate's fingerprint
// changes on every re-sign. ssh-rsa (SHA-1) stays last for old servers: it
// signs with the same RSA key, so the fingerprint is the same.
var sshHostKeyAlgorithms = []string{
	ssh.KeyAlgoED25519,
	ssh.KeyAlgoECDSA256,
	ssh.KeyAlgoECDSA384,
	ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoSKED25519,
	ssh.KeyAlgoSKECDSA256,
	ssh.KeyAlgoRSASHA512,
	ssh.KeyAlgoRSASHA256,
	ssh.KeyAlgoRSA,
}

// sshHostKeyChangedError is a host key that differs from the pinned one.
type sshHostKeyChangedError struct {
	expected, got string
}

func (e *sshHostKeyChangedError) Error() string {
	return fmt.Sprintf("host key changed: expected %s, got %s", e.expected, e.got)
}

// Check performs the SSH check.
func (c *SSHChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.SSHMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		return sshErrorResult("config: failed to unmarshal ssh config", nil)
	}
	if err := config.Validate(); err != nil {
		return sshErrorResult("config: "+err.Error(), nil)
	}
	var pinned string
	if strings.TrimSpace(config.HostKeySHA256) != "" {
		pinned, _ = models.NormalizeSSHHostKeyFingerprint(config.HostKeySHA256)
	}

	login := config.HasCredentials()
	var auth []ssh.AuthMethod
	authMethod := ""
	if login {
		if config.Password != "" {
			auth = []ssh.AuthMethod{ssh.Password(config.Password)}
			authMethod = "password"
		} else {
			signer, err := parseSSHPrivateKey(config.PrivateKey, config.PrivateKeyPassphrase)
			if err != nil {
				return sshErrorResult(err.Error(), nil)
			}
			auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
			authMethod = "publickey"
		}
	}

	timeout := time.Duration(timeoutSeconds) * time.Second
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	host := strings.TrimSpace(config.Host)
	address := net.JoinHostPort(host, strconv.Itoa(config.EffectivePort()))
	guard := newDialGuard(c.blockPrivateIPs, c.allowedCIDRs, timeout)

	startTime := time.Now()
	rawConn, err := guard.DialContext(checkCtx, "tcp", address)
	if err != nil {
		latencyMs := time.Since(startTime).Milliseconds()
		errMsg := fmt.Sprintf("%s: %v", tcpErrorReason(err), err)
		// A blocked connection is a checker-policy problem (error), not a
		// statement about the target's health (failure).
		status := "failure"
		if isSSRFBlocked(err) {
			status = "error"
		}
		return CheckResult{Status: status, ErrorMessage: &errMsg, LatencyMs: &latencyMs}
	}
	conn := &sshVersionSniffer{Conn: rawConn}
	defer conn.Close()
	// x/crypto/ssh has no context: the deadline bounds every read and write
	// of the handshake, and a cancelled parent closes the connection.
	if deadline, ok := checkCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stopClose := context.AfterFunc(checkCtx, func() { _ = conn.Close() })
	defer stopClose()

	metrics := &sshMetrics{}
	var (
		mu       sync.Mutex
		kexAt    time.Time
		pinError error
		allowed  []string
	)
	sshStart := time.Now()
	clientConfig := &ssh.ClientConfig{
		User:              strings.TrimSpace(config.Username),
		Auth:              auth,
		HostKeyAlgorithms: sshHostKeyAlgorithms,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			// Called after the server proved it holds the key (its
			// signature over the exchange hash verified).
			fingerprint := ssh.FingerprintSHA256(key)
			mu.Lock()
			defer mu.Unlock()
			kexAt = time.Now()
			metrics.HostKeyType = key.Type()
			metrics.HostKeySHA256 = fingerprint
			if pinned != "" && fingerprint != pinned {
				pinError = &sshHostKeyChangedError{expected: pinned, got: fingerprint}
				return pinError
			}
			if !login {
				// Stop before the client requests ssh-userauth: no
				// login of any kind reaches the server.
				return errSSHKexOnly
			}
			return nil
		},
		AuthCallback: func(authCtx *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
			mu.Lock()
			allowed = append([]string(nil), authCtx.AllowedMethods...)
			mu.Unlock()
			return nil, nil // the configured method, from Auth
		},
	}

	sshConn, chans, reqs, err := ssh.NewClientConn(conn, address, clientConfig)
	finished := time.Now()
	if sshConn != nil {
		// Nothing is opened or answered: drain what the server might send
		// while the connection closes.
		go ssh.DiscardRequests(reqs)
		go func() {
			for ch := range chans {
				_ = ch.Reject(ssh.Prohibited, "monitoring probe")
			}
		}()
		_ = sshConn.Close()
	}

	latencyMs := time.Since(startTime).Milliseconds()
	mu.Lock()
	metrics.ServerVersion = conn.serverVersion()
	if !kexAt.IsZero() {
		kexMs := kexAt.Sub(sshStart).Milliseconds()
		metrics.KexMs = &kexMs
		if login && pinError == nil {
			authMs := finished.Sub(kexAt).Milliseconds()
			metrics.AuthMs = &authMs
			metrics.AuthMethod = authMethod
			authenticated := err == nil
			metrics.Authenticated = &authenticated
		}
	}
	kexDone := !kexAt.IsZero()
	offered := allowed
	mu.Unlock()

	if err == nil || (!login && errors.Is(err, errSSHKexOnly)) {
		return sshResult("success", latencyMs, metrics, "")
	}

	var changed *sshHostKeyChangedError
	switch {
	case errors.As(err, &changed):
		return sshResult("failure", latencyMs, metrics, changed.Error())
	case sshIsTimeout(err) || checkCtx.Err() != nil:
		stage := "handshake"
		if kexDone {
			stage = "authentication"
		}
		return sshResult("failure", latencyMs, metrics, fmt.Sprintf("timeout: no answer during the SSH %s within %ds", stage, timeoutSeconds))
	case kexDone && login && strings.Contains(err.Error(), "unable to authenticate"):
		if len(offered) > 0 && !slices.Contains(offered, authMethod) {
			return sshResult("failure", latencyMs, metrics, fmt.Sprintf("auth: server does not offer %s authentication (offers: %s)", authMethod, strings.Join(offered, ", ")))
		}
		return sshResult("failure", latencyMs, metrics, fmt.Sprintf("auth: server rejected %s authentication for user %q", authMethod, config.Username))
	default:
		// x/crypto/ssh errors describe the protocol (no credentials ever
		// reach them); the "ssh: handshake failed: " wrapper adds nothing.
		msg := strings.TrimPrefix(err.Error(), "ssh: handshake failed: ")
		return sshResult("failure", latencyMs, metrics, "handshake: "+msg)
	}
}

// parseSSHPrivateKey parses a pasted private key. Its errors are fixed
// messages: a parser error may quote the key material it choked on.
func parseSSHPrivateKey(key, passphrase string) (ssh.Signer, error) {
	pemBytes := []byte(strings.TrimSpace(key))
	var (
		signer ssh.Signer
		err    error
	)
	if passphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase(pemBytes, []byte(passphrase))
		if err != nil && sshKeyNotEncrypted(err) {
			// A passphrase kept from an earlier, encrypted key: the key
			// pasted since has none, so parse it as it is.
			signer, err = ssh.ParsePrivateKey(pemBytes)
		}
	} else {
		signer, err = ssh.ParsePrivateKey(pemBytes)
	}
	if err == nil {
		return signer, nil
	}
	var missing *ssh.PassphraseMissingError
	switch {
	case errors.As(err, &missing):
		return nil, errors.New("config: private_key is passphrase-protected; set private_key_passphrase")
	case errors.Is(err, x509.IncorrectPasswordError), strings.Contains(err.Error(), "decryption"):
		return nil, errors.New("config: private_key_passphrase does not decrypt private_key")
	default:
		return nil, errors.New("config: private_key could not be parsed")
	}
}

// sshKeyNotEncrypted reports x/crypto's refusal to decrypt a key that is not
// encrypted (OpenSSH format, then PEM).
func sshKeyNotEncrypted(err error) bool {
	msg := err.Error()
	return msg == "ssh: key is not password protected" || msg == "ssh: not an encrypted key"
}

// sshIsTimeout reports a read or write that ran into the check deadline.
// x/crypto/ssh flattens some transport errors into text, hence the fallback.
func sshIsTimeout(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "i/o timeout")
}

func sshErrorResult(msg string, latencyMs *int64) CheckResult {
	return CheckResult{Status: "error", ErrorMessage: &msg, LatencyMs: latencyMs}
}

func sshResult(status string, latencyMs int64, metrics *sshMetrics, errMsg string) CheckResult {
	metricsJSON, _ := json.Marshal(sshMetricsEnvelope{SSH: metrics})
	result := CheckResult{Status: status, LatencyMs: &latencyMs, MetricsData: metricsJSON}
	if errMsg != "" {
		result.ErrorMessage = &errMsg
	}
	return result
}

// sshVersionSniffer records the server's identification line ("SSH-2.0-…",
// RFC 4253 §4.2) as it is read, so the version is known whatever happens
// later in the handshake (a changed host key, a refused login). It stops
// looking after the first line starting with "SSH-" or 8 KiB.
type sshVersionSniffer struct {
	net.Conn
	mu      sync.Mutex
	buf     []byte
	version string
	done    bool
}

const sshVersionSniffLimit = 8 << 10

func (s *sshVersionSniffer) Read(p []byte) (int, error) {
	n, err := s.Conn.Read(p)
	if n > 0 {
		s.observe(p[:n])
	}
	return n, err
}

func (s *sshVersionSniffer) observe(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}
	s.buf = append(s.buf, data...)
	for {
		i := strings.IndexByte(string(s.buf), '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(s.buf[:i]), "\r")
		s.buf = s.buf[i+1:]
		if strings.HasPrefix(line, "SSH-") {
			s.version = sanitizeSSHVersion(line)
			s.done = true
			s.buf = nil
			return
		}
	}
	if len(s.buf) > sshVersionSniffLimit {
		s.done = true
		s.buf = nil
	}
}

func (s *sshVersionSniffer) serverVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// sanitizeSSHVersion keeps a server-chosen version string displayable:
// printable characters only, at most 255 bytes (the RFC 4253 limit).
func sanitizeSSHVersion(line string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(line, ""))
	if len(cleaned) > 255 {
		cleaned = strings.ToValidUTF8(cleaned[:255], "")
	}
	return cleaned
}
