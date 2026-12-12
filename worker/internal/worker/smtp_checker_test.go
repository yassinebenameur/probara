package worker

import (
	"context"
	"strings"
	"testing"
	"time"
)

const (
	mailTestUser = "probe@example.com"
	mailTestPass = "s3cr3t-Pässword"
)

func TestSMTPChecker_Plain(t *testing.T) {
	srv := startFakeMailServer(t, false, smtpFake{caps: []string{"PIPELINING", "SIZE 1000"}}.serve)
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "none", "expect_banner": "ESMTP",
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	m := mailResultMetrics(t, res, "smtp")
	if m.Banner != "mail.test ESMTP fake" || strings.Join(m.Capabilities, ",") != "PIPELINING,SIZE 1000" {
		t.Errorf("banner %q caps %v", m.Banner, m.Capabilities)
	}
	if m.TLS != nil || m.TLSMs != nil || m.Authenticated != nil || m.GreetingMs == nil || m.Port != srv.port || m.Security != "none" {
		t.Errorf("metrics = %+v", m)
	}
	// A check never sends mail.
	for _, verb := range []string{"MAIL", "RCPT", "DATA", "AUTH"} {
		if srv.sawVerb(verb, false) {
			t.Errorf("check sent %s", verb)
		}
	}
	if !srv.sawVerb("QUIT", false) {
		t.Error("check did not QUIT")
	}
}

func TestSMTPChecker_StartTLSLogin(t *testing.T) {
	fake := smtpFake{
		caps:    []string{"PIPELINING", "STARTTLS"},
		capsTLS: []string{"PIPELINING", "AUTH PLAIN LOGIN"},
		user:    mailTestUser, pass: mailTestPass,
	}
	srv := startFakeMailServer(t, false, fake.serve)
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "starttls", "tls_skip_verify": true, "tls_min_days_valid": 14,
		"username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	m := mailResultMetrics(t, res, "smtp")
	if m.Authenticated == nil || !*m.Authenticated || m.AuthMs == nil || m.TLSMs == nil || m.TLSVersion == "" {
		t.Errorf("metrics = %+v", m)
	}
	if m.TLS == nil || m.TLS.DaysUntilExpiry == nil || !strings.Contains(m.TLS.Subject, "mail.test") {
		t.Errorf("certificate = %+v", m.TLS)
	}
	// The capability list is the one sent over TLS.
	if strings.Join(m.Capabilities, ",") != "PIPELINING,AUTH PLAIN LOGIN" {
		t.Errorf("caps = %v", m.Capabilities)
	}
	assertNoSecret(t, res, mailTestUser, mailTestPass)
}

func TestSMTPChecker_ImplicitTLSAuthLogin(t *testing.T) {
	fake := smtpFake{caps: []string{"AUTH LOGIN"}, user: mailTestUser, pass: mailTestPass}
	srv := startFakeMailServer(t, true, fake.serve)
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "tls", "tls_skip_verify": true, "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	m := mailResultMetrics(t, res, "smtp")
	if m.TLS == nil || m.Authenticated == nil || !*m.Authenticated {
		t.Errorf("metrics = %+v", m)
	}
	if !srv.sawVerb("AUTH", false) {
		t.Error("expected AUTH LOGIN")
	}
}

func TestSMTPChecker_LoginRejectedNeverLeaksPassword(t *testing.T) {
	for _, caps := range [][]string{{"AUTH PLAIN"}, {"AUTH=LOGIN"}} {
		fake := smtpFake{caps: caps, user: mailTestUser, pass: "other"}
		srv := startFakeMailServer(t, true, fake.serve)
		res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
			"security": "tls", "tls_skip_verify": true, "username": mailTestUser, "password": mailTestPass,
		}), 5)
		if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "authentication rejected: 535") {
			t.Fatalf("%v: status = %s (%s)", caps, res.Status, errText(res.ErrorMessage))
		}
		m := mailResultMetrics(t, res, "smtp")
		if m.Authenticated == nil || *m.Authenticated {
			t.Errorf("authenticated = %v, want false", m.Authenticated)
		}
		if !strings.Contains(errText(res.ErrorMessage), "***") {
			t.Errorf("the echoed password should read ***: %s", errText(res.ErrorMessage))
		}
		assertNoSecret(t, res, mailTestUser, mailTestPass)
	}
}

