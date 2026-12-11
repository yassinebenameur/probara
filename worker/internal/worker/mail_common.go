package worker

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yassinebenameur/probara/shared/models"
	"github.com/yassinebenameur/probara/shared/tlscert"
)

// Mail server checks (smtp, imap, pop3) share this engine: dial through
// dialGuard, optional implicit TLS, the greeting, the capability exchange, an
// in-band TLS upgrade, an optional login, and a polite goodbye. A check never
// sends mail, never selects a mailbox and never retrieves or deletes a
// message; it leaves nothing on the server. Each protocol supplies its
// commands through mailProtocol (smtp_checker.go, imap_checker.go,
// pop3_checker.go).
//
// Safety rules every protocol inherits from here:
//   - credentials are only written on a TLS channel, or on a cleartext one
//     the operator allowed twice (security none + allow_plaintext_auth);
//     shared/models.MailServerConfig.Validate refuses anything else, and
//     login re-checks it before a byte is sent;
//   - with starttls, a server that does not advertise the upgrade fails the
//     check: the session never falls back to cleartext;
//   - server lines are capped (mailMaxLineBytes) and so is everything read
//     (mailMaxReadBytes), and every read and write runs under the check's
//     deadline, so a silent or flooding server cannot hold a worker;
//   - server text that reaches a result is stripped of control characters,
//     capped, and has the password (and its base64 forms) replaced by ***.

const (
	mailMaxLineBytes       = 8192
	mailMaxReadBytes       = 64 << 10
	mailBannerMaxBytes     = 256
	mailMaxCapabilities    = 64
	mailCapabilityMaxBytes = 128
	mailServerTextMaxRunes = 200
	// mailGoodbyeBudget caps the polite QUIT/LOGOUT: it never extends the
	// check past its deadline and never waits long for a reply nobody reads.
	mailGoodbyeBudget = 2 * time.Second
)

// errMailPolicy marks a refusal by the checker itself (never sending
// credentials in cleartext): an error result, not a statement about the
// server's health.
var errMailPolicy = errors.New("mail check policy")

// mailMetrics is recorded under metrics_data.<type> (smtp, imap or pop3).
// The certificate sits at <type>.tls, where shared/tlscert finds it.
type mailMetrics struct {
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Security string `json:"security,omitempty"`
	// Banner is the server greeting, capped at mailBannerMaxBytes.
	Banner string `json:"banner,omitempty"`
	// Capabilities are the last capability list the server sent (after the
	// TLS upgrade when there was one), capped.
	Capabilities []string `json:"capabilities,omitempty"`
	TLSVersion   string   `json:"tls_version,omitempty"`
	// TLS is the server certificate and its chain's earliest expiry,
	// recorded under tls_skip_verify too.
	TLS *tlscert.Info `json:"tls,omitempty"`
	// Authenticated is set only when a login was attempted.
	Authenticated *bool `json:"authenticated,omitempty"`
	// Preauth is an IMAP server that greeted with PREAUTH (no login needed
	// or possible on this connection).
	Preauth          bool     `json:"preauth,omitempty"`
	ConnectMs        int64    `json:"connect_ms"`
	GreetingMs       *int64   `json:"greeting_ms,omitempty"`
	TLSMs            *int64   `json:"tls_ms,omitempty"`
	AuthMs           *int64   `json:"auth_ms,omitempty"`
	AssertionsFailed []string `json:"assertions_failed,omitempty"`
}

// mailProtocol is one protocol's side of the session.
type mailProtocol interface {
	// startTLSVerb names the upgrade command in messages (STARTTLS, STLS).
	startTLSVerb() string
	// greeting reads the server greeting and returns the banner text.
	greeting(s *mailSession, m *mailMetrics) (string, error)
	// capabilities asks for the capability list.
	capabilities(s *mailSession) ([]string, error)
	// offersStartTLS reports whether the upgrade may be attempted.
	offersStartTLS(caps []string) bool
	// startTLS sends the upgrade command and reads its go-ahead.
	startTLS(s *mailSession) error
	// login authenticates. attempted is false when the protocol had no login
	// to perform (an IMAP PREAUTH greeting).
	login(s *mailSession, caps []string, username, password string) (attempted bool, err error)
	// goodbye ends the session politely; its errors are ignored.
	goodbye(s *mailSession)
}

