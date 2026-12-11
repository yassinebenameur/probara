package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMailMonitorConfigValidate(t *testing.T) {
	valid := []string{
		`{"host":"mail.example.com","security":"none"}`,
		`{"host":"mail.example.com","port":2525,"security":"starttls"}`,
		`{"host":"10.0.0.5","security":"tls","tls_skip_verify":true,"tls_server_name":"mail.example.com","tls_min_days_valid":14}`,
		`{"host":"mail.example.com","security":"tls","tls_min_days_valid":0}`,
		`{"host":"mail.example.com","security":"starttls","username":"probe","password":"pw"}`,
		`{"host":"mail.example.com","security":"tls","username":"probe","password":"***"}`, // the API's mask counts as set
		`{"host":"mail.example.com","security":"none","username":"probe","password":"pw","allow_plaintext_auth":true}`,
		`{"host":"mail.example.com","security":"none","allow_plaintext_auth":true}`, // inert without credentials
	}
	invalid := map[string]string{
		`{"security":"none"}`:                                                                     "host is required",
		`{"host":"bad host","security":"none"}`:                                                   "host must be a valid IP address or hostname",
		`{"host":"mail.example.com","port":70000,"security":"none"}`:                              "port must be between 1 and 65535",
		`{"host":"mail.example.com","port":-1,"security":"none"}`:                                 "port must be between 1 and 65535",
		`{"host":"mail.example.com"}`:                                                             "security is required",
		`{"host":"mail.example.com","security":"ssl"}`:                                            "security must be none, starttls or tls",
		`{"host":"mail.example.com","security":"STARTTLS"}`:                                       "security must be none, starttls or tls",
		`{"host":"mail.example.com","security":"none","tls_skip_verify":true}`:                    "tls_skip_verify requires security starttls or tls",
		`{"host":"mail.example.com","security":"none","tls_server_name":"a.example"}`:             "tls_server_name requires security starttls or tls",
		`{"host":"mail.example.com","security":"none","tls_min_days_valid":14}`:                   "tls_min_days_valid requires security starttls or tls",
		`{"host":"mail.example.com","security":"tls","tls_min_days_valid":-1}`:                    "tls_min_days_valid must be 0 or greater",
		`{"host":"mail.example.com","security":"tls","tls_server_name":"  "}`:                     "tls_server_name cannot be empty",
		`{"host":"mail.example.com","security":"tls","tls_server_name":"a b"}`:                    "tls_server_name must be a valid hostname or IP address",
		`{"host":"mail.example.com","security":"tls","username":"probe"}`:                         "username and password must be provided together",
		`{"host":"mail.example.com","security":"tls","password":"pw"}`:                            "username and password must be provided together",
		`{"host":"mail.example.com","security":"none","username":"probe","password":"pw"}`:        "credentials over security none would be sent in cleartext",
		`{"host":"mail.example.com","security":"tls","allow_plaintext_auth":true}`:                "allow_plaintext_auth applies only to security none",
		`{"host":"mail.example.com","security":"tls","username":"probe\r\nQUIT","password":"pw"}`: "username must not contain CR, LF or NUL",
		`{"host":"mail.example.com","security":"tls","username":"probe","password":"pw\nDELE 1"}`: "password must not contain CR, LF or NUL",
	}
	for _, decode := range []struct {
		kind     string
		validate func(raw string) error
	}{
		{"smtp", func(raw string) error {
			var c SMTPMonitorConfig
			if err := json.Unmarshal([]byte(raw), &c); err != nil {
				t.Fatal(err)
			}
			return c.Validate()
		}},
		{"imap", func(raw string) error {
			var c IMAPMonitorConfig
			if err := json.Unmarshal([]byte(raw), &c); err != nil {
				t.Fatal(err)
			}
			return c.Validate()
		}},
		{"pop3", func(raw string) error {
			var c POP3MonitorConfig
			if err := json.Unmarshal([]byte(raw), &c); err != nil {
				t.Fatal(err)
			}
			return c.Validate()
		}},
	} {
		for _, raw := range valid {
			if err := decode.validate(raw); err != nil {
				t.Errorf("%s %s: Validate() = %v, want nil", decode.kind, raw, err)
			}
		}
		for raw, want := range invalid {
			if err := decode.validate(raw); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s %s: Validate() = %v, want %q", decode.kind, raw, err, want)
			}
		}
	}
}

