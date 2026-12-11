package models

import (
	"fmt"
	"net/url"
	"strings"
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
	TLSSkipVerify    *bool  `json:"tls_skip_verify,omitempty"` // also applies on top of an encrypted connection string
	DBTLSConfig
	Query *string `json:"query,omitempty"` // optional assertion: must return >= 1 row
	// QueryValueOp/QueryValue assert on the first column of the query's first
	// row — same ops as Postgres.
	QueryValueOp  string `json:"query_value_op,omitempty"`
	QueryValue    string `json:"query_value,omitempty"`
	MaxLatencyMs  *int64 `json:"max_latency_ms,omitempty"`
	WarnLatencyMs *int64 `json:"warn_latency_ms,omitempty"`
}

// Validate applies the SQL Server-specific rules.
func (c MSSQLMonitorConfig) Validate() error {
	if cs := strings.TrimSpace(c.ConnectionString); cs != "" && !isStoredSecretStandIn(cs) {
		if key := MSSQLConnectionStringFileParameter(cs); key != "" {
			return fmt.Errorf("connection_string parameter %q reads a file on the worker; paste the CA certificate into tls_ca_pem instead", key)
		}
	}
	if strings.TrimSpace(mssqlOptionalString(c.TLSClientCertPem)) != "" || strings.TrimSpace(mssqlOptionalString(c.TLSClientKeyPem)) != "" {
		return fmt.Errorf("SQL Server does not use client certificates; remove tls_client_cert_pem and tls_client_key_pem")
	}
	return nil
}

// mssqlFileParameters are the go-mssqldb connection string keys whose value
// is a path the driver reads while parsing (a CA or a pinned server
// certificate), compared lower-cased with spaces removed ("Server
// Certificate" is an ADO synonym of serverCertificate).
var mssqlFileParameters = map[string]bool{
	"certificate":       true,
	"servercertificate": true,
}

// MSSQLConnectionStringFileParameter returns the first connection string key
// that would make the driver read a local file, or "" when there is none. It
// reads all three forms the driver accepts (sqlserver:// query parameters,
// ADO and odbc: key=value lists) and errs on the side of refusing: a
// separator inside a quoted value can only add a false match, never hide a
// key.
func MSSQLConnectionStringFileParameter(cs string) string {
	trimmed := strings.TrimSpace(cs)
	normalize := func(key string) string {
		key = strings.ToLower(strings.TrimSpace(key))
		key = strings.NewReplacer(" ", "", "\t", "", "{", "", "}", "").Replace(key)
		return key
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "sqlserver://") {
		if u, err := url.Parse(trimmed); err == nil {
			for key := range u.Query() {
				if mssqlFileParameters[normalize(key)] {
					return key
				}
			}
		}
		// The raw query too: a key url.Query could not decode still
		// reaches the driver's own parser.
		if i := strings.IndexByte(trimmed, '?'); i >= 0 {
			for _, part := range strings.Split(trimmed[i+1:], "&") {
				key, _, _ := strings.Cut(part, "=")
				if decoded, err := url.QueryUnescape(key); err == nil {
					key = decoded
				}
				if mssqlFileParameters[normalize(key)] {
					return strings.TrimSpace(key)
				}
			}
		}
		return ""
	}
	body := trimmed
	if len(body) >= len("odbc:") && strings.EqualFold(body[:len("odbc:")], "odbc:") {
		body = body[len("odbc:"):]
	}
	for _, part := range strings.Split(body, ";") {
		key, _, found := strings.Cut(part, "=")
		if !found {
			continue
		}
		if mssqlFileParameters[normalize(key)] {
			return strings.TrimSpace(key)
		}
	}
	return ""
}

func mssqlOptionalString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
