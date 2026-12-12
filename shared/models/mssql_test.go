package models

import (
	"encoding/json"
	"strings"
	"testing"
)

const testMSSQLCA = "-----BEGIN CERTIFICATE-----\nAA\n-----END CERTIFICATE-----"

func mssqlConfigFromJSON(t *testing.T, raw string) MSSQLMonitorConfig {
	t.Helper()
	var c MSSQLMonitorConfig
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return c
}

func TestMSSQLMonitorConfigValidate(t *testing.T) {
	valid := []string{
		`{"host":"sql.internal","username":"probe","password":"pw"}`,
		`{"connection_string":"sqlserver://probe:pw@sql.internal:1433?database=app&encrypt=true"}`,
		`{"connection_string":"server=sql.internal,1433;user id=probe;password=pw;TrustServerCertificate=true"}`,
		`{"connection_string":"odbc:server=sql.internal;user id=probe;password={a;b}"}`,
		`{"connection_string":"server=tcp:sql.internal;protocol=tcp;user id=probe"}`,
		`{"host":"sql.internal","username":"probe","tls_enabled":true,"tls_ca_pem":"` + strings.ReplaceAll(testMSSQLCA, "\n", `\n`) + `"}`,
		`{"connection_string":"sqlserver://probe@sql.internal?encrypt=true","tls_ca_pem":"x"}`,
		`{"connection_string":"server=sql.internal;user id=probe;Encrypt=Strict;TrustServerCertificate=true","tls_ca_pem":"x"}`,
		`{"connection_string":"odbc:server=sql.internal;encrypt=yes;trustservercertificate=no","tls_ca_pem":"x"}`,
		// hostNameInCertificate names a host, not a file.
		`{"connection_string":"sqlserver://sql.internal?hostNameInCertificate=sql.example.com"}`,
	}
	for _, raw := range valid {
		if err := mssqlConfigFromJSON(t, raw).Validate(); err != nil {
			t.Errorf("%s: Validate() = %v, want nil", raw, err)
		}
	}

	invalid := map[string]string{
		`{"host":"sql.internal","username":"probe","tls_client_cert_pem":"-----BEGIN CERTIFICATE-----"}`: "does not use client certificates",
		`{"host":"sql.internal","username":"probe","tls_client_key_pem":"***"}`:                          "does not use client certificates",
		// The worker holds the decrypted value: no stand-in exemption.
		`{"connection_string":"{x;certificate=/nonexistent/a.pem;server=h;user id=u"}`: "reads a file",
		// A CA that verifies nothing.
		`{"host":"sql.internal","username":"probe","tls_ca_pem":"x"}`:                                           "requires tls_enabled",
		`{"host":"sql.internal","username":"probe","tls_enabled":true,"tls_skip_verify":true,"tls_ca_pem":"x"}`: "no effect with tls_skip_verify",
		`{"connection_string":"sqlserver://probe@sql.internal","tls_ca_pem":"x"}`:                               "encrypts and verifies",
		`{"connection_string":"server=sql.internal;user id=probe","tls_ca_pem":"x"}`:                            "encrypts and verifies",
		`{"connection_string":"server=sql.internal;encrypt=disable","tls_ca_pem":"x"}`:                          "encrypts and verifies",
		`{"connection_string":"server=sql.internal;encrypt=true;TrustServerCertificate=true","tls_ca_pem":"x"}`: "encrypts and verifies",
		`{"connection_string":"sqlserver://h?encrypt=true&trustservercertificate=yes","tls_ca_pem":"x"}`:        "encrypts and verifies",
	}
	for raw, want := range invalid {
		if err := mssqlConfigFromJSON(t, raw).Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Validate() = %v, want %q", raw, err, want)
		}
	}
}

// The API validates a stored connection string ("***" or its envelope)
// without reading it; the worker re-validates the decrypted value.
func TestMSSQLValidateWithoutConnectionString(t *testing.T) {
	for _, raw := range []string{
		`{"connection_string":"***"}`,
		`{"connection_string":"{\"alg\":\"x\",\"ct\":\"y\"}","tls_ca_pem":"x"}`,
	} {
		if err := mssqlConfigFromJSON(t, raw).ValidateWithoutConnectionString(); err != nil {
			t.Errorf("%s: ValidateWithoutConnectionString() = %v, want nil", raw, err)
		}
	}
	c := mssqlConfigFromJSON(t, `{"connection_string":"***","tls_skip_verify":true,"tls_ca_pem":"x"}`)
	if err := c.ValidateWithoutConnectionString(); err == nil {
		t.Error("tls_ca_pem with tls_skip_verify must be refused without reading the connection string")
	}
}

