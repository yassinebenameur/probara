package worker

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// In-process fake SMTP, IMAP and POP3 servers on 127.0.0.1 for the mail
// checker tests. Each records every line the checker sent, so a test can
// assert what was (and was not) said: no MAIL/RCPT/DATA, no SELECT, no RETR,
// and no credentials before TLS.

type fakeMailServer struct {
	ln   net.Listener
	port int
	tls  *tls.Config

	mu       sync.Mutex
	received []string
}

type fakeMailConn struct {
	srv  *fakeMailServer
	conn net.Conn
	r    *bufio.Reader
}

// newMailTestTLS is a server TLS config with a fresh self-signed leaf for
// mail.test, valid for 90 days.
func newMailTestTLS(t *testing.T) *tls.Config {
	t.Helper()
	leaf := issueTCPTestCert(t, "mail.test", time.Now().Add(90*24*time.Hour), nil, false)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leaf.der}, PrivateKey: leaf.key}}}
}

// startFakeMailServer listens on 127.0.0.1 and runs handle for every
// connection; with implicitTLS each connection is TLS from the first byte.
func startFakeMailServer(t *testing.T, implicitTLS bool, handle func(c *fakeMailConn)) *fakeMailServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &fakeMailServer{ln: ln, port: ln.Addr().(*net.TCPAddr).Port, tls: newMailTestTLS(t)}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				c := &fakeMailConn{srv: srv, conn: conn, r: bufio.NewReader(conn)}
				if implicitTLS && !c.startTLS() {
					return
				}
				handle(c)
			}()
		}
	}()
	return srv
}

func (s *fakeMailServer) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.received...)
}

// sawVerb reports whether the checker sent a command starting with verb
// (after an IMAP tag when tagged).
func (s *fakeMailServer) sawVerb(verb string, tagged bool) bool {
	for _, line := range s.lines() {
		if tagged {
			_, line, _ = strings.Cut(line, " ")
		}
		if word, _, _ := strings.Cut(line, " "); strings.EqualFold(word, verb) {
			return true
		}
	}
	return false
}

func (c *fakeMailConn) send(lines ...string) {
	for _, line := range lines {
		_, _ = io.WriteString(c.conn, line+"\r\n")
	}
}

func (c *fakeMailConn) readLine() (string, bool) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return "", false
	}
	line = strings.TrimRight(line, "\r\n")
	c.srv.mu.Lock()
	c.srv.received = append(c.srv.received, line)
	c.srv.mu.Unlock()
	return line, true
}

func (c *fakeMailConn) startTLS() bool {
	tlsConn := tls.Server(c.conn, c.srv.tls)
	if err := tlsConn.Handshake(); err != nil {
		return false
	}
	c.conn = tlsConn
	c.r = bufio.NewReader(tlsConn)
	return true
}

// holdSilent keeps the connection open without a byte until the client
// gives up.
func (c *fakeMailConn) holdSilent() {
	_, _ = io.Copy(io.Discard, c.conn)
}

// --- smtp -------------------------------------------------------------------

type smtpFake struct {
	greeting        []string // default "220 mail.test ESMTP fake"
	caps            []string // EHLO keywords before TLS
	capsTLS         []string // after STARTTLS (default: caps)
	ehloUnsupported bool
	user, pass      string
	injectAfterTLS  bool // send a line right after the STARTTLS go-ahead
}