func TestSMTPChecker_StartTLSNotAdvertised(t *testing.T) {
	srv := startFakeMailServer(t, false, smtpFake{caps: []string{"AUTH PLAIN"}}.serve)
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "starttls", "username": mailTestUser, "password": mailTestPass,
	}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "STARTTLS not advertised" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	// No fallback to cleartext: credentials never left the client.
	if srv.sawVerb("AUTH", false) {
		t.Error("credentials were sent over cleartext")
	}
}

func TestSMTPChecker_EHLORefusedFallsBackToHELO(t *testing.T) {
	srv := startFakeMailServer(t, false, smtpFake{ehloUnsupported: true}.serve)
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "none", "ehlo_name": "probe.example.com",
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if !srv.sawVerb("HELO", false) {
		t.Error("expected a HELO fallback")
	}
	if lines := srv.lines(); len(lines) == 0 || lines[0] != "EHLO probe.example.com" {
		t.Errorf("first command = %v", lines)
	}
	// HELO advertises nothing, so STARTTLS cannot be offered.
	srv2 := startFakeMailServer(t, false, smtpFake{ehloUnsupported: true}.serve)
	res = NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv2, map[string]any{"security": "starttls"}), 5)
	if errText(res.ErrorMessage) != "STARTTLS not advertised" {
		t.Errorf("HELO + starttls: %s", errText(res.ErrorMessage))
	}
}

func TestSMTPChecker_BadGreetingAndBanner(t *testing.T) {
	srv := startFakeMailServer(t, false, smtpFake{greeting: []string{"554 5.3.2 no service\x07 here"}}.serve)
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "greeting: server refused the session: 554 5.3.2 no service here" {
		t.Fatalf("status = %s (%q)", res.Status, errText(res.ErrorMessage))
	}

	srv = startFakeMailServer(t, false, smtpFake{greeting: []string{"220-mail.test first", "220 Microsoft ESMTP"}}.serve)
	res = NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "none", "expect_banner": "Postfix",
	}), 5)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), `greeting: banner does not contain "Postfix"`) {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if m := mailResultMetrics(t, res, "smtp"); m.Banner != "mail.test first Microsoft ESMTP" {
		t.Errorf("banner = %q", m.Banner)
	}
}

func TestSMTPChecker_StartTLSInjectionRefused(t *testing.T) {
	srv := startFakeMailServer(t, false, smtpFake{caps: []string{"STARTTLS"}, injectAfterTLS: true}.serve)
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "starttls", "tls_skip_verify": true,
	}), 5)
	// The injected bytes race the client's handshake: they are either still
	// buffered when the upgrade starts (refused by name) or reach the TLS
	// handshake as raw bytes and break it. Both refuse the session; neither
	// reads them as a protected reply.
	msg := errText(res.ErrorMessage)
	if res.Status != "failure" || (msg != "STARTTLS: server sent data before the TLS handshake" &&
		!strings.HasPrefix(msg, "STARTTLS: TLS handshake: ")) {
		t.Fatalf("status = %s (%s)", res.Status, msg)
	}
}

func TestSMTPChecker_UntrustedCertificateFails(t *testing.T) {
	srv := startFakeMailServer(t, true, smtpFake{}.serve)
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{
		"security": "tls", "tls_server_name": "mail.test",
	}), 5)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "tls: TLS handshake:") {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestSMTPChecker_SilentServerHitsDeadline(t *testing.T) {
	srv := startFakeMailServer(t, false, func(c *fakeMailConn) { c.holdSilent() })
	began := time.Now()
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 1)
	if res.Status != "failure" || !strings.HasPrefix(errText(res.ErrorMessage), "greeting: timed out") {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("check took %s, want about the 1s timeout", took)
	}
}

