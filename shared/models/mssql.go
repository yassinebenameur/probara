package models

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// MSSQLDefaultPort is the port an mssql monitor dials when port is unset.
const MSSQLDefaultPort = 1433

// MSSQLMonitorConfig represents configuration for Microsoft SQL Server
// monitors: connect, log in, optionally run an assertion query, and measure
// latency. Connection is configured either via `connection_string` (a
// sqlserver:// URI, or an ADO `server=…;user id=…` / `odbc:` connection
// string) or via the discrete fields. `password` and `connection_string` are
// secret fields (see shared/secrets.MonitorSecretFields). SQL Server logins
// never use client certificates, so only the CA part of DBTLSConfig applies.
//
// The shared rules of the database types (host/port, username, query and
// value assertion, TLS material, latency thresholds) live in the API's
// database validators; Validate holds the rules only this type has, which
// the worker applies again before it parses a connection string.
type MSSQLMonitorConfig struct {
	ConnectionString string `json:"connection_string,omitempty"`
	Host             string `json:"host,omitempty"`
	Port             int    `json:"port,omitempty"`     // default 1433
	Database         string `json:"database,omitempty"` // optional; empty = the login's default database
	Username         string `json:"username,omitempty"`
	Password         string `json:"password,omitempty"`
	TLSEnabled       *bool  `json:"tls_enabled,omitempty"`
	TLSSkipVerify    *bool  `json:"tls_skip_verify,omitempty"` // both also apply on top of a connection string
	DBTLSConfig
	Query *string `json:"query,omitempty"` // optional assertion: must return >= 1 row
	// QueryValueOp/QueryValue assert on the first column of the query's first
	// row — same ops as Postgres.
	QueryValueOp  string `json:"query_value_op,omitempty"`
	QueryValue    string `json:"query_value,omitempty"`
	MaxLatencyMs  *int64 `json:"max_latency_ms,omitempty"`
	WarnLatencyMs *int64 `json:"warn_latency_ms,omitempty"`
}

// Validate applies the SQL Server-specific rules to a config whose
// connection_string is the real value, as the worker holds it.
func (c MSSQLMonitorConfig) Validate() error {
	return c.validate(true)
}

// ValidateWithoutConnectionString applies the rules that do not read the
// connection string. The API uses it when the submitted connection_string
// stands in for a stored one ("***" or an encrypted envelope) it cannot read;
// the worker always validates the decrypted value with Validate.
func (c MSSQLMonitorConfig) ValidateWithoutConnectionString() error {
	return c.validate(false)
}

func (c MSSQLMonitorConfig) validate(connectionStringKnown bool) error {
	cs := strings.TrimSpace(c.ConnectionString)
	if cs != "" && connectionStringKnown {
		if err := ValidateMSSQLConnectionString(cs); err != nil {
			return err
		}
	}
	if strings.TrimSpace(mssqlOptionalString(c.TLSClientCertPem)) != "" || strings.TrimSpace(mssqlOptionalString(c.TLSClientKeyPem)) != "" {
		return fmt.Errorf("SQL Server does not use client certificates; remove tls_client_cert_pem and tls_client_key_pem")
	}
	var tls mssqlConnectionStringTLS
	if connectionStringKnown {
		tls = mssqlReadConnectionStringTLS(cs)
	}
	if c.requestsTLSOverConnectionString() && tls.off {
		return ErrMSSQLTLSContradiction
	}
	// A CA only means something when the certificate is verified; otherwise
	// the form would show certificates as configured while nothing checks
	// them.
	if strings.TrimSpace(mssqlOptionalString(c.TLSCAPem)) != "" {
		if c.TLSSkipVerify != nil && *c.TLSSkipVerify {
			return fmt.Errorf("tls_ca_pem has no effect with tls_skip_verify; remove one of them")
		}
		switch {
		case cs == "":
			if c.TLSEnabled == nil || !*c.TLSEnabled {
				return fmt.Errorf("tls_ca_pem requires tls_enabled")
			}
		case c.requestsTLSOverConnectionString() && !tls.named && !tls.trusted:
			// tls_enabled supplies the encrypt=true the string leaves out.
		case connectionStringKnown && !MSSQLConnectionStringVerifiesCertificate(cs):
			return fmt.Errorf("tls_ca_pem requires a connection string that encrypts and verifies the certificate: set encrypt=true (or strict) and leave TrustServerCertificate off")
		}
	}
	return nil
}

// requestsTLSOverConnectionString reports whether tls_enabled is set next to
// a connection string. Where the string has no encrypt parameter it then
// means encrypt=true, verified unless the string sets TrustServerCertificate
// or tls_skip_verify is on; where the string turns encryption off it is
// ErrMSSQLTLSContradiction.
func (c MSSQLMonitorConfig) requestsTLSOverConnectionString() bool {
	return boolSet(c.TLSEnabled) && strings.TrimSpace(c.ConnectionString) != ""
}

// mssqlConnectionStringTLS is what a connection string says about TLS:
// whether it has an encrypt parameter, whether one turns encryption off
// (disable, or false and its synonyms: login packet only), and whether it
// sets TrustServerCertificate.
type mssqlConnectionStringTLS struct {
	named, off, trusted bool
}

func mssqlReadConnectionStringTLS(cs string) mssqlConnectionStringTLS {
	var out mssqlConnectionStringTLS
	for _, pair := range mssqlConnectionStringPairs(cs) {
		switch pair.key {
		case "encrypt":
			out.named = true
			switch pair.value {
			case "disable", "optional", "no", "0", "f", "false":
				out.off = true
			}
		case "trustservercertificate":
			switch pair.value {
			case "false", "no", "0", "f":
			default:
				out.trusted = true
			}
		}
	}
	return out
}

