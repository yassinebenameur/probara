package worker

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"

	"github.com/yassinebenameur/probara/shared/models"
)

// A live SQL Server is not available to these tests: they cover the config
// and connector building, the TLS options, the guarded dialer and the
// failures that happen before a TDS login (bad config, refused or blocked
// connection). The login, version query and assertion query are exercised
// by no test here.

func mssqlTestBool(v bool) *bool { return &v }

func TestMSSQLChecker_InvalidConfig(t *testing.T) {
	result := NewMSSQLChecker(false, nil).Check(context.Background(), json.RawMessage(`{`), 5)
	if result.Status != "error" || !strings.HasPrefix(errText(result.ErrorMessage), "config:") {
		t.Fatalf("result = %+v, want a config error", result)
	}
}

func TestMSSQLChecker_InvalidConnectionString(t *testing.T) {
	result := NewMSSQLChecker(false, nil).Check(context.Background(),
		json.RawMessage(`{"connection_string":"sqlserver://probe:pw@sql.internal?encrypt=sometimes"}`), 5)
	msg := errText(result.ErrorMessage)
	if result.Status != "error" || !strings.Contains(msg, "connection_string") {
		t.Fatalf("result = %s %q, want a connection_string error", result.Status, msg)
	}
	if strings.Contains(msg, "pw") {
		t.Fatalf("error %q echoes the password", msg)
	}
}

// The driver reads certificate=/serverCertificate= paths while it parses a
// connection string; the checker refuses them before parsing.
func TestMSSQLChecker_FileParameterRefusedBeforeParsing(t *testing.T) {
	for _, cs := range []string{
		"sqlserver://sql.internal?certificate=/nonexistent/probara-test.pem&encrypt=true",
		"server=sql.internal;encrypt=true;ServerCertificate=/nonexistent/probara-test.pem",
	} {
		raw, _ := json.Marshal(map[string]string{"connection_string": cs})
		result := NewMSSQLChecker(false, nil).Check(context.Background(), raw, 5)
		msg := errText(result.ErrorMessage)
		if result.Status != "error" || !strings.Contains(msg, "reads a file on the worker") {
			t.Fatalf("%s: result = %s %q, want the file parameter refused", cs, result.Status, msg)
		}
		if strings.Contains(msg, "cannot read") || strings.Contains(msg, "no such file") {
			t.Fatalf("%s: the driver tried to read the file: %q", cs, msg)
		}
	}
}