func (f smtpFake) serve(c *fakeMailConn) {
	greeting := f.greeting
	if greeting == nil {
		greeting = []string{"220 mail.test ESMTP fake"}
	}
	c.send(greeting...)
	secure := false
	for {
		line, ok := c.readLine()
		if !ok {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO":
			if f.ehloUnsupported {
				c.send("502 5.5.2 Error: command not recognized")
				continue
			}
			caps := f.caps
			if secure && f.capsTLS != nil {
				caps = f.capsTLS
			}
			reply := []string{"250-mail.test"}
			for _, cap := range caps {
				reply = append(reply, "250-"+cap)
			}
			reply[len(reply)-1] = "250 " + strings.TrimPrefix(reply[len(reply)-1], "250-")
			c.send(reply...)
		case "HELO":
			c.send("250 mail.test")
		case "STARTTLS":
			if f.injectAfterTLS {
				c.send("220 2.0.0 Ready to start TLS", "250 injected")
			} else {
				c.send("220 2.0.0 Ready to start TLS")
			}
			if !c.startTLS() {
				return
			}
			secure = true
		case "AUTH":
			mech, initial, _ := strings.Cut(arg, " ")
			var user, pass string
			switch strings.ToUpper(mech) {
			case "PLAIN":
				raw, _ := base64.StdEncoding.DecodeString(initial)
				parts := strings.Split(string(raw), "\x00")
				if len(parts) == 3 {
					user, pass = parts[1], parts[2]
				}
			case "LOGIN":
				c.send("334 VXNlcm5hbWU6")
				u, _ := c.readLine()
				c.send("334 UGFzc3dvcmQ6")
				p, _ := c.readLine()
				ub, _ := base64.StdEncoding.DecodeString(u)
				pb, _ := base64.StdEncoding.DecodeString(p)
				user, pass = string(ub), string(pb)
			default:
				c.send("504 5.5.4 Unrecognized authentication type")
				continue
			}
			if user == f.user && pass == f.pass {
				c.send("235 2.7.0 Authentication successful")
			} else {
				// Echo the attempt, as a careless server might: the checker
				// must still never report it.
				c.send("535 5.7.8 Error: authentication failed for " + user + "/" + pass + " (" + initial + ")")
			}
		case "QUIT":
			c.send("221 2.0.0 Bye")
			return
		default:
			c.send("502 5.5.2 Error: command not recognized")
		}
	}
}

// --- imap -------------------------------------------------------------------

type imapFake struct {
	greeting   string // default "* OK [CAPABILITY IMAP4rev1] fake ready"
	caps       string // CAPABILITY before TLS
	capsTLS    string // after STARTTLS (default: caps)
	user, pass string
	// echoBad answers LOGIN with BAD and the arguments exactly as received,
	// quoting and escapes included, as a careless server might.
	echoBad bool
}

func (f imapFake) serve(c *fakeMailConn) {
	greeting := f.greeting
	if greeting == "" {
		greeting = "* OK [CAPABILITY IMAP4rev1] fake ready"
	}
	c.send(greeting)
	secure := false
	for {
		line, ok := c.readLine()
		if !ok {
			return
		}
		tag, rest, _ := strings.Cut(line, " ")
		verb, args, _ := strings.Cut(rest, " ")
		switch strings.ToUpper(verb) {
		case "CAPABILITY":
			caps := f.caps
			if secure && f.capsTLS != "" {
				caps = f.capsTLS
			}
			c.send("* CAPABILITY "+caps, tag+" OK CAPABILITY completed")
		case "STARTTLS":
			c.send(tag + " OK Begin TLS negotiation now")
			if !c.startTLS() {
				return
			}
			secure = true
		case "LOGIN":
			if f.echoBad {
				c.send(tag + " BAD Invalid arguments: LOGIN " + args)
				continue
			}
			user, args, ok := c.imapArg(args)
			if !ok {
				return
			}
			pass, _, ok := c.imapArg(strings.TrimPrefix(args, " "))
			if !ok {
				return
			}
			if user == f.user && pass == f.pass {
				c.send(tag + " OK [CAPABILITY IMAP4rev1] Logged in")
			} else {
				c.send(tag + " NO [AUTHENTICATIONFAILED] Authentication failed for " + user + " with " + pass)
			}
		case "LOGOUT":
			c.send("* BYE Logging out", tag+" OK Logout completed")
			return
		default:
			c.send(tag + " BAD Unknown command")
		}
	}
}

