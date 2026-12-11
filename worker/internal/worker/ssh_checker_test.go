package worker

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"encoding/pem"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// testSSHServer is an in-process SSH server on 127.0.0.1 that accepts one
// password and one public key, and counts every channel and global request a
// client sends (the checker must send none).
type testSSHServer struct {
	addr     string
	port     int
	hostKey  ssh.Signer
	channels atomic.Int64
	requests atomic.Int64
	logins   atomic.Int64
	// authAttempts counts every ssh-userauth request, "none" included.
	authAttempts atomic.Int64
	wg           sync.WaitGroup
}

const (
	testSSHUser     = "probe"
	testSSHPassword = "s3cret-pw-value"
)

// newTestSSHServer serves an ed25519 host key (srv.hostKey), plus any
// extraHostKeys of other types.
func newTestSSHServer(t *testing.T, authorized ssh.PublicKey, extraHostKeys ...ssh.Signer) *testSSHServer {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostKey, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	srv := &testSSHServer{hostKey: hostKey}
	cfg := &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-OpenSSH_9.6p1 Test-1",
		PasswordCallback: func(meta ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if meta.User() == testSSHUser && string(pw) == testSSHPassword {
				srv.logins.Add(1)
				return nil, nil
			}
			return nil, errTestSSHDenied
		},
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if authorized != nil && meta.User() == testSSHUser && string(key.Marshal()) == string(authorized.Marshal()) {
				srv.logins.Add(1)
				return nil, nil
			}
			return nil, errTestSSHDenied
		},
		AuthLogCallback: func(ssh.ConnMetadata, string, error) {
			srv.authAttempts.Add(1)
		},
	}
	cfg.AddHostKey(hostKey)
	for _, key := range extraHostKeys {
		cfg.AddHostKey(key)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ln.Close()
		srv.wg.Wait()
	})
	srv.addr = ln.Addr().String()
	srv.port = ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			srv.wg.Add(1)
			go func() {
				defer srv.wg.Done()
				defer conn.Close()
				_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
				if err != nil {
					return
				}
				go func() {
					for range reqs {
						srv.requests.Add(1)
					}
				}()
				for ch := range chans {
					srv.channels.Add(1)
					_ = ch.Reject(ssh.Prohibited, "test server")
				}
			}()
		}
	}()
	return srv
}

var errTestSSHDenied = &testSSHError{"denied"}

type testSSHError struct{ s string }

func (e *testSSHError) Error() string { return e.s }

// waitIdle waits until every connection the server accepted has ended, so
// the channel counters are final.
func (s *testSSHServer) waitIdle(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("server connections did not end")
	}
}