// mssqlConnectionStringPair is one key=value candidate found in a connection
// string, both normalized for comparison.
type mssqlConnectionStringPair struct {
	key, value string
}

// mssqlConnectionStringPairs splits a connection string into every key=value
// pair any of the driver's three syntaxes could see in it: URL query
// parameters (&-separated, percent-encoded), ADO (;-separated) and odbc:
// (;-separated). It deliberately ignores which syntax the driver will pick
// (the driver decides on an exact, case-sensitive prefix) and splits on all
// separators at once, so it over-reports: a separator inside a quoted or
// braced value adds a pair that is not real, but no real key can hide.
func mssqlConnectionStringPairs(cs string) []mssqlConnectionStringPair {
	isSeparator := func(r rune) bool { return r == ';' || r == '&' || r == '?' || r == '#' }
	var pairs []mssqlConnectionStringPair
	for _, part := range strings.FieldsFunc(cs, isSeparator) {
		key, value, found := strings.Cut(part, "=")
		if !found {
			continue
		}
		nk := normalizeMSSQLKey(key)
		// "odbc:server=…" and "sqlserver://h/x?…" leave a prefix on the
		// first key.
		nk = strings.TrimPrefix(nk, "odbc:")
		pairs = append(pairs, mssqlConnectionStringPair{key: nk, value: normalizeMSSQLValue(value)})
		if decoded, err := url.QueryUnescape(key); err == nil && decoded != key {
			pairs = append(pairs, mssqlConnectionStringPair{key: normalizeMSSQLKey(decoded), value: normalizeMSSQLValue(value)})
		}
	}
	return pairs
}

// normalizeMSSQLKey folds a key the way every driver syntax compares it
// (lower case) and also drops whitespace, quotes and braces, so "Server
// Certificate", " certificate " and "{certificate}" all compare equal.
func normalizeMSSQLKey(key string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '"' || r == '\'' || r == '{' || r == '}' {
			return -1
		}
		return r
	}, strings.ToLower(key))
}

func normalizeMSSQLValue(value string) string {
	if decoded, err := url.QueryUnescape(value); err == nil {
		value = decoded
	}
	return strings.ToLower(strings.Trim(strings.TrimSpace(value), `"'{}`))
}

// mssqlFileParameters are the go-mssqldb keys whose value is a path the
// driver reads while it parses the connection string (a CA, or a pinned
// server certificate). "server certificate" is the ADO synonym.
var mssqlFileParameters = map[string]bool{
	"certificate":       true,
	"servercertificate": true,
}

// mssqlServerKeys are the keys (and ADO synonyms, spaces removed) that name
// the server; ADO reads a "protocol:" prefix off their value.
var mssqlServerKeys = map[string]bool{
	"server":         true,
	"datasource":     true,
	"address":        true,
	"addr":           true,
	"networkaddress": true,
}

// mssqlURIScheme matches a string that starts like a URI.
var mssqlURIScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// ValidateMSSQLConnectionString refuses connection strings a monitor must
// never use, whatever syntax the driver parses them as:
//   - parameters that make the driver read a file on the worker while
//     parsing (certificate, serverCertificate);
//   - parameters that change server state at login (change password) or use
//     the dedicated admin connection (protocol admin, server=admin:…);
//   - a URI whose scheme is not exactly "sqlserver://": the driver only
//     reads that spelling as a URI and parses any other as an ADO string.
func ValidateMSSQLConnectionString(cs string) error {
	trimmed := strings.TrimSpace(cs)
	if mssqlURIScheme.MatchString(trimmed) && !strings.HasPrefix(trimmed, "sqlserver://") {
		return fmt.Errorf("connection_string URI must start with sqlserver:// in lower case")
	}
	for _, pair := range mssqlConnectionStringPairs(trimmed) {
		switch {
		case mssqlFileParameters[pair.key]:
			return fmt.Errorf("connection_string parameter %q reads a file on the worker; paste the CA certificate into tls_ca_pem instead", pair.key)
		case pair.key == "changepassword":
			return fmt.Errorf("connection_string parameter \"change password\" changes the login's password; a monitor only logs in")
		case pair.key == "protocol" && pair.value != "tcp":
			return fmt.Errorf("connection_string protocol must be tcp (the dedicated admin connection is not used for monitoring)")
		case mssqlServerKeys[pair.key] && strings.HasPrefix(pair.value, "admin:"):
			return fmt.Errorf("connection_string server must not use the admin: dedicated admin connection")
		}
	}
	return nil
}

// MSSQLConnectionStringVerifiesCertificate reports whether a connection
// string asks the driver to encrypt the connection and verify the server
// certificate: every encrypt value is required (true, yes, 1, t, mandatory)
// or strict, and every TrustServerCertificate value is false unless the
// encryption is strict (strict always verifies). Without an encrypt key the
// driver trusts any certificate. Like the pair scan it is conservative: a
// string it cannot read as verifying is reported as not verifying.
func MSSQLConnectionStringVerifiesCertificate(cs string) bool {
	encrypted, strict, trusted := false, true, false
	for _, pair := range mssqlConnectionStringPairs(strings.TrimSpace(cs)) {
		switch pair.key {
		case "encrypt":
			switch pair.value {
			case "strict":
				encrypted = true
			case "mandatory", "yes", "1", "t", "true":
				encrypted = true
				strict = false
			default:
				return false
			}
		case "trustservercertificate":
			switch pair.value {
			case "false", "no", "0", "f":
			default:
				trusted = true
			}
		}
	}
	return encrypted && (strict || !trusted)
}

func mssqlOptionalString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