func TestSMTPMonitorConfigValidate(t *testing.T) {
	valid := []string{
		`{"host":"mx.example.com","security":"none","ehlo_name":"probe.example.com","expect_banner":"ESMTP Postfix"}`,
		`{"host":"mx.example.com","security":"none","ehlo_name":"[192.0.2.1]"}`,
		`{"host":"mx.example.com","security":"none","ehlo_name":"[IPv6:2001:db8::1]"}`,
	}
	for _, raw := range valid {
		var c SMTPMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("%s: Validate() = %v, want nil", raw, err)
		}
	}
	invalid := map[string]string{
		`{"host":"mx.example.com","security":"none","ehlo_name":"bad name"}`:                             "ehlo_name must be a hostname or an address literal",
		`{"host":"mx.example.com","security":"none","ehlo_name":"[999.0.0.1]"}`:                          "ehlo_name must be a hostname or an address literal",
		`{"host":"mx.example.com","security":"none","ehlo_name":"[IPv6:192.0.2.1]"}`:                     "ehlo_name must be a hostname or an address literal",
		`{"host":"mx.example.com","security":"none","ehlo_name":"a.example\r\nMAIL"}`:                    "ehlo_name must not contain CR, LF or NUL",
		`{"host":"mx.example.com","security":"none","expect_banner":"ESMTP\r\n"}`:                        "expect_banner must not contain CR, LF or NUL",
		`{"host":"mx.example.com","security":"none","expect_banner":"` + strings.Repeat("x", 257) + `"}`: "expect_banner must be at most 256 bytes",
	}
	for raw, want := range invalid {
		var c SMTPMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Validate() = %v, want %q", raw, err, want)
		}
	}
	if got := (SMTPMonitorConfig{}).EffectiveEHLOName(); got != "probara.invalid" {
		t.Errorf("default EHLO name = %q", got)
	}
}

func TestMailDefaultPort(t *testing.T) {
	cases := []struct {
		kind     MonitorType
		security string
		want     int
	}{
		{MonitorTypeSMTP, "none", 25},
		{MonitorTypeSMTP, "starttls", 587},
		{MonitorTypeSMTP, "tls", 465},
		{MonitorTypeIMAP, "none", 143},
		{MonitorTypeIMAP, "starttls", 143},
		{MonitorTypeIMAP, "tls", 993},
		{MonitorTypePOP3, "none", 110},
		{MonitorTypePOP3, "starttls", 110},
		{MonitorTypePOP3, "tls", 995},
		{MonitorTypeTCP, "tls", 0},
	}
	for _, tc := range cases {
		if got := MailDefaultPort(tc.kind, tc.security); got != tc.want {
			t.Errorf("MailDefaultPort(%s, %s) = %d, want %d", tc.kind, tc.security, got, tc.want)
		}
	}
	explicit := MailServerConfig{Host: "h", Port: 2525, Security: "tls"}
	if got := explicit.EffectivePort(MonitorTypeSMTP); got != 2525 {
		t.Errorf("explicit port = %d", got)
	}
	if got := (MailServerConfig{Security: "tls"}).EffectivePort(MonitorTypeIMAP); got != 993 {
		t.Errorf("default imaps port = %d", got)
	}
	name := MailServerConfig{Host: " 10.0.0.5 "}
	if got := name.ServerName(); got != "10.0.0.5" {
		t.Errorf("ServerName default = %q", got)
	}
	name.TLSServerName = " mail.example.com "
	if got := name.ServerName(); got != "mail.example.com" {
		t.Errorf("ServerName override = %q", got)
	}
}