func testSSHKeyPair(t *testing.T, passphrase string) (ssh.PublicKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase != "" {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	} else {
		block, err = ssh.MarshalPrivateKey(priv, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return sshPub, string(pem.EncodeToMemory(block))
}

func sshCheckConfig(t *testing.T, fields map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func decodeSSHMetrics(t *testing.T, result CheckResult) sshMetrics {
	t.Helper()
	var envelope struct {
		SSH *sshMetrics `json:"ssh"`
	}
	if err := json.Unmarshal(result.MetricsData, &envelope); err != nil || envelope.SSH == nil {
		t.Fatalf("metrics_data = %s, want an ssh object (%v)", result.MetricsData, err)
	}
	return *envelope.SSH
}

// assertNoSecrets fails when a credential appears anywhere in what the check
// reports.
func assertSSHNoSecrets(t *testing.T, result CheckResult, secrets ...string) {
	t.Helper()
	msg := ""
	if result.ErrorMessage != nil {
		msg = *result.ErrorMessage
	}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(secret), "\n") {
			if len(line) < 8 || strings.HasPrefix(line, "-----") {
				continue
			}
			if strings.Contains(msg, line) || strings.Contains(string(result.MetricsData), line) {
				t.Fatalf("a secret leaked into the result: message %q, metrics %s", msg, result.MetricsData)
			}
		}
	}
}

func sshErrMsg(result CheckResult) string {
	if result.ErrorMessage == nil {
		return ""
	}
	return *result.ErrorMessage
}

func TestSSHChecker_NoCredentialsRecordsBannerAndHostKey(t *testing.T) {
	srv := newTestSSHServer(t, nil)
	result := NewSSHChecker(false, nil).Check(context.Background(),
		sshCheckConfig(t, map[string]any{"host": "127.0.0.1", "port": srv.port}), 5)
	if result.Status != "success" {
		t.Fatalf("status = %s (%s), want success after the key exchange alone", result.Status, sshErrMsg(result))
	}
	m := decodeSSHMetrics(t, result)
	if m.ServerVersion != "SSH-2.0-OpenSSH_9.6p1 Test-1" {
		t.Errorf("server_version = %q", m.ServerVersion)
	}
	if m.HostKeyType != "ssh-ed25519" || m.HostKeySHA256 != ssh.FingerprintSHA256(srv.hostKey.PublicKey()) {
		t.Errorf("host key = %s %s, want ssh-ed25519 %s", m.HostKeyType, m.HostKeySHA256, ssh.FingerprintSHA256(srv.hostKey.PublicKey()))
	}
	if m.KexMs == nil {
		t.Error("kex_ms missing")
	}
	if m.Authenticated != nil || m.AuthMethod != "" || m.AuthMs != nil {
		t.Errorf("auth fields set without a login attempt: %+v", m)
	}
	if !strings.Contains(string(result.MetricsData), `"host_key_sha256":"SHA256:`) {
		t.Errorf("metrics_data = %s", result.MetricsData)
	}
	srv.waitIdle(t)
	// No ssh-userauth request of any method, "none" included: OpenSSH
	// logs a "none" attempt as "Invalid user", which fail2ban bans.
	if srv.logins.Load() != 0 || srv.authAttempts.Load() != 0 {
		t.Errorf("a credential-less check made %d auth attempts (%d logins), want none", srv.authAttempts.Load(), srv.logins.Load())
	}
	if srv.channels.Load() != 0 || srv.requests.Load() != 0 {
		t.Errorf("channels %d, requests %d, want none", srv.channels.Load(), srv.requests.Load())
	}
}

// The checker prefers host key algorithms in OpenSSH's order, so the key it
// records and pins is the ed25519 key ssh-keygen and known_hosts show, not
// the ECDSA or RSA key x/crypto would pick by default.
func TestSSHChecker_PrefersEd25519HostKeyLikeOpenSSH(t *testing.T) {
	ecdsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecdsaSigner, err := ssh.NewSignerFromKey(ecdsaKey)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaSigner, err := ssh.NewSignerFromKey(rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	// The ed25519 key is added first here; order the extra keys so the
	// server's own preference cannot be what decides.
	srv := newTestSSHServer(t, nil, rsaSigner, ecdsaSigner)
	want := ssh.FingerprintSHA256(srv.hostKey.PublicKey())
	result := NewSSHChecker(false, nil).Check(context.Background(),
		sshCheckConfig(t, map[string]any{"host": "127.0.0.1", "port": srv.port, "host_key_sha256": want}), 5)
	if result.Status != "success" {
		t.Fatalf("status = %s (%s), want success with the ed25519 key pinned", result.Status, sshErrMsg(result))
	}
	m := decodeSSHMetrics(t, result)
	if m.HostKeyType != "ssh-ed25519" || m.HostKeySHA256 != want {
		t.Fatalf("negotiated %s %s, want ssh-ed25519 %s", m.HostKeyType, m.HostKeySHA256, want)
	}
}

// A passphrase kept from an earlier, encrypted key must not break a new
// unencrypted key: x/crypto refuses to "decrypt" it, and the checker parses
// it as it is.
func TestSSHChecker_StalePassphraseOnUnencryptedKey(t *testing.T) {
	pub, key := testSSHKeyPair(t, "")
	srv := newTestSSHServer(t, pub)
	result := NewSSHChecker(false, nil).Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "username": testSSHUser,
		"private_key": key, "private_key_passphrase": "left-over-passphrase",
	}), 5)
	if result.Status != "success" {
		t.Fatalf("status = %s (%s), want success", result.Status, sshErrMsg(result))
	}
}

func TestSSHChecker_PasswordLogin(t *testing.T) {
	srv := newTestSSHServer(t, nil)
	checker := NewSSHChecker(false, nil)

	ok := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "username": testSSHUser, "password": testSSHPassword,
	}), 5)
	if ok.Status != "success" {
		t.Fatalf("status = %s (%s), want success", ok.Status, sshErrMsg(ok))
	}
	m := decodeSSHMetrics(t, ok)
	if m.Authenticated == nil || !*m.Authenticated || m.AuthMethod != "password" || m.AuthMs == nil {
		t.Errorf("auth metrics = %+v, want authenticated by password", m)
	}
	assertSSHNoSecrets(t, ok, testSSHPassword)

	const wrong = "wrong-password-value"
	rejected := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "username": testSSHUser, "password": wrong,
	}), 5)
	if rejected.Status != "failure" || !strings.HasPrefix(sshErrMsg(rejected), "auth: server rejected password authentication") {
		t.Fatalf("result = %s %q, want an auth failure", rejected.Status, sshErrMsg(rejected))
	}
	rm := decodeSSHMetrics(t, rejected)
	if rm.Authenticated == nil || *rm.Authenticated || rm.HostKeySHA256 == "" || rm.ServerVersion == "" {
		t.Errorf("metrics = %+v, want authenticated false with the server facts", rm)
	}
	assertSSHNoSecrets(t, rejected, wrong, testSSHPassword)
	srv.waitIdle(t)
	if srv.channels.Load() != 0 || srv.requests.Load() != 0 {
		t.Fatalf("the checker opened %d channels and sent %d global requests, want none", srv.channels.Load(), srv.requests.Load())
	}
}