func TestSMTPChecker_OversizedLine(t *testing.T) {
	srv := startFakeMailServer(t, false, func(c *fakeMailConn) {
		c.send("220-" + strings.Repeat("x", 9000))
		c.holdSilent()
	})
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "failure" || errText(res.ErrorMessage) != "greeting: server line exceeds 8192 bytes" {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestSMTPChecker_EndlessReplyHitsReadCap(t *testing.T) {
	srv := startFakeMailServer(t, false, func(c *fakeMailConn) {
		line := "220-" + strings.Repeat("y", 1000)
		for i := 0; i < 100; i++ {
			c.send(line)
		}
		c.holdSilent()
	})
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, map[string]any{"security": "none"}), 5)
	if res.Status != "failure" || !strings.Contains(errText(res.ErrorMessage), "server sent more than") {
		t.Fatalf("status = %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestSMTPChecker_PlaintextAuthOnlyWhenAllowed(t *testing.T) {
	fake := smtpFake{caps: []string{"AUTH PLAIN"}, user: mailTestUser, pass: mailTestPass}
	srv := startFakeMailServer(t, false, fake.serve)
	cfg := map[string]any{"security": "none", "username": mailTestUser, "password": mailTestPass}
	res := NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, cfg), 5)
	if res.Status != "error" || !strings.Contains(errText(res.ErrorMessage), "allow_plaintext_auth") {
		t.Fatalf("without allow_plaintext_auth: %s (%s)", res.Status, errText(res.ErrorMessage))
	}
	if srv.sawVerb("AUTH", false) {
		t.Fatal("credentials sent without allow_plaintext_auth")
	}
	cfg["allow_plaintext_auth"] = true
	res = NewSMTPChecker(false, nil).Check(context.Background(), mailConfig(t, srv, cfg), 5)
	if res.Status != "success" {
		t.Fatalf("with allow_plaintext_auth: %s (%s)", res.Status, errText(res.ErrorMessage))
	}
}

func TestMailCheckers_SSRFBlockedIsError(t *testing.T) {
	cfg := []byte(`{"host":"127.0.0.1","port":25,"security":"none"}`)
	for name, checker := range map[string]Checker{
		"smtp": NewSMTPChecker(true, nil),
		"imap": NewIMAPChecker(true, nil),
		"pop3": NewPOP3Checker(true, nil),
	} {
		res := checker.Check(context.Background(), cfg, 2)
		if res.Status != "error" || !strings.HasPrefix(errText(res.ErrorMessage), "connect:") {
			t.Errorf("%s: status = %s (%s), want a policy error", name, res.Status, errText(res.ErrorMessage))
		}
	}
}

func TestMailCheckers_InvalidConfigIsError(t *testing.T) {
	cfg := []byte(`{"host":"127.0.0.1","security":"none","username":"u","password":"p"}`)
	for name, checker := range map[string]Checker{
		"smtp": NewSMTPChecker(false, nil),
		"imap": NewIMAPChecker(false, nil),
		"pop3": NewPOP3Checker(false, nil),
	} {
		res := checker.Check(context.Background(), cfg, 2)
		if res.Status != "error" || strings.Contains(errText(res.ErrorMessage), `"p"`) {
			t.Errorf("%s: status = %s (%s)", name, res.Status, errText(res.ErrorMessage))
		}
	}
}

func TestMailSessionText(t *testing.T) {
	s := &mailSession{secrets: mailCredentialSecrets("u", "hunter2")}
	got := s.text("535 bad\x00 pass\r\n hun\x1bter2 and " + strings.Repeat("z", 300))
	if strings.Contains(got, "hunter2") || strings.ContainsAny(got, "\x00\x1b\r\n") {
		t.Fatalf("text = %q", got)
	}
	if !strings.HasPrefix(got, "535 bad pass *** and zzz") || len([]rune(got)) > mailServerTextMaxRunes+1 {
		t.Fatalf("text = %q", got)
	}
	if truncateBytes("ééé", 3) != "é" {
		t.Fatalf("truncateBytes cut through a rune: %q", truncateBytes("ééé", 3))
	}
}