func TestValidateMSSQLConnectionString(t *testing.T) {
	ok := []string{
		"sqlserver://u:p@h?database=app",
		"sqlserver://u:p@h?TrustServerCertificate=true",
		"server=h;trust server certificate=yes",
		"server=h;hostnameincertificate=x",
		"server=h;password=a://b", // "://" inside a value is not a scheme
		"odbc:server=h;protocol=tcp",
	}
	for _, cs := range ok {
		if err := ValidateMSSQLConnectionString(cs); err != nil {
			t.Errorf("ValidateMSSQLConnectionString(%q) = %v, want nil", cs, err)
		}
	}

	refused := map[string]string{
		// The three strings the driver parses as ADO while a URL-only scan
		// (or a stand-in exemption) let them through.
		"SQLSERVER://h?x=1;certificate=/nonexistent/a.pem":     "sqlserver:// in lower case",
		"Sqlserver://h;certificate=/nonexistent/a.pem":         "sqlserver:// in lower case",
		"{x;certificate=/nonexistent/a.pem;server=h;user id=u": "reads a file",
		// Each syntax, mixed case, whitespace around keys.
		"sqlserver://h?certificate=/c.pem":           "reads a file",
		"sqlserver://h?ServerCertificate=/c.pem":     "reads a file",
		"sqlserver://h?%63ertificate=/c.pem":         "reads a file",
		"sqlserver://h?a=1&CERTIFICATE=/c.pem":       "reads a file",
		"server=h;Certificate=/c.pem":                "reads a file",
		"server=h; Server Certificate = /c.pem":      "reads a file",
		"server=h;\tcErTiFiCaTe\t=/c.pem":            "reads a file",
		"server=h;\u00a0certificate=/c.pem":          "reads a file",
		"odbc:server=h;certificate={/c.pem}":         "reads a file",
		"odbc:server=h;  servercertificate  =/c.pem": "reads a file",
		"ODBC:server=h;servercertificate=/c.pem":     "reads a file",
		"server=h;password=\"x;certificate=y\"":      "reads a file", // a false match inside a quoted value refuses, never hides
		"server=h;{certificate}=/c.pem":              "reads a file",
		// State-changing parameters and the dedicated admin connection.
		"server=h;user id=u;Change Password=new": "change password",
		"sqlserver://u@h?change%20password=new":  "change password",
		"odbc:server=h;change password={new}":    "change password",
		"server=h;protocol=admin":                "protocol must be tcp",
		"sqlserver://h?protocol=admin":           "protocol must be tcp",
		"server=admin:h;user id=u":               "admin:",
		"Data Source = ADMIN:h;user id=u":        "admin:",
		"server=h;protocol=np":                   "protocol must be tcp",
		"mysql://h":                              "sqlserver:// in lower case",
	}
	for cs, want := range refused {
		if err := ValidateMSSQLConnectionString(cs); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateMSSQLConnectionString(%q) = %v, want %q", cs, err, want)
		}
	}
}

func TestMSSQLConnectionStringVerifiesCertificate(t *testing.T) {
	cases := map[string]bool{
		"sqlserver://h":              false, // driver default: trust anything
		"sqlserver://h?encrypt=true": true,
		"sqlserver://h?encrypt=TRUE&TrustServerCertificate=false": true,
		"sqlserver://h?encrypt=true&TrustServerCertificate=true":  false,
		"server=h;encrypt=strict;trustservercertificate=true":     true, // strict always verifies
		"server=h;encrypt=mandatory":                              true,
		"server=h;encrypt=optional":                               false,
		"server=h;encrypt=disable":                                false,
		"server=h;encrypt=true;encrypt=false":                     false,
		"server=h;encrypt=true;Trust Server Certificate=yes":      false,
	}
	for cs, want := range cases {
		if got := MSSQLConnectionStringVerifiesCertificate(cs); got != want {
			t.Errorf("MSSQLConnectionStringVerifiesCertificate(%q) = %v, want %v", cs, got, want)
		}
	}
}
