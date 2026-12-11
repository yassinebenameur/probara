package models

import (
	"fmt"
	"net"
	"strings"
)

// Mail server monitors (smtp, imap, pop3) check a mail server's handshake
// and, with credentials, its login. A check never sends mail, never selects a
// mailbox and never retrieves or deletes a message: it leaves nothing on the
// server (worker/internal/worker/mail_common.go holds the protocol code).

// Mail connection security: how the session reaches TLS.
const (
	MailSecurityNone     = "none"     // cleartext for the whole session
	MailSecurityStartTLS = "starttls" // upgrade in-band (STARTTLS / STLS); the server must advertise it
	MailSecurityTLS      = "tls"      // implicit TLS from the first byte (465, 993, 995)
)

// mailExpectBannerMaxLen bounds expect_banner: the checker records at most
// 256 bytes of greeting, so a longer substring could never match.
const mailExpectBannerMaxLen = 256

// MailServerConfig is the part of a mail monitor's config every protocol
// shares. Port 0 means the protocol's conventional port for the security
// mode (MailDefaultPort).
type MailServerConfig struct {
	Host string `json:"host"`
	// Port defaults by type and security when 0 or absent.
	Port int `json:"port,omitempty"`
	// Security is required: none, starttls or tls (implicit TLS).
	Security string `json:"security"`
	// TLSSkipVerify accepts self-signed or mismatched certificates.
	TLSSkipVerify bool `json:"tls_skip_verify,omitempty"`
	// TLSServerName overrides the SNI and verification name (default: host).
	TLSServerName string `json:"tls_server_name,omitempty"`
	// TLSMinDaysValid opens a tls_expiry alert when a certificate of the
	// presented chain has fewer days left (shared/tlscert), as for tcp. The
	// check itself still passes; it requires starttls or tls.
	TLSMinDaysValid *int `json:"tls_min_days_valid,omitempty"`
	// Username and Password are an optional login pair. Password is a
	// monitor secret (shared/secrets MonitorSecretFields).
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// AllowPlaintextAuth lets a security none monitor send its credentials
	// in cleartext. Without it, credentials need starttls or tls.
	AllowPlaintextAuth bool `json:"allow_plaintext_auth,omitempty"`
}

// SMTPMonitorConfig is an smtp monitor's config.
type SMTPMonitorConfig struct {
	MailServerConfig
	// EHLOName is the name sent in EHLO/HELO (default MailDefaultEHLOName).
	EHLOName string `json:"ehlo_name,omitempty"`
	// ExpectBanner, when set, must appear in the 220 greeting.
	ExpectBanner string `json:"expect_banner,omitempty"`
}

// IMAPMonitorConfig is an imap monitor's config.
type IMAPMonitorConfig struct {
	MailServerConfig
}

// POP3MonitorConfig is a pop3 monitor's config.
type POP3MonitorConfig struct {
	MailServerConfig
}

// MailDefaultEHLOName is the EHLO name when ehlo_name is unset: a reserved
// .invalid name, so the check never claims to be a real host.
const MailDefaultEHLOName = "probara.invalid"

// IsMailMonitorType reports whether t is smtp, imap or pop3.
func IsMailMonitorType(t MonitorType) bool {
	return t == MonitorTypeSMTP || t == MonitorTypeIMAP || t == MonitorTypePOP3
}

// MailDefaultPort is the conventional port of a mail protocol for a security
// mode: 25/587/465 for smtp, 143/143/993 for imap, 110/110/995 for pop3. It
// returns 0 for anything else.
func MailDefaultPort(t MonitorType, security string) int {
	implicit := strings.EqualFold(strings.TrimSpace(security), MailSecurityTLS)
	switch t {
	case MonitorTypeSMTP:
		if implicit {
			return 465
		}
		if strings.EqualFold(strings.TrimSpace(security), MailSecurityStartTLS) {
			return 587
		}
		return 25
	case MonitorTypeIMAP:
		if implicit {
			return 993
		}
		return 143
	case MonitorTypePOP3:
		if implicit {
			return 995
		}
		return 110
	}
	return 0
}

// EffectivePort is the port the worker dials: port, else MailDefaultPort.
func (c MailServerConfig) EffectivePort(t MonitorType) int {
	if c.Port > 0 {
		return c.Port
	}
	return MailDefaultPort(t, c.Security)
}

// UsesTLS reports whether the session reaches TLS (starttls or tls).
func (c MailServerConfig) UsesTLS() bool {
	return c.Security == MailSecurityStartTLS || c.Security == MailSecurityTLS
}

// HasCredentials reports whether a login is configured.
func (c MailServerConfig) HasCredentials() bool {
	return strings.TrimSpace(c.Username) != ""
}

// ServerName is the TLS identity the handshake asks for and verifies:
// tls_server_name when set, else the host.
func (c MailServerConfig) ServerName() string {
	if name := strings.TrimSpace(c.TLSServerName); name != "" {
		return name
	}
	return strings.TrimSpace(c.Host)
}