func TestSSHChecker_PrivateKeyLogin(t *testing.T) {
	authorized, keyPEM := testSSHKeyPair(t, "")
	srv := newTestSSHServer(t, authorized)
	checker := NewSSHChecker(false, nil)

	ok := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "username": testSSHUser, "private_key": keyPEM,
	}), 5)
	if ok.Status != "success" {
		t.Fatalf("status = %s (%s), want success", ok.Status, sshErrMsg(ok))
	}
	if m := decodeSSHMetrics(t, ok); m.Authenticated == nil || !*m.Authenticated || m.AuthMethod != "publickey" {
		t.Errorf("auth metrics = %+v, want authenticated by publickey", m)
	}
	assertSSHNoSecrets(t, ok, keyPEM)

	_, otherPEM := testSSHKeyPair(t, "")
	wrongKey := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "username": testSSHUser, "private_key": otherPEM,
	}), 5)
	if wrongKey.Status != "failure" || !strings.HasPrefix(sshErrMsg(wrongKey), "auth: server rejected publickey authentication") {
		t.Fatalf("result = %s %q, want an auth failure", wrongKey.Status, sshErrMsg(wrongKey))
	}
	assertSSHNoSecrets(t, wrongKey, otherPEM)
	srv.waitIdle(t)
	if srv.channels.Load() != 0 || srv.requests.Load() != 0 {
		t.Fatalf("the checker opened %d channels and sent %d global requests, want none", srv.channels.Load(), srv.requests.Load())
	}
}

func TestSSHChecker_PassphraseProtectedKey(t *testing.T) {
	const passphrase = "correct-horse-battery"
	authorized, keyPEM := testSSHKeyPair(t, passphrase)
	srv := newTestSSHServer(t, authorized)
	checker := NewSSHChecker(false, nil)

	ok := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "username": testSSHUser,
		"private_key": keyPEM, "private_key_passphrase": passphrase,
	}), 5)
	if ok.Status != "success" {
		t.Fatalf("status = %s (%s), want success", ok.Status, sshErrMsg(ok))
	}
	assertSSHNoSecrets(t, ok, keyPEM, passphrase)

	missing := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "username": testSSHUser, "private_key": keyPEM,
	}), 5)
	if missing.Status != "error" || !strings.Contains(sshErrMsg(missing), "passphrase-protected") {
		t.Fatalf("result = %s %q, want a config error naming the missing passphrase", missing.Status, sshErrMsg(missing))
	}

	const wrong = "wrong-passphrase-value"
	bad := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "username": testSSHUser,
		"private_key": keyPEM, "private_key_passphrase": wrong,
	}), 5)
	if bad.Status != "error" || !strings.Contains(sshErrMsg(bad), "does not decrypt") {
		t.Fatalf("result = %s %q, want a config error for the wrong passphrase", bad.Status, sshErrMsg(bad))
	}
	assertSSHNoSecrets(t, bad, keyPEM, wrong, passphrase)
	srv.waitIdle(t)
	if srv.channels.Load() != 0 {
		t.Fatalf("the checker opened %d channels, want none", srv.channels.Load())
	}
}

func TestSSHChecker_UnparseableKeyNeverEchoesIt(t *testing.T) {
	const garbage = "-----BEGIN OPENSSH PRIVATE KEY-----\nc2VjcmV0LWtleS1tYXRlcmlhbC1oZXJl\n-----END OPENSSH PRIVATE KEY-----"
	result := NewSSHChecker(false, nil).Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": 22, "username": testSSHUser, "private_key": garbage,
	}), 5)
	if result.Status != "error" || sshErrMsg(result) != "config: private_key could not be parsed" {
		t.Fatalf("result = %s %q", result.Status, sshErrMsg(result))
	}
	assertSSHNoSecrets(t, result, garbage)
}

