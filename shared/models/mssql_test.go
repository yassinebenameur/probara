package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMSSQLMonitorConfigValidate(t *testing.T) {
	valid := []string{
		`{"host":"sql.internal","username":"probe","password":"pw"}`,
		`{"connection_string":"sqlserver://probe:pw@sql.internal:1433?database=app&encrypt=true"}`,
		`{"connection_string":"server=sql.internal,1433;user id=probe;password=pw;TrustServerCertificate=true"}`,
		`{"connection_string":"odbc:server=sql.internal;user id=probe;password={a;b}"}`,
		`{"connection_string":"***"}`,
		`{"connection_string":"{\"alg\":\"x\",\"ct\":\"y\"}"}`,
		`{"host":"sql.internal","username":"probe","tls_enabled":true,"tls_ca_pem":"-----BEGIN CERTIFICATE-----\nAA\n-----END CERTIFICATE-----"}`,
		// hostNameInCertificate names a host, not a file.
		`{"connection_string":"sqlserver://sql.internal?hostNameInCertificate=sql.example.com"}`,
	}
	for _, raw := range valid {
		var c MSSQLMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("%s: Validate() = %v, want nil", raw, err)
		}
	}

	invalid := map[string]string{
		`{"connection_string":"sqlserver://sql.internal?certificate=/etc/passwd"}`:                       `"certificate" reads a file on the worker`,
		`{"connection_string":"sqlserver://sql.internal?ServerCertificate=/tmp/c.pem"}`:                  `"ServerCertificate" reads a file`,
		`{"connection_string":"sqlserver://sql.internal?%63ertificate=/etc/passwd"}`:                     `reads a file`,
		`{"connection_string":"server=sql.internal;Certificate=/etc/passwd"}`:                            `"Certificate" reads a file`,
		`{"connection_string":"server=sql.internal; Server Certificate = /tmp/c.pem"}`:                   `"Server Certificate" reads a file`,
		`{"connection_string":"odbc:server=sql.internal;certificate={/etc/passwd}"}`:                     `reads a file`,
		`{"host":"sql.internal","username":"probe","tls_client_cert_pem":"-----BEGIN CERTIFICATE-----"}`: "does not use client certificates",
		`{"host":"sql.internal","username":"probe","tls_client_key_pem":"***"}`:                          "does not use client certificates",
	}
	for raw, want := range invalid {
		var c MSSQLMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Validate() = %v, want %q", raw, err, want)
		}
	}
}

func TestMSSQLConnectionStringFileParameter(t *testing.T) {
	cases := map[string]string{
		"sqlserver://u:p@h?database=app":                "",
		"sqlserver://u:p@h?TrustServerCertificate=true": "",
		"server=h;trust server certificate=yes":         "",
		"server=h;hostnameincertificate=x":              "",
		"sqlserver://u:p@h?certificate=/c.pem":          "certificate",
		"server=h;password=\"x;certificate=y\"":         "certificate", // a false match inside a quoted value refuses, never hides
		"ODBC:server=h;servercertificate=/c.pem":        "servercertificate",
		"server=h;{certificate}=/c.pem":                 "{certificate}",
	}
	for cs, want := range cases {
		if got := MSSQLConnectionStringFileParameter(cs); got != want {
			t.Errorf("MSSQLConnectionStringFileParameter(%q) = %q, want %q", cs, got, want)
		}
	}
}
