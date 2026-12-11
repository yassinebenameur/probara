package worker

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestPOP3Checker_Plain(t *testing.T) {
	srv := startFakeMailServer(t, false, pop3Fake{caps: []string{"TOP", "UIDL", "STLS"}}.serve)
	res := NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	m := mailResultMetrics(t, res, "pop3")
	if m.Banner != "fake POP3 ready" || strings.Join(m.Capabilities, ",") != "TOP,UIDL,STLS" || m.Authenticated != nil {
		t.Errorf("metrics = %+v", m)
	}
	for _, verb := range []string{"STAT", "LIST", "RETR", "DELE", "USER", "PASS"} {
		if srv.sawVerb(verb, false) {
			t.Errorf("check sent %s", verb)
		}
	}
	if !srv.sawVerb("QUIT", false) {
		t.Error("check did not QUIT")
	}
}

func TestPOP3Checker_STLSLogin(t *testing.T) {
	fake := pop3Fake{caps: []string{"STLS", "UIDL"}, capsTLS: []string{"USER", "UIDL"}, user: mailTestUser, pass: mailTestPass}
	srv := startFakeMailServer(t, false, fake.serve)
	res := NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "starttls", "tls_skip_verify": true, "tls_min_days_valid": 7, "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	m := mailResultMetrics(t, res, "pop3")
	if m.Authenticated == nil || !*m.Authenticated || m.TLS == nil || m.TLSMs == nil || m.AuthMs == nil {
		t.Errorf("metrics = %+v", m)
	}
	if strings.Join(m.Capabilities, ",") != "USER,UIDL" {
		t.Errorf("caps after STLS = %v", m.Capabilities)
	}
	assertNoSecret(t, res, mailTestUser, mailTestPass)
}

func TestPOP3Checker_ImplicitTLSLoginRejected(t *testing.T) {
	srv := startFakeMailServer(t, true, pop3Fake{caps: []string{"USER"}, user: mailTestUser, pass: "other"}.serve)
	res := NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "tls", "tls_skip_verify": true, "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "authentication rejected: -ERR [AUTH] Authentication failed") {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	m := mailResultMetrics(t, res, "pop3")
	if m.Authenticated == nil || *m.Authenticated || m.TLS == nil {
		t.Errorf("metrics = %+v", m)
	}
	assertNoSecret(t, res, mailTestUser, mailTestPass)

	// And with the right password over implicit TLS.
	srv = startFakeMailServer(t, true, pop3Fake{caps: []string{"USER"}, user: mailTestUser, pass: mailTestPass}.serve)
	res = NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "tls", "tls_skip_verify": true, "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestPOP3Checker_STLSNotAdvertised(t *testing.T) {
	srv := startFakeMailServer(t, false, pop3Fake{caps: []string{"USER"}}.serve)
	res := NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "starttls", "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "STLS not advertised" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if srv.sawVerb("USER", false) || srv.sawVerb("PASS", false) {
		t.Error("credentials were sent over cleartext")
	}
}

func TestPOP3Checker_WithoutCAPA(t *testing.T) {
	// No CAPA: a plain check still passes, and STLS is attempted rather
	// than assumed missing; the server's refusal fails the check.
	srv := startFakeMailServer(t, false, pop3Fake{noCapa: true}.serve)
	res := NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "success" || mailResultMetrics(t, res, "pop3").Capabilities != nil {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}

	srv = startFakeMailServer(t, false, func(c *fakeMailConn) {
		c.send("+OK ready")
		for {
			line, ok := c.readLine()
			if !ok {
				return
			}
			switch line {
			case "STLS":
				c.send("-ERR TLS not configured")
			case "QUIT":
				c.send("+OK bye")
				return
			default:
				c.send("-ERR unknown command")
			}
		}
	})
	res = NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "starttls"}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "STLS rejected: -ERR TLS not configured" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestPOP3Checker_BadGreetingSilentOversized(t *testing.T) {
	srv := startFakeMailServer(t, false, pop3Fake{greeting: "-ERR maildrop locked"}.serve)
	res := NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "greeting: server refused the session: -ERR maildrop locked" {
		t.Fatalf("bad greeting: status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}

	srv = startFakeMailServer(t, false, func(c *fakeMailConn) { c.holdSilent() })
	res = NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 1)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "greeting: timed out") {
		t.Fatalf("silent: status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}

	srv = startFakeMailServer(t, false, func(c *fakeMailConn) {
		c.send("+OK " + strings.Repeat("z", 9000))
		c.holdSilent()
	})
	res = NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "greeting: server line exceeds 8192 bytes" {
		t.Fatalf("oversized: status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestPOP3Checker_StalledAfterLogin(t *testing.T) {
	// A server that goes quiet after USER: the check fails at that step
	// within its timeout and never reports the password.
	srv := startFakeMailServer(t, true, func(c *fakeMailConn) {
		c.send("+OK ready")
		for {
			line, ok := c.readLine()
			if !ok {
				return
			}
			if strings.HasPrefix(line, "USER") {
				c.send("+OK")
				c.holdSilent()
				return
			}
			c.send("-ERR")
		}
	})
	res := NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "tls", "tls_skip_verify": true, "username": mailTestUser, "password": mailTestPass,
	}), 1)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "PASS: timed out") {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	assertNoSecret(t, res, mailTestUser, mailTestPass)
}

// A password holding a TAB or another control character is redacted from
// the message and from the metrics (banner, capabilities), in its raw form
// and in the form left once control characters are stripped.
func TestPOP3Checker_ControlCharacterPasswordIsRedacted(t *testing.T) {
	for name, pass := range map[string]string{"tab": "s3\tcr3t-Pw", "control": "s3\x01cr3t-Pw"} {
		t.Run(name, func(t *testing.T) {
			srv := startFakeMailServer(t, true, pop3Fake{
				greeting: "+OK ready " + pass,
				caps:     []string{"USER", "X-ECHO " + pass},
				user:     mailTestUser,
				pass:     "other",
			}.serve)
			res := NewPOP3Checker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
				"security": "tls", "tls_skip_verify": true, "username": mailTestUser, "password": pass,
			}), 5)
			msg := errText(res.ErrorMessage)
			if res.Status != "failure" || !strings.HasPrefix(msg, "authentication rejected") || !strings.HasSuffix(msg, "password ***") {
				t.Fatalf("status = %s (%s)", res.Status, msg)
			}
			m := mailResultMetrics(t, res, "pop3")
			if m.Banner != "ready ***" || !slices.Contains(m.Capabilities, "X-ECHO ***") {
				t.Errorf("banner = %q, capabilities = %q", m.Banner, m.Capabilities)
			}
			assertNoSecret(t, res, mailTestUser, pass)
		})
	}
}
