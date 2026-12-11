package worker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRedis speaks just enough RESP for the checker: HELLO is refused (the
// client falls back to AUTH, as against Redis 5), AUTH checks the password,
// CLIENT SETINFO is refused (tolerated by the client), PING and INFO answer.
// Like a real Redis it never answers bytes that are not RESP, a TLS
// ClientHello included: it waits for more until the client hangs up. It
// records the raw bytes of every connection before any TLS, so a test can
// see what crossed the wire, the commands it decoded, and how many
// connections the client has closed.
type fakeRedis struct {
	addr     string
	password string

	mu       sync.Mutex
	raw      []*bytes.Buffer
	commands [][]string
	closed   int
}

// startFakeRedis listens on 127.0.0.1; a non-nil cert serves TLS on the
// accepted connection, as a TLS-only Redis port does.
func startFakeRedis(t *testing.T, cert *tls.Certificate, password string) *fakeRedis {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &fakeRedis{addr: ln.Addr().String(), password: password}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			buf := &bytes.Buffer{}
			s.mu.Lock()
			s.raw = append(s.raw, buf)
			s.mu.Unlock()
			rec := &recordingConn{Conn: conn, mu: &s.mu, buf: buf}
			var c net.Conn = rec
			if cert != nil {
				c = tls.Server(rec, &tls.Config{Certificates: []tls.Certificate{*cert}})
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *fakeRedis) port() int {
	_, p, _ := net.SplitHostPort(s.addr)
	n, _ := strconv.Atoi(p)
	return n
}

// wire returns the raw bytes each connection received, in accept order.
func (s *fakeRedis) wire() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]byte, len(s.raw))
	for i, b := range s.raw {
		out[i] = append([]byte(nil), b.Bytes()...)
	}
	return out
}

func (s *fakeRedis) sawCommand(name string, args ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cmd := range s.commands {
		if len(cmd) == 0 || !strings.EqualFold(cmd[0], name) || len(cmd)-1 < len(args) {
			continue
		}
		if strings.Join(cmd[len(cmd)-len(args):], "\x00") == strings.Join(args, "\x00") {
			return true
		}
	}
	return false
}

// accepted and closedByClient count connections: every one accepted, and
// those whose client has hung up (or that failed a TLS handshake).
func (s *fakeRedis) accepted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.raw)
}

func (s *fakeRedis) closedByClient() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *fakeRedis) serve(c net.Conn) {
	defer func() {
		c.Close()
		s.mu.Lock()
		s.closed++
		s.mu.Unlock()
	}()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(c)
	for {
		cmd, err := readRESPCommand(r)
		if err == errNotRESP {
			// Real Redis stays silent and keeps reading.
			_, _ = io.Copy(io.Discard, r)
			return
		}
		if err != nil {
			return
		}
		s.mu.Lock()
		s.commands = append(s.commands, cmd)
		s.mu.Unlock()
		var reply string
		switch strings.ToUpper(cmd[0]) {
		case "HELLO":
			reply = "-ERR unknown command 'HELLO'\r\n"
		case "AUTH":
			if cmd[len(cmd)-1] == s.password {
				reply = "+OK\r\n"
			} else {
				reply = "-WRONGPASS invalid username-password pair or user is disabled.\r\n"
			}
		case "PING":
			reply = "+PONG\r\n"
		case "SELECT":
			reply = "+OK\r\n"
		case "INFO":
			body := "# Server\r\nredis_version:7.2.4\r\n# Replication\r\nrole:master\r\n# Clients\r\nconnected_clients:2\r\n"
			reply = fmt.Sprintf("$%d\r\n%s\r\n", len(body), body)
		default:
			reply = fmt.Sprintf("-ERR unknown command '%s'\r\n", cmd[0])
		}
		if _, err := io.WriteString(c, reply); err != nil {
			return
		}
	}
}

var errNotRESP = errors.New("not a RESP array")

// readRESPCommand reads one command: an array of bulk strings.
func readRESPCommand(r *bufio.Reader) ([]string, error) {
	if first, err := r.Peek(1); err != nil {
		return nil, io.EOF
	} else if first[0] != '*' {
		return nil, errNotRESP
	}
	line, err := r.ReadString('\n')
	if err != nil {
		if line == "" {
			return nil, io.EOF
		}
		return nil, err
	}
	if !strings.HasPrefix(line, "*") {
		return nil, fmt.Errorf("not a RESP array: %q", line)
	}
	n, err := strconv.Atoi(strings.TrimSpace(line[1:]))
	if err != nil || n <= 0 || n > 64 {
		return nil, fmt.Errorf("bad array length %q", line)
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		head, err := r.ReadString('\n')
		if err != nil || !strings.HasPrefix(head, "$") {
			return nil, fmt.Errorf("bad bulk header %q", head)
		}
		size, err := strconv.Atoi(strings.TrimSpace(head[1:]))
		if err != nil || size < 0 || size > 1<<16 {
			return nil, fmt.Errorf("bad bulk length %q", head)
		}
		data := make([]byte, size+2)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		out = append(out, string(data[:size]))
	}
	return out, nil
}