// imapArg parses one astring (quoted, literal or atom) at the start of s and
// returns it and what follows. A literal is fetched from the connection after
// a "+" go-ahead, and what follows it is the next line.
func (c *fakeMailConn) imapArg(s string) (string, string, bool) {
	switch {
	case strings.HasPrefix(s, `"`):
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
				if i < len(s) {
					b.WriteByte(s[i])
				}
			case '"':
				return b.String(), s[i+1:], true
			default:
				b.WriteByte(s[i])
			}
		}
		return "", "", false
	case strings.HasPrefix(s, "{"):
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}"))
		if err != nil {
			return "", "", false
		}
		c.send("+ Ready for literal data")
		buf := make([]byte, n)
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return "", "", false
		}
		rest, ok := c.readLine()
		return string(buf), rest, ok
	default:
		atom, rest, _ := strings.Cut(s, " ")
		return atom, " " + rest, true
	}
}

// --- pop3 -------------------------------------------------------------------

type pop3Fake struct {
	greeting   string // default "+OK fake POP3 ready"
	noCapa     bool
	caps       []string
	capsTLS    []string
	user, pass string
}

func (f pop3Fake) serve(c *fakeMailConn) {
	greeting := f.greeting
	if greeting == "" {
		greeting = "+OK fake POP3 ready"
	}
	c.send(greeting)
	secure := false
	for {
		line, ok := c.readLine()
		if !ok {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "CAPA":
			if f.noCapa {
				c.send("-ERR unknown command")
				continue
			}
			caps := f.caps
			if secure && f.capsTLS != nil {
				caps = f.capsTLS
			}
			c.send("+OK Capability list follows")
			c.send(caps...)
			c.send(".")
		case "STLS":
			c.send("+OK Begin TLS negotiation")
			if !c.startTLS() {
				return
			}
			secure = true
		case "USER":
			if arg == f.user {
				c.send("+OK")
			} else {
				c.send("-ERR unknown user " + arg)
			}
		case "PASS":
			if arg == f.pass {
				c.send("+OK Logged in.")
			} else {
				c.send("-ERR [AUTH] Authentication failed for password " + arg)
			}
		case "QUIT":
			c.send("+OK Logging out.")
			return
		default:
			c.send("-ERR unknown command")
		}
	}
}

// --- helpers ----------------------------------------------------------------

func mailConfig(t *testing.T, srv *fakeMailServer, fields map[string]any) json.RawMessage {
	t.Helper()
	cfg := map[string]any{"host": "127.0.0.1", "port": srv.port}
	for k, v := range fields {
		cfg[k] = v
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// mailResultMetrics decodes metrics_data.<kind>.
func mailResultMetrics(t *testing.T, res CheckResult, kind string) *mailMetrics {
	t.Helper()
	var env map[string]*mailMetrics
	if err := json.Unmarshal(res.MetricsData, &env); err != nil {
		t.Fatalf("metrics_data %s: %v", res.MetricsData, err)
	}
	m := env[kind]
	if m == nil {
		t.Fatalf("metrics_data has no %q envelope: %s", kind, res.MetricsData)
	}
	return m
}

// assertNoSecret fails when any spelling of the password appears in the
// result's message or in a decoded metrics string (the raw JSON alone would
// hide a password holding " or \ behind its escaping).
func assertNoSecret(t *testing.T, res CheckResult, user, pass string) {
	t.Helper()
	texts := []string{errText(res.ErrorMessage), string(res.MetricsData)}
	if len(res.MetricsData) > 0 {
		var decoded any
		if err := json.Unmarshal(res.MetricsData, &decoded); err != nil {
			t.Fatalf("metrics_data %s: %v", res.MetricsData, err)
		}
		texts = append(texts, metricStrings(decoded)...)
	}
	for _, text := range texts {
		for _, s := range mailCredentialSecrets(user, pass) {
			if strings.Contains(text, s) {
				t.Fatalf("result leaks a credential form %q: %q", s, text)
			}
		}
	}
}

func metricStrings(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, e := range v {
			out = append(out, metricStrings(e)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, e := range v {
			out = append(out, metricStrings(e)...)
		}
		return out
	}
	return nil
}