// mailSession is the connection a check talks over: the raw or TLS conn, a
// line reader capped at mailMaxLineBytes, and the counters behind the caps.
type mailSession struct {
	conn     net.Conn
	r        *bufio.Reader
	deadline time.Time
	timeout  time.Duration
	read     int
	secure   bool
	// broken is set once a read or write failed (timeout, cap, closed
	// connection): the session is out of step and gets no goodbye.
	broken bool
	// secrets are redacted from every piece of server text kept in a result.
	secrets []string
}

func newMailSession(conn net.Conn, deadline time.Time, timeout time.Duration) *mailSession {
	return &mailSession{conn: conn, r: bufio.NewReaderSize(conn, mailMaxLineBytes), deadline: deadline, timeout: timeout}
}

// readLine reads one CRLF- (or LF-) terminated line, without the terminator.
func (s *mailSession) readLine(step string) (string, error) {
	if err := s.conn.SetReadDeadline(s.deadline); err != nil {
		return "", s.ioError(step, err)
	}
	line, err := s.r.ReadSlice('\n')
	s.read += len(line)
	if errors.Is(err, bufio.ErrBufferFull) {
		s.broken = true
		return "", fmt.Errorf("%s: server line exceeds %d bytes", step, mailMaxLineBytes)
	}
	if s.read > mailMaxReadBytes {
		s.broken = true
		return "", fmt.Errorf("%s: server sent more than %d bytes", step, mailMaxReadBytes)
	}
	if err != nil {
		return "", s.ioError(step, err)
	}
	return strings.TrimRight(string(line), "\r\n"), nil
}

// discard reads and drops n bytes (an IMAP literal), within the read cap.
func (s *mailSession) discard(step string, n int) error {
	if n < 0 || s.read+n > mailMaxReadBytes {
		s.broken = true
		return fmt.Errorf("%s: server sent more than %d bytes", step, mailMaxReadBytes)
	}
	if err := s.conn.SetReadDeadline(s.deadline); err != nil {
		return s.ioError(step, err)
	}
	got, err := io.CopyN(io.Discard, s.r, int64(n))
	s.read += int(got)
	if err != nil {
		return s.ioError(step, err)
	}
	return nil
}

// write sends raw bytes. Errors never quote what was written, so a write of
// a credential cannot leak it.
func (s *mailSession) write(step, data string) error {
	if err := s.conn.SetWriteDeadline(s.deadline); err != nil {
		return s.ioError(step, err)
	}
	if _, err := io.WriteString(s.conn, data); err != nil {
		return s.ioError(step, err)
	}
	return nil
}

// writeLine sends one command line, CRLF appended.
func (s *mailSession) writeLine(step, line string) error {
	return s.write(step, line+"\r\n")
}

func (s *mailSession) ioError(step string, err error) error {
	s.broken = true
	var netErr net.Error
	switch {
	case errors.As(err, &netErr) && netErr.Timeout():
		return fmt.Errorf("%s: timed out (check timeout %s)", step, s.timeout)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("%s: server closed the connection", step)
	default:
		return fmt.Errorf("%s: %s", step, s.text(err.Error()))
	}
}

// text makes server-originated (or error) text safe to keep in a result:
// control characters and invalid UTF-8 removed, secrets replaced by ***,
// capped at mailServerTextMaxRunes.
func (s *mailSession) text(raw string) string {
	return truncateRunes(s.clean(raw), mailServerTextMaxRunes)
}

// clean redacts before and after sanitizing: a password holding a TAB or a
// control character matches only the raw text, and an echo whose control
// characters the server mangled matches only the sanitized one (the secret
// list carries both spellings).
func (s *mailSession) clean(raw string) string {
	return strings.TrimSpace(s.redact(mailSanitize(s.redact(raw))))
}

func (s *mailSession) redact(v string) string {
	for _, secret := range s.secrets {
		v = strings.ReplaceAll(v, secret, "***")
	}
	return v
}

// mailSanitize drops control characters (TAB becomes a space) and invalid
// UTF-8.
func mailSanitize(raw string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r == utf8.RuneError || unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
}