// Validate checks the fields every mail protocol shares. The worker runs it
// on every job too, and the API on configs whose password may be the "***"
// mask (which counts as set).
func (c MailServerConfig) Validate() error {
	// Username and password are written into protocol command lines; a CR,
	// LF or NUL would let them inject a command of their own.
	for _, f := range []struct{ name, value string }{
		{"host", c.Host},
		{"tls_server_name", c.TLSServerName},
		{"username", c.Username},
		{"password", c.Password},
	} {
		if strings.ContainsAny(f.value, "\r\n\x00") {
			return fmt.Errorf("%s must not contain CR, LF or NUL characters", f.name)
		}
	}
	host := strings.TrimSpace(c.Host)
	if host == "" {
		return fmt.Errorf("host is required")
	}
	if net.ParseIP(host) == nil && !IsValidHostname(host) {
		return fmt.Errorf("host must be a valid IP address or hostname")
	}
	if c.Port < 0 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535 (or omitted for the default)")
	}
	switch c.Security {
	case MailSecurityNone, MailSecurityStartTLS, MailSecurityTLS:
	case "":
		return fmt.Errorf("security is required: none, starttls or tls")
	default:
		return fmt.Errorf("security must be none, starttls or tls")
	}

	// The certificate fields only mean something after a handshake: refuse
	// them on a cleartext session rather than store a threshold that never
	// fires.
	if !c.UsesTLS() {
		switch {
		case c.TLSSkipVerify:
			return fmt.Errorf("tls_skip_verify requires security starttls or tls")
		case c.TLSServerName != "":
			return fmt.Errorf("tls_server_name requires security starttls or tls")
		case c.TLSMinDaysValid != nil:
			return fmt.Errorf("tls_min_days_valid requires security starttls or tls")
		}
	}
	if c.TLSMinDaysValid != nil && *c.TLSMinDaysValid < 0 {
		return fmt.Errorf("tls_min_days_valid must be 0 or greater")
	}
	if c.TLSServerName != "" {
		name := strings.TrimSpace(c.TLSServerName)
		if name == "" {
			return fmt.Errorf("tls_server_name cannot be empty")
		}
		if !isHostOrIP(strings.TrimSuffix(name, ".")) {
			return fmt.Errorf("tls_server_name must be a valid hostname or IP address")
		}
	}

	// A login is a pair.
	if c.HasCredentials() != (c.Password != "") {
		return fmt.Errorf("username and password must be provided together")
	}
	// Credentials never cross a cleartext channel unless the operator said
	// so twice: security none AND allow_plaintext_auth.
	if c.AllowPlaintextAuth && c.Security != MailSecurityNone {
		return fmt.Errorf("allow_plaintext_auth applies only to security none")
	}
	if c.HasCredentials() && c.Security == MailSecurityNone && !c.AllowPlaintextAuth {
		return fmt.Errorf("credentials over security none would be sent in cleartext: use starttls or tls, or set allow_plaintext_auth")
	}
	return nil
}

// Validate checks an smtp config.
func (c SMTPMonitorConfig) Validate() error {
	if err := c.MailServerConfig.Validate(); err != nil {
		return err
	}
	if strings.ContainsAny(c.EHLOName, "\r\n\x00") {
		return fmt.Errorf("ehlo_name must not contain CR, LF or NUL characters")
	}
	if c.EHLOName != "" && !validEHLOName(c.EHLOName) {
		return fmt.Errorf("ehlo_name must be a hostname or an address literal such as [192.0.2.1]")
	}
	if strings.ContainsAny(c.ExpectBanner, "\r\n\x00") {
		return fmt.Errorf("expect_banner must not contain CR, LF or NUL characters")
	}
	if len(c.ExpectBanner) > mailExpectBannerMaxLen {
		return fmt.Errorf("expect_banner must be at most %d bytes", mailExpectBannerMaxLen)
	}
	return nil
}

// EffectiveEHLOName is ehlo_name, else MailDefaultEHLOName.
func (c SMTPMonitorConfig) EffectiveEHLOName() string {
	if c.EHLOName != "" {
		return c.EHLOName
	}
	return MailDefaultEHLOName
}

// validEHLOName accepts what RFC 5321 allows after EHLO: a domain or an
// address literal ([192.0.2.1], [IPv6:2001:db8::1]).
func validEHLOName(name string) bool {
	if strings.HasPrefix(name, "[") && strings.HasSuffix(name, "]") {
		inner := strings.TrimSuffix(strings.TrimPrefix(name, "["), "]")
		if v6, ok := strings.CutPrefix(inner, "IPv6:"); ok {
			ip := net.ParseIP(v6)
			return ip != nil && ip.To4() == nil
		}
		ip := net.ParseIP(inner)
		return ip != nil && ip.To4() != nil
	}
	return IsValidHostname(name)
}