// recordingConn keeps every byte read from the network.
type recordingConn struct {
	net.Conn
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.mu.Lock()
		c.buf.Write(p[:n])
		c.mu.Unlock()
	}
	return n, err
}

// redisTestServerCert is a leaf for "localhost" only (no IP SAN), issued by
// its own CA: verification passes only by host name, and only with the CA.
func redisTestServerCert(t *testing.T) (tls.Certificate, *tcpTestCert, *tcpTestCert) {
	t.Helper()
	root := issueTCPTestCert(t, "Redis Test Root", time.Now().Add(3650*24*time.Hour), nil, true)
	leaf := issueTCPTestCert(t, "localhost", time.Now().Add(90*24*time.Hour+time.Hour), root, false)
	return tls.Certificate{Certificate: [][]byte{leaf.der}, PrivateKey: leaf.key}, root, leaf
}

func redisConfig(t *testing.T, fields map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// loopbackOnly is a policy that blocks private targets but admits loopback,
// so the guard resolves "localhost" and dials a vetted IP itself.
func loopbackOnly(t *testing.T) []*net.IPNet {
	t.Helper()
	var out []*net.IPNet
	for _, cidr := range []string{"127.0.0.0/8", "::1/128"} {
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

const redisTestPassword = "wire-check-s3cret-9f1c"

func assertRedisWire(t *testing.T, srv *fakeRedis, wantTLS bool) {
	t.Helper()
	wire := srv.wire()
	if len(wire) == 0 {
		t.Fatal("the server saw no connection")
	}
	for i, b := range wire {
		if len(b) == 0 {
			t.Fatalf("connection %d: no bytes received", i)
		}
		if wantTLS && b[0] != 0x16 {
			t.Fatalf("connection %d: first byte %#x (%q), want a TLS ClientHello (0x16)", i, b[0], b[:min(len(b), 16)])
		}
		if !wantTLS && b[0] != '*' {
			t.Fatalf("connection %d: first byte %#x, want a RESP array", i, b[0])
		}
		if wantTLS && bytes.Contains(b, []byte(redisTestPassword)) {
			t.Fatalf("connection %d: the password crossed the wire in clear text", i)
		}
	}
}

// With tls_enabled the checker completes a TLS handshake before any RESP,
// verifies the certificate by host name (the guard dialled a vetted IP; the
// leaf has no IP SAN) against the pasted CA, authenticates inside TLS and
// records the certificate at redis.tls.
func TestRedisChecker_TLSEncryptsAndRecordsCertificate(t *testing.T) {
	cert, root, leaf := redisTestServerCert(t)
	srv := startFakeRedis(t, &cert, redisTestPassword)

	res := NewRedisChecker(true, loopbackOnly(t)).Check(context.Background(), redisConfig(t, map[string]any{
		"host": "localhost", "port": srv.port(), "username": "probe", "password": redisTestPassword,
		"tls_enabled": true, "tls_ca_pem": caPEM(root),
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success", res.Status, errText(res.ErrorMessage))
	}
	assertRedisWire(t, srv, true)
	if !srv.sawCommand("AUTH", "probe", redisTestPassword) {
		t.Fatal("the server never received AUTH with the password: the clear-text assertion proves nothing")
	}

	info := recordedTLS(t, res.MetricsData, "redis")
	sum := sha256.Sum256(leaf.der)
	if info == nil || info.Subject != "CN=localhost" || info.FingerprintSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("redis.tls = %+v", info)
	}
	if info.ServerName != "localhost" || info.VerifiedChains != 1 || info.NotAfter == "" {
		t.Fatalf("redis.tls server %q chains %d not_after %q, want localhost / verified / set", info.ServerName, info.VerifiedChains, info.NotAfter)
	}
	if notAfter, days, _ := info.Expiry(); notAfter == "" || days == nil || *days != 90 {
		t.Fatalf("Expiry() = %q %v, want 90 days", notAfter, days)
	}
	if !strings.Contains(string(res.MetricsData), `"role":"master"`) {
		t.Fatalf("INFO enrichment lost over TLS: %s", res.MetricsData)
	}
}

// A rediss:// connection string takes the same path.
func TestRedisChecker_RedissURLUsesTLS(t *testing.T) {
	cert, root, _ := redisTestServerCert(t)
	srv := startFakeRedis(t, &cert, redisTestPassword)

	res := NewRedisChecker(false, nil).Check(context.Background(), redisConfig(t, map[string]any{
		"connection_string": fmt.Sprintf("rediss://:%s@localhost:%d/0", redisTestPassword, srv.port()),
		"tls_ca_pem":        caPEM(root),
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success", res.Status, errText(res.ErrorMessage))
	}
	assertRedisWire(t, srv, true)
	if info := recordedTLS(t, res.MetricsData, "redis"); info == nil || info.ServerName != "localhost" {
		t.Fatalf("redis.tls = %+v", info)
	}
}

// tls_enabled against a plaintext Redis fails on the handshake, before any
// credential is sent, instead of silently connecting in clear text. A real
// Redis never answers a ClientHello, so the handshake ends on its own budget,
// before the check's deadline, with a message that names the likely cause,
// and nothing is left dialing once the check has returned.
func TestRedisChecker_TLSAgainstPlaintextFails(t *testing.T) {
	srv := startFakeRedis(t, nil, redisTestPassword)

	began := time.Now()
	res := NewRedisChecker(false, nil).Check(context.Background(), redisConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port(), "password": redisTestPassword, "tls_enabled": true,
	}), 2)
	took := time.Since(began)
	if res.Status == "success" {
		t.Fatalf("tls_enabled against a plaintext server succeeded: %s", res.MetricsData)
	}
	if msg := errText(res.ErrorMessage); !strings.HasPrefix(msg, "tls: handshake timed out") || !strings.Contains(msg, "plaintext Redis port") {
		t.Fatalf("error = %q, want the handshake timeout that names a plaintext port", msg)
	}
	if took >= 2*time.Second {
		t.Fatalf("the check took %s, past its 2s timeout", took)
	}
	assertRedisWire(t, srv, true)
	if srv.sawCommand("AUTH") || srv.sawCommand("HELLO") {
		t.Fatal("a command reached the plaintext server")
	}
	assertDialedOnceAndDone(t, srv)
}

// assertDialedOnceAndDone checks the server saw exactly one connection, that
// the client has closed it, and that no retry arrives afterwards.
func assertDialedOnceAndDone(t *testing.T, srv *fakeRedis) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for srv.closedByClient() < srv.accepted() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := srv.closedByClient(); got != srv.accepted() {
		t.Fatalf("%d of %d connection(s) still open after the check returned", srv.accepted()-got, srv.accepted())
	}
	time.Sleep(500 * time.Millisecond) // go-redis's retry backoff is 100ms
	if n := srv.accepted(); n != 1 {
		t.Fatalf("the server accepted %d connections, want exactly 1 (no dial retries)", n)
	}
}

// A refused certificate costs one connection, not one per dial retry.
func TestRedisChecker_FailedHandshakeDialsOnce(t *testing.T) {
	cert, _, _ := redisTestServerCert(t)
	srv := startFakeRedis(t, &cert, redisTestPassword)

	res := NewRedisChecker(false, nil).Check(context.Background(), redisConfig(t, map[string]any{
		"host": "localhost", "port": srv.port(), "password": redisTestPassword, "tls_enabled": true,
	}), 5)
	if res.Status == "success" || !strings.HasPrefix(errText(res.ErrorMessage), "tls: tls handshake:") {
		t.Fatalf("status %q error %q, want a tls handshake error", res.Status, errText(res.ErrorMessage))
	}
	assertDialedOnceAndDone(t, srv)
}

// tls_enabled on a redis:// URL means TLS, as rediss:// does.
func TestRedisChecker_TLSEnabledOnRedisURL(t *testing.T) {
	cert, _, _ := redisTestServerCert(t)
	srv := startFakeRedis(t, &cert, redisTestPassword)

	res := NewRedisChecker(false, nil).Check(context.Background(), redisConfig(t, map[string]any{
		"connection_string": fmt.Sprintf("redis://:%s@localhost:%d/0", redisTestPassword, srv.port()),
		"tls_enabled":       true, "tls_skip_verify": true,
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success", res.Status, errText(res.ErrorMessage))
	}
	assertRedisWire(t, srv, true)
	if info := recordedTLS(t, res.MetricsData, "redis"); info == nil || info.ServerName != "localhost" {
		t.Fatalf("redis.tls = %+v", info)
	}
}

// In URL mode the certificate is verified against the URL's host, never a
// leftover host field sent next to it.
func TestRedisChecker_URLModeVerifiesURLHost(t *testing.T) {
	cert, root, _ := redisTestServerCert(t)
	srv := startFakeRedis(t, &cert, redisTestPassword)

	res := NewRedisChecker(false, nil).Check(context.Background(), redisConfig(t, map[string]any{
		"connection_string": fmt.Sprintf("redis://:%s@localhost:%d/0", redisTestPassword, srv.port()),
		"host":              "stale.example.com",
		"tls_ca_pem":        caPEM(root),
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success verified as localhost", res.Status, errText(res.ErrorMessage))
	}
	assertRedisWire(t, srv, true)
	if info := recordedTLS(t, res.MetricsData, "redis"); info == nil || info.ServerName != "localhost" || info.VerifiedChains != 1 {
		t.Fatalf("redis.tls = %+v", info)
	}
}

// Without tls_enabled the plaintext path is unchanged and records no
// certificate.
func TestRedisChecker_PlaintextStillWorks(t *testing.T) {
	srv := startFakeRedis(t, nil, redisTestPassword)

	res := NewRedisChecker(false, nil).Check(context.Background(), redisConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port(), "password": redisTestPassword,
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success", res.Status, errText(res.ErrorMessage))
	}
	assertRedisWire(t, srv, false)
	if strings.Contains(string(res.MetricsData), `"tls"`) {
		t.Fatalf("plaintext result carries a certificate: %s", res.MetricsData)
	}
}

// An untrusted certificate fails unless tls_skip_verify; a certificate for
// another name fails even with the right CA.
func TestRedisChecker_TLSVerification(t *testing.T) {
	cert, root, leaf := redisTestServerCert(t)
	srv := startFakeRedis(t, &cert, redisTestPassword)
	base := map[string]any{"host": "localhost", "port": srv.port(), "password": redisTestPassword, "tls_enabled": true}
	with := func(extra map[string]any) json.RawMessage {
		fields := map[string]any{}
		for k, v := range base {
			fields[k] = v
		}
		for k, v := range extra {
			fields[k] = v
		}
		return redisConfig(t, fields)
	}
	checker := NewRedisChecker(false, nil)

	res := checker.Check(context.Background(), with(nil), 5)
	if res.Status == "success" || !strings.HasPrefix(errText(res.ErrorMessage), "tls: ") || !strings.Contains(errText(res.ErrorMessage), "certificate") {
		t.Fatalf("untrusted certificate: status %q error %q, want a tls certificate error", res.Status, errText(res.ErrorMessage))
	}

	res = checker.Check(context.Background(), with(map[string]any{"tls_skip_verify": true}), 5)
	if res.Status != "success" {
		t.Fatalf("tls_skip_verify: status %q (%s), want success", res.Status, errText(res.ErrorMessage))
	}
	sum := sha256.Sum256(leaf.der)
	if info := recordedTLS(t, res.MetricsData, "redis"); info == nil || info.FingerprintSHA256 != hex.EncodeToString(sum[:]) || info.VerifiedChains != 0 {
		t.Fatalf("skip-verify redis.tls = %+v", info)
	}

	// The leaf names localhost only: dialling the IP literal fails by name.
	res = checker.Check(context.Background(), redisConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port(), "password": redisTestPassword, "tls_enabled": true, "tls_ca_pem": caPEM(root),
	}), 5)
	if res.Status == "success" || !strings.HasPrefix(errText(res.ErrorMessage), "tls: ") {
		t.Fatalf("name mismatch: status %q error %q, want a tls error", res.Status, errText(res.ErrorMessage))
	}
	assertRedisWire(t, srv, true)
}

// The SSRF guard still applies with TLS on: a private target is refused
// before any connection.
func TestRedisChecker_TLSKeepsSSRFGuard(t *testing.T) {
	cert, root, _ := redisTestServerCert(t)
	srv := startFakeRedis(t, &cert, redisTestPassword)

	res := NewRedisChecker(true, nil).Check(context.Background(), redisConfig(t, map[string]any{
		"host": "127.0.0.1", "port": srv.port(), "password": redisTestPassword, "tls_enabled": true, "tls_ca_pem": caPEM(root),
	}), 5)
	if res.Status != "error" || !strings.HasPrefix(errText(res.ErrorMessage), "ssrf_blocked:") {
		t.Fatalf("status %q error %q, want ssrf_blocked", res.Status, errText(res.ErrorMessage))
	}
	if n := len(srv.wire()); n != 0 {
		t.Fatalf("the blocked target saw %d connection(s)", n)
	}
}