func TestSSHChecker_HostKeyPin(t *testing.T) {
	srv := newTestSSHServer(t, nil)
	checker := NewSSHChecker(false, nil)
	actual := ssh.FingerprintSHA256(srv.hostKey.PublicKey())

	// The pin matches with or without the SHA256: prefix.
	for _, pin := range []string{actual, strings.TrimPrefix(actual, "SHA256:")} {
		result := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
			"host": "127.0.0.1", "port": srv.port, "host_key_sha256": pin,
		}), 5)
		if result.Status != "success" {
			t.Fatalf("pin %q: status = %s (%s), want success", pin, result.Status, sshErrMsg(result))
		}
	}

	const other = "SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU"
	mismatch := checker.Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port, "host_key_sha256": other,
		"username": testSSHUser, "password": testSSHPassword,
	}), 5)
	want := "host key changed: expected " + other + ", got " + actual
	if mismatch.Status != "failure" || sshErrMsg(mismatch) != want {
		t.Fatalf("result = %s %q, want failure %q", mismatch.Status, sshErrMsg(mismatch), want)
	}
	m := decodeSSHMetrics(t, mismatch)
	if m.HostKeySHA256 != actual || m.ServerVersion == "" {
		t.Errorf("metrics = %+v, want the observed key and version recorded", m)
	}
	if m.Authenticated != nil {
		t.Errorf("authenticated = %v, want unset: no login is attempted against a changed key", *m.Authenticated)
	}
	assertSSHNoSecrets(t, mismatch, testSSHPassword)
	srv.waitIdle(t)
	if srv.logins.Load() != 0 {
		t.Fatal("credentials were sent to a server whose host key changed")
	}
}

func TestSSHChecker_SilentServerHitsDeadline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var conns []net.Conn
	var mu sync.Mutex
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn) // accept and say nothing
			mu.Unlock()
		}
	}()
	defer func() {
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
	}()

	start := time.Now()
	result := NewSSHChecker(false, nil).Check(context.Background(), sshCheckConfig(t, map[string]any{
		"host": "127.0.0.1", "port": ln.Addr().(*net.TCPAddr).Port,
	}), 1)
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("check took %s, want it bounded by the 1s timeout", elapsed)
	}
	if result.Status != "failure" || !strings.HasPrefix(sshErrMsg(result), "timeout:") {
		t.Fatalf("result = %s %q, want a timeout failure", result.Status, sshErrMsg(result))
	}
}

func TestSSHChecker_SSRFBlocked(t *testing.T) {
	result := NewSSHChecker(true, nil).Check(context.Background(),
		sshCheckConfig(t, map[string]any{"host": "127.0.0.1", "port": 22}), 2)
	if result.Status != "error" || !strings.Contains(sshErrMsg(result), "ssrf_blocked") {
		t.Fatalf("result = %s %q, want an ssrf_blocked error", result.Status, sshErrMsg(result))
	}
}

func TestSSHChecker_ConnectionRefused(t *testing.T) {
	result := NewSSHChecker(false, nil).Check(context.Background(),
		sshCheckConfig(t, map[string]any{"host": "127.0.0.1", "port": closedPort(t)}), 2)
	if result.Status != "failure" || !strings.HasPrefix(sshErrMsg(result), "connect:") {
		t.Fatalf("result = %s %q, want a connect failure", result.Status, sshErrMsg(result))
	}
}

func TestSSHChecker_InvalidConfig(t *testing.T) {
	checker := NewSSHChecker(false, nil)
	for _, raw := range []string{`{`, `{"port":22}`, `{"host":"h","username":"u","password":"p","private_key":"k"}`} {
		result := checker.Check(context.Background(), json.RawMessage(raw), 2)
		if result.Status != "error" || !strings.HasPrefix(sshErrMsg(result), "config:") {
			t.Errorf("%s: result = %s %q, want a config error", raw, result.Status, sshErrMsg(result))
		}
		if strings.Contains(sshErrMsg(result), `"p"`) {
			t.Errorf("%s: error echoes the password", raw)
		}
	}
}

func TestSanitizeSSHVersion(t *testing.T) {
	if got := sanitizeSSHVersion("SSH-2.0-Open\x1b[31mSSH\x00"); got != "SSH-2.0-Open[31mSSH" {
		t.Fatalf("sanitizeSSHVersion = %q", got)
	}
	if got := sanitizeSSHVersion("SSH-2.0-" + strings.Repeat("x", 400)); len(got) != 255 {
		t.Fatalf("len = %d, want 255", len(got))
	}
}