func TestMSSQLChecker_ConnectionRefused(t *testing.T) {
	config := fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"username":"probe","password":"pw"}`, closedPort(t))
	result := NewMSSQLChecker(false, nil).Check(context.Background(), json.RawMessage(config), 2)
	if result.Status != "error" || !strings.HasPrefix(errText(result.ErrorMessage), "connect:") {
		t.Fatalf("result = %s %q, want a connect: error", result.Status, errText(result.ErrorMessage))
	}
}

func TestMSSQLChecker_SSRFBlocked(t *testing.T) {
	for _, config := range []string{
		`{"host":"127.0.0.1","username":"probe"}`,
		`{"host":"localhost","username":"probe"}`,
		`{"connection_string":"sqlserver://probe:pw@127.0.0.1:1433"}`,
		`{"connection_string":"server=127.0.0.1,1433;user id=probe;password=pw"}`,
	} {
		result := NewMSSQLChecker(true, nil).Check(context.Background(), json.RawMessage(config), 2)
		if result.Status != "error" || !strings.Contains(errText(result.ErrorMessage), "ssrf_blocked") {
			t.Fatalf("%s: result = %s %q, want an ssrf_blocked error", config, result.Status, errText(result.ErrorMessage))
		}
	}
}

func TestNewMSSQLConnectorDialsThroughTheGuard(t *testing.T) {
	cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{Host: "sql.internal", Username: "probe"})
	if err != nil {
		t.Fatal(err)
	}
	guard := newDialGuard(true, nil, time.Second)
	connector := newMSSQLConnector(cfg, guard)
	dialer, ok := connector.Dialer.(*mssqlGuardDialer)
	if !ok || dialer.guard != guard {
		t.Fatalf("connector.Dialer = %#v, want the guard", connector.Dialer)
	}
	// A HostDialer receives host names: the guard resolves and vets them,
	// instead of the driver resolving and dialling every address.
	if _, ok := connector.Dialer.(mssql.HostDialer); !ok {
		t.Fatal("the guard dialer must be a mssql.HostDialer")
	}
	// UDP (the SQL Server Browser query for a named instance) goes through
	// the same policy.
	if _, err := dialer.DialContext(context.Background(), "udp", "127.0.0.1:1434"); err == nil || !isSSRFBlocked(err) {
		t.Fatalf("udp dial to loopback = %v, want ssrf_blocked", err)
	}
}

func TestBuildMSSQLConfig(t *testing.T) {
	t.Run("discrete fields with defaults", func(t *testing.T) {
		cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{Host: "sql.internal", Username: "probe", Password: "p@ss:w/rd?#"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Host != "sql.internal" || cfg.Port != 1433 || cfg.User != "probe" || cfg.Password != "p@ss:w/rd?#" || cfg.Database != "" {
			t.Fatalf("cfg = host %q port %d user %q database %q", cfg.Host, cfg.Port, cfg.User, cfg.Database)
		}
		if len(cfg.Protocols) != 1 || cfg.Protocols[0] != "tcp" {
			t.Fatalf("protocols = %v, want [tcp]", cfg.Protocols)
		}
		// TLS off: the driver default, login-only encryption without
		// certificate verification, and nothing recorded.
		if cfg.Encryption != msdsn.EncryptionOff || cfg.TLSConfig == nil || !cfg.TLSConfig.InsecureSkipVerify {
			t.Fatalf("encryption = %v, tls = %+v", cfg.Encryption, cfg.TLSConfig)
		}
		if mssqlRecordsTLS(cfg) {
			t.Fatal("an unencrypted connection must not record the login certificate")
		}
	})

	t.Run("database and custom port", func(t *testing.T) {
		cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{Host: "10.0.0.5", Port: 14330, Username: "probe", Database: "orders db"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Host != "10.0.0.5" || cfg.Port != 14330 || cfg.Database != "orders db" {
			t.Fatalf("cfg = host %q port %d database %q", cfg.Host, cfg.Port, cfg.Database)
		}
	})

	t.Run("tls enabled verifies against the host", func(t *testing.T) {
		cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{Host: "sql.internal", Username: "probe", TLSEnabled: mssqlTestBool(true)})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Encryption != msdsn.EncryptionRequired || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName != "sql.internal" {
			t.Fatalf("encryption = %v, tls = %+v", cfg.Encryption, cfg.TLSConfig)
		}
		if !cfg.TLSConfig.DynamicRecordSizingDisabled {
			t.Fatal("the driver's TDS record sizing fix must survive")
		}
		if !mssqlRecordsTLS(cfg) {
			t.Fatal("an encrypted connection records its certificate")
		}
	})

	t.Run("tls skip verify", func(t *testing.T) {
		cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{Host: "sql.internal", Username: "probe", TLSEnabled: mssqlTestBool(true), TLSSkipVerify: mssqlTestBool(true)})
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.TLSConfig.InsecureSkipVerify || !cfg.TrustServerCertificate {
			t.Fatalf("tls = %+v, want verification skipped", cfg.TLSConfig)
		}
	})

	t.Run("ca pem sets the trust store", func(t *testing.T) {
		ca := issueTCPTestCert(t, "Test CA", time.Now().Add(time.Hour), nil, true)
		pem := caPEM(ca)
		cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{Host: "sql.internal", Username: "probe", TLSEnabled: mssqlTestBool(true), DBTLSConfig: models.DBTLSConfig{TLSCAPem: &pem}})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.TLSConfig.RootCAs == nil {
			t.Fatal("RootCAs not set from tls_ca_pem")
		}
	})

	t.Run("sqlserver URI", func(t *testing.T) {
		cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{ConnectionString: "sqlserver://probe:p%40ss@sql.internal:1444?database=app&encrypt=true"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Host != "sql.internal" || cfg.Port != 1444 || cfg.User != "probe" || cfg.Password != "p@ss" || cfg.Database != "app" {
			t.Fatalf("cfg = host %q port %d user %q database %q", cfg.Host, cfg.Port, cfg.User, cfg.Database)
		}
		if cfg.Encryption != msdsn.EncryptionRequired || cfg.TLSConfig.InsecureSkipVerify {
			t.Fatalf("encryption = %v, tls = %+v", cfg.Encryption, cfg.TLSConfig)
		}
	})

	t.Run("ADO connection string as Uptime Kuma writes it", func(t *testing.T) {
		cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{ConnectionString: "Server=sql.internal,1433;Database=app;User Id=probe;Password=pw;Encrypt=true;TrustServerCertificate=Yes;Connection Timeout=30"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Host != "sql.internal" || cfg.Port != 1433 || cfg.User != "probe" || cfg.Database != "app" {
			t.Fatalf("cfg = host %q port %d user %q database %q", cfg.Host, cfg.Port, cfg.User, cfg.Database)
		}
		if cfg.Encryption != msdsn.EncryptionRequired || !cfg.TLSConfig.InsecureSkipVerify {
			t.Fatalf("encryption = %v, tls = %+v", cfg.Encryption, cfg.TLSConfig)
		}
	})

	t.Run("tls skip verify on top of a connection string", func(t *testing.T) {
		cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{ConnectionString: "sqlserver://probe@sql.internal?encrypt=true", TLSSkipVerify: mssqlTestBool(true)})
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.TLSConfig.InsecureSkipVerify {
			t.Fatal("tls_skip_verify must apply on top of the connection string")
		}
	})

	t.Run("ca pem with encryption disabled", func(t *testing.T) {
		pem := "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----"
		_, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{ConnectionString: "sqlserver://probe@sql.internal?encrypt=disable", DBTLSConfig: models.DBTLSConfig{TLSCAPem: &pem}})
		if err == nil || !strings.Contains(err.Error(), "tls_ca_pem needs an encrypted connection") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("client certificates refused", func(t *testing.T) {
		cert := "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----"
		_, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{Host: "sql.internal", Username: "probe", TLSEnabled: mssqlTestBool(true), DBTLSConfig: models.DBTLSConfig{TLSClientCertPem: &cert}})
		if err == nil || !strings.Contains(err.Error(), "client certificates") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("non-tcp protocol rejected", func(t *testing.T) {
		if _, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{ConnectionString: "server=sql.internal;protocol=np;user id=probe"}); err == nil {
			t.Fatal("want an error for a named-pipe server")
		}
	})
}

// The certificate hook sits on the tls.Config the driver hands to
// tls.Client, so a handshake on it records the server certificate.
func TestMSSQLTLSCaptureRecordsTheCertificate(t *testing.T) {
	ca := issueTCPTestCert(t, "Test CA", time.Now().Add(365*24*time.Hour), nil, true)
	leaf := issueTCPTestCert(t, "sql.test", time.Now().Add(30*24*time.Hour), ca, false)
	host, port := startTLSListener(t, leaf, ca)
	pem := caPEM(ca)

	cfg, err := buildMSSQLConfig(&models.MSSQLMonitorConfig{Host: "sql.test", Username: "probe", TLSEnabled: mssqlTestBool(true), DBTLSConfig: models.DBTLSConfig{TLSCAPem: &pem}})
	if err != nil {
		t.Fatal(err)
	}
	capture := &mssqlTLSCapture{}
	capture.hook(cfg.TLSConfig)

	conn, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tlsConn := tls.Client(conn, cfg.TLSConfig.Clone()) // the driver may clone it too
	if err := tlsConn.Handshake(); err != nil {
		t.Fatalf("handshake: %v", err)
	}
	info := capture.get()
	if info == nil || info.Subject != "CN=sql.test" || info.ServerName != "sql.test" || info.ChainNotAfter == "" {
		t.Fatalf("captured = %+v, want the sql.test certificate and its chain expiry", info)
	}
}

func TestClassifyMSSQLError(t *testing.T) {
	cases := map[string]string{
		"TLS Handshake failed: x509: certificate signed by unknown authority":                     "tls",
		"mssql: login error: Login failed for user 'probe'.":                                      "auth",
		"unable to open tcp connection with host 'h:1433': dial tcp: connect: connection refused": "connect",
		"context deadline exceeded":                                                               "timeout",
	}
	for msg, want := range cases {
		if got := classifyMSSQLError(fmt.Errorf("%s", msg)); got != want {
			t.Errorf("classifyMSSQLError(%q) = %q, want %q", msg, got, want)
		}
	}
}

func TestMSSQLValueString(t *testing.T) {
	when := time.Date(2026, 12, 11, 8, 30, 0, 0, time.UTC)
	cases := []struct {
		in   any
		want string
	}{
		{nil, ""},
		{[]byte("12.50"), "12.50"},
		{int64(42), "42"},
		{true, "true"},
		{"ok", "ok"},
		{when, "2026-12-11T08:30:00Z"},
	}
	for _, tc := range cases {
		if got := mssqlValueString(tc.in); got != tc.want {
			t.Errorf("mssqlValueString(%#v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