// truncateBytes keeps at most limit bytes of s, cut on a rune boundary.
func truncateBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// keepCapabilities cleans and caps a capability list for the result.
func (s *mailSession) keepCapabilities(caps []string) []string {
	var out []string
	for _, c := range caps {
		if len(out) == mailMaxCapabilities {
			break
		}
		if c = truncateBytes(s.clean(c), mailCapabilityMaxBytes); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// upgradeTLS runs the TLS handshake on the session's connection and swaps
// the reader onto it. A server that sent bytes after its go-ahead and before
// the handshake is refused: those bytes were never protected, and reading
// them as TLS-era replies is the classic STARTTLS injection.
func (s *mailSession) upgradeTLS(ctx context.Context, step string, cfg *tls.Config) (tls.ConnectionState, error) {
	if s.r.Buffered() > 0 {
		s.broken = true
		return tls.ConnectionState{}, fmt.Errorf("%s: server sent data before the TLS handshake", step)
	}
	if err := s.conn.SetDeadline(s.deadline); err != nil {
		return tls.ConnectionState{}, s.ioError(step, err)
	}
	tlsConn := tls.Client(s.conn, cfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		s.broken = true
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return tls.ConnectionState{}, fmt.Errorf("%s: TLS handshake timed out (check timeout %s)", step, s.timeout)
		}
		return tls.ConnectionState{}, fmt.Errorf("%s: TLS handshake: %s", step, s.text(err.Error()))
	}
	s.conn = tlsConn
	s.r = bufio.NewReaderSize(tlsConn, mailMaxLineBytes)
	s.secure = true
	return tlsConn.ConnectionState(), nil
}

// mailCredentialSecrets is every spelling of the password a server could
// echo back, longest first so no shorter form leaves part of a longer one:
// as sent (POP3 PASS, an IMAP literal), inside an IMAP quoted string (\ and "
// escaped), base64-encoded alone (AUTH LOGIN) or inside SASL PLAIN, and each
// of those as mailSanitize leaves it. A form that is only whitespace once
// sanitized is left out: redacting every space would protect nothing.
func mailCredentialSecrets(username, password string) []string {
	if password == "" {
		return nil
	}
	enc := base64.StdEncoding
	quoted := imapQuote(password)
	wire := []string{
		password,
		quoted[1 : len(quoted)-1],
		enc.EncodeToString([]byte(password)),
		enc.EncodeToString([]byte("\x00" + username + "\x00" + password)),
	}
	seen := map[string]bool{}
	var forms []string
	for _, w := range wire {
		for _, form := range []string{w, mailSanitize(w)} {
			if strings.TrimSpace(form) == "" || seen[form] {
				continue
			}
			seen[form] = true
			forms = append(forms, form)
		}
	}
	sort.SliceStable(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	return forms
}

func elapsedMs(since time.Time) *int64 {
	ms := time.Since(since).Milliseconds()
	return &ms
}

// runMailCheck performs one mail server check of kind with cfg (already
// validated) and the protocol's commands.
func runMailCheck(ctx context.Context, kind models.MonitorType, cfg models.MailServerConfig, timeoutSeconds int,
	blockPrivateIPs bool, allowedCIDRs []*net.IPNet, proto mailProtocol) CheckResult {
	timeout := time.Duration(timeoutSeconds) * time.Second
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline, _ := checkCtx.Deadline()

	host := strings.TrimSpace(cfg.Host)
	port := cfg.EffectivePort(kind)
	metrics := &mailMetrics{Host: host, Port: port, Security: cfg.Security}
	tlsCfg := &tls.Config{ServerName: cfg.ServerName(), InsecureSkipVerify: cfg.TLSSkipVerify}

	start := time.Now()
	guard := newDialGuard(blockPrivateIPs, allowedCIDRs, timeout)
	conn, err := guard.DialContext(checkCtx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		latencyMs := time.Since(start).Milliseconds()
		errMsg := fmt.Sprintf("connect: %s: %v", tcpErrorReason(err), err)
		// A blocked connection is a checker-policy problem (error), not a
		// statement about the target's health (failure).
		status := "failure"
		if isSSRFBlocked(err) {
			status = "error"
		}
		return CheckResult{Status: status, ErrorMessage: &errMsg, LatencyMs: &latencyMs}
	}
	metrics.ConnectMs = time.Since(start).Milliseconds()
	s := newMailSession(conn, deadline, timeout)
	if cfg.HasCredentials() {
		s.secrets = mailCredentialSecrets(cfg.Username, cfg.Password)
	}
	// A cancelled parent (worker shutdown) unblocks any read or write now.
	stop := context.AfterFunc(checkCtx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer func() {
		stop()
		s.conn.Close()
	}()

	recordTLS := func(state tls.ConnectionState, began time.Time) {
		metrics.TLSMs = elapsedMs(began)
		metrics.TLSVersion = tlsVersionName(state.Version)
		metrics.TLS = tlscert.FromConnectionState(state, tlsCfg.ServerName, time.Now())
	}
	finish := func(status string, errMsg *string) CheckResult {
		latencyMs := time.Since(start).Milliseconds()
		if !s.broken && checkCtx.Err() == nil {
			s.deadline = earliest(deadline, time.Now().Add(mailGoodbyeBudget))
			proto.goodbye(s)
		}
		metricsJSON, _ := json.Marshal(map[string]*mailMetrics{string(kind): metrics})
		return CheckResult{Status: status, ErrorMessage: errMsg, LatencyMs: &latencyMs, MetricsData: metricsJSON}
	}
	fail := func(err error) CheckResult {
		msg := err.Error()
		status := "failure"
		if errors.Is(err, errMailPolicy) {
			status = "error"
		}
		return finish(status, &msg)
	}

	if cfg.Security == models.MailSecurityTLS {
		began := time.Now()
		state, err := s.upgradeTLS(checkCtx, "tls", tlsCfg)
		if err != nil {
			return fail(err)
		}
		recordTLS(state, began)
	}

	greetingStart := time.Now()
	banner, err := proto.greeting(s, metrics)
	if banner != "" {
		metrics.Banner = truncateBytes(s.clean(banner), mailBannerMaxBytes)
	}
	if err != nil {
		return fail(err)
	}
	metrics.GreetingMs = elapsedMs(greetingStart)

	caps, err := proto.capabilities(s)
	metrics.Capabilities = s.keepCapabilities(caps)
	if err != nil {
		return fail(err)
	}

	if cfg.Security == models.MailSecurityStartTLS {
		verb := proto.startTLSVerb()
		if !proto.offersStartTLS(caps) {
			return fail(fmt.Errorf("%s not advertised", verb))
		}
		began := time.Now()
		if err := proto.startTLS(s); err != nil {
			return fail(err)
		}
		state, err := s.upgradeTLS(checkCtx, verb, tlsCfg)
		if err != nil {
			return fail(err)
		}
		recordTLS(state, began)
		// Capabilities change once the channel is protected (AUTH appears,
		// LOGINDISABLED goes): ask again, as the RFCs require.
		caps, err = proto.capabilities(s)
		metrics.Capabilities = s.keepCapabilities(caps)
		if err != nil {
			return fail(err)
		}
	}

	if cfg.HasCredentials() {
		if !s.secure && !(cfg.Security == models.MailSecurityNone && cfg.AllowPlaintextAuth) {
			return fail(fmt.Errorf("%w: refusing to send credentials over a cleartext connection", errMailPolicy))
		}
		began := time.Now()
		attempted, err := proto.login(s, caps, cfg.Username, cfg.Password)
		if attempted {
			metrics.AuthMs = elapsedMs(began)
			ok := err == nil
			metrics.Authenticated = &ok
		}
		if err != nil {
			return fail(err)
		}
	}

	// A certificate inside the tls_min_days_valid window does NOT fail the
	// check: the alerter reads the recorded expiry (shared/tlscert) and opens
	// a tls_expiry alert, as for tcp. Only a handshake that yielded no
	// certificate fails, since the threshold could never be evaluated.
	if cfg.TLSMinDaysValid != nil && (metrics.TLS == nil || metrics.TLS.DaysUntilExpiry == nil) {
		const assertion = "tls: missing certificate info"
		metrics.AssertionsFailed = append(metrics.AssertionsFailed, assertion)
		msg := assertion
		return finish("failure", &msg)
	}
	return finish("success", nil)
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// hasCapability reports whether caps holds name as its first word,
// case-insensitively (SMTP EHLO keywords, IMAP and POP3 capabilities).
func hasCapability(caps []string, name string) bool {
	for _, c := range caps {
		if word, _, _ := strings.Cut(strings.TrimSpace(c), " "); strings.EqualFold(word, name) {
			return true
		}
	}
	return false
}
