package worker

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestIMAPChecker_Plain(t *testing.T) {
	srv := startFakeMailServer(t, false, imapFake{caps: "IMAP4rev1 STARTTLS LOGINDISABLED"}.serve)
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	m := mailResultMetrics(t, res, "imap")
	if m.Banner != "[CAPABILITY IMAP4rev1] fake ready" || strings.Join(m.Capabilities, " ") != "IMAP4rev1 STARTTLS LOGINDISABLED" {
		t.Errorf("banner %q caps %v", m.Banner, m.Capabilities)
	}
	if m.TLS != nil || m.Authenticated != nil {
		t.Errorf("metrics = %+v", m)
	}
	for _, verb := range []string{"SELECT", "EXAMINE", "FETCH", "LOGIN"} {
		if srv.sawVerb(verb, true) {
			t.Errorf("check sent %s", verb)
		}
	}
	if !srv.sawVerb("LOGOUT", true) {
		t.Error("check did not LOGOUT")
	}
}

func TestIMAPChecker_StartTLSLogin(t *testing.T) {
	fake := imapFake{
		caps:    "IMAP4rev1 STARTTLS LOGINDISABLED",
		capsTLS: "IMAP4rev1 AUTH=PLAIN",
		user:    mailTestUser, pass: mailTestPass,
	}
	srv := startFakeMailServer(t, false, fake.serve)
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "starttls", "tls_skip_verify": true, "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	m := mailResultMetrics(t, res, "imap")
	if m.Authenticated == nil || !*m.Authenticated || m.TLS == nil || m.TLSMs == nil || m.AuthMs == nil {
		t.Errorf("metrics = %+v", m)
	}
	if strings.Join(m.Capabilities, " ") != "IMAP4rev1 AUTH=PLAIN" {
		t.Errorf("caps after STARTTLS = %v", m.Capabilities)
	}
	// The non-ASCII password travelled as a literal; the username quoted.
	var login string
	for _, line := range srv.lines() {
		if strings.Contains(line, "LOGIN") {
			login = line
		}
	}
	if !strings.HasSuffix(login, `LOGIN "probe@example.com" {16}`) {
		t.Errorf("LOGIN line = %q", login)
	}
	assertNoSecret(t, res, mailTestUser, mailTestPass)
}

func TestIMAPChecker_ImplicitTLSQuotedLogin(t *testing.T) {
	pass := `a "quoted\ pass`
	srv := startFakeMailServer(t, true, imapFake{caps: "IMAP4rev1", user: mailTestUser, pass: pass}.serve)
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "tls", "tls_skip_verify": true, "tls_min_days_valid": 30, "username": mailTestUser, "password": pass,
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if m := mailResultMetrics(t, res, "imap"); m.TLS == nil || m.TLSVersion == "" {
		t.Errorf("metrics = %+v", m)
	}
}

func TestIMAPChecker_QuotedPasswordEchoIsRedacted(t *testing.T) {
	pass := `pa"ss\word`
	// The capability list carries the quoted spelling too, so the metrics
	// are exercised as well as the message.
	srv := startFakeMailServer(t, true, imapFake{caps: "IMAP4rev1 X-ECHO=" + imapQuote(pass), echoBad: true}.serve)
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "tls", "tls_skip_verify": true, "username": "bob", "password": pass,
	}), 5)
	msg := errText(res.ErrorMessage)
	if res.Status != "failure" || msg != `LOGIN rejected: BAD Invalid arguments: LOGIN "bob" "***"` {
		t.Fatalf("status = %s (%s)", res.Status, msg)
	}
	if m := mailResultMetrics(t, res, "imap"); !slices.Contains(m.Capabilities, `X-ECHO="***"`) {
		t.Errorf("capabilities = %q", m.Capabilities)
	}
	assertNoSecret(t, res, "bob", pass)
}

func TestIMAPChecker_LoginRejected(t *testing.T) {
	srv := startFakeMailServer(t, true, imapFake{caps: "IMAP4rev1", user: mailTestUser, pass: "other"}.serve)
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "tls", "tls_skip_verify": true, "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "authentication rejected: NO [AUTHENTICATIONFAILED]") {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if m := mailResultMetrics(t, res, "imap"); m.Authenticated == nil || *m.Authenticated {
		t.Errorf("authenticated = %v, want false", m.Authenticated)
	}
	assertNoSecret(t, res, mailTestUser, mailTestPass)
}

func TestIMAPChecker_StartTLSNotAdvertised(t *testing.T) {
	srv := startFakeMailServer(t, false, imapFake{caps: "IMAP4rev1"}.serve)
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "starttls", "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "STARTTLS not advertised" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if srv.sawVerb("LOGIN", true) {
		t.Error("credentials were sent over cleartext")
	}
}

func TestIMAPChecker_LoginDisabledIsNeverSent(t *testing.T) {
	srv := startFakeMailServer(t, false, imapFake{caps: "IMAP4rev1 LOGINDISABLED", user: mailTestUser, pass: mailTestPass}.serve)
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "none", "allow_plaintext_auth": true, "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "LOGIN disabled: the server advertises LOGINDISABLED") {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if srv.sawVerb("LOGIN", true) {
		t.Error("LOGIN sent despite LOGINDISABLED")
	}
	if m := mailResultMetrics(t, res, "imap"); m.Authenticated != nil {
		t.Errorf("authenticated = %v, want unset (no login attempted)", *m.Authenticated)
	}
}

func TestIMAPChecker_PreauthAndBadGreeting(t *testing.T) {
	srv := startFakeMailServer(t, false, imapFake{greeting: "* PREAUTH welcome", caps: "IMAP4rev1"}.serve)
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "success" || !mailResultMetrics(t, res, "imap").Preauth {
		t.Fatalf("PREAUTH: status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}

	srv = startFakeMailServer(t, false, imapFake{greeting: "* BYE too many connections"}.serve)
	res = NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "greeting: server refused the session: * BYE too many connections" {
		t.Fatalf("BYE: status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}

	srv = startFakeMailServer(t, false, imapFake{greeting: "220 this is smtp"}.serve)
	res = NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "greeting: unexpected greeting: 220 this is smtp" {
		t.Fatalf("wrong protocol: status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestIMAPChecker_SkipsLiterals(t *testing.T) {
	srv := startFakeMailServer(t, false, func(c *fakeMailConn) {
		c.send("* OK ready")
		line, _ := c.readLine()
		tag, _, _ := strings.Cut(line, " ")
		c.send("* CAPABILITY IMAP4rev1", "* ID {12}")
		c.send(tag + " fake OK") // literal bytes: "a1 fake OK\r\n" is 12 bytes, not a completion
		c.send(tag + " OK done")
		for {
			line, ok := c.readLine()
			if !ok {
				return
			}
			tag, _, _ := strings.Cut(line, " ")
			c.send(tag + " OK")
		}
	})
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestIMAPChecker_SilentAndOversized(t *testing.T) {
	srv := startFakeMailServer(t, false, func(c *fakeMailConn) { c.holdSilent() })
	res := NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 1)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "greeting: timed out") {
		t.Fatalf("silent: status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}

	srv = startFakeMailServer(t, false, func(c *fakeMailConn) {
		c.send("* OK ready")
		if _, ok := c.readLine(); ok {
			c.send("* CAPABILITY " + strings.Repeat("X", 9000))
		}
		c.holdSilent()
	})
	res = NewIMAPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "CAPABILITY: server line exceeds 8192 bytes" {
		t.Fatalf("oversized: status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}
