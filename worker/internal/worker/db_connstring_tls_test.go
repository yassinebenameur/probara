package worker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/microsoft/go-mssqldb/msdsn"

	"github.com/yassinebenameur/probara/shared/models"
)

// The TLS fields of the PostgreSQL, MySQL, MongoDB and SQL Server checks next
// to a connection string: never dropped, never plaintext, never unverified
// unless something asks for that. The rules themselves are tested in
// shared/models/db_tls_test.go.

func portOf(t *testing.T, addr string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestPostgresChecker_ConnectionStringTLS(t *testing.T) {
	cert, root, _ := redisTestServerCert(t) // valid for "localhost" only
	other := issueTCPTestCert(t, "Other Root", time.Now().Add(time.Hour), nil, true)
	secure := portOf(t, startFakePostgres(t, &cert))
	plain := portOf(t, startFakePostgres(t, nil))

	cases := []struct {
		name    string
		cs      string
		fields  map[string]any
		wantErr string // "" = success
		wantTLS bool
	}{
		{name: "no TLS field, no TLS server", cs: "postgres://probe:pw@localhost:" + plain + "/app"},
		{name: "no TLS field prefers TLS unverified", cs: "postgres://probe:pw@localhost:" + secure + "/app", wantTLS: true},
		{name: "ssl_mode require never falls back", cs: "postgres://probe:pw@localhost:" + plain + "/app",
			fields: map[string]any{"ssl_mode": "require"}, wantErr: "tls: "},
		{name: "ssl_mode require on a DSN", cs: "host=localhost user=probe password=pw sslmode=allow port=" + secure,
			fields: map[string]any{"ssl_mode": "require"}, wantTLS: true},
		{name: "ssl_mode verify-full verifies", cs: "postgres://probe:pw@localhost:" + secure + "/app?sslmode=require",
			fields: map[string]any{"ssl_mode": "verify-full"}, wantErr: "tls: "},
		{name: "ssl_mode verify-ca, which pgx did not set up, verifies", cs: "postgres://probe:pw@localhost:" + secure + "/app",
			fields: map[string]any{"ssl_mode": "verify-ca"}, wantErr: "tls: "},
		{name: "ssl_mode disable", cs: "postgres://probe:pw@localhost:" + secure + "/app",
			fields: map[string]any{"ssl_mode": "disable"}},
		{name: "ca accepted", cs: "postgres://probe:pw@localhost:" + secure + "/app",
			fields: map[string]any{"tls_ca_pem": caPEM(root)}, wantTLS: true},
		{name: "ca enforced without sslmode", cs: "postgres://probe:pw@localhost:" + secure + "/app",
			fields: map[string]any{"tls_ca_pem": caPEM(other)}, wantErr: "tls: "},
		{name: "ca enforced under require", cs: "postgres://probe:pw@localhost:" + secure + "/app?sslmode=require",
			fields: map[string]any{"tls_ca_pem": caPEM(other)}, wantErr: "tls: "},
		{name: "ca checks the name under require", cs: "postgres://probe:pw@127.0.0.1:" + secure + "/app?sslmode=require",
			fields: map[string]any{"tls_ca_pem": caPEM(root)}, wantErr: "tls: "},
		{name: "ca under verify-ca ignores the name", cs: "postgres://probe:pw@127.0.0.1:" + secure + "/app?sslmode=verify-ca",
			fields: map[string]any{"tls_ca_pem": caPEM(root)}, wantTLS: true},
		{name: "ca enforced under verify-ca", cs: "postgres://probe:pw@127.0.0.1:" + secure + "/app?sslmode=verify-ca",
			fields: map[string]any{"tls_ca_pem": caPEM(other)}, wantErr: "tls: "},
		{name: "ca never falls back to plaintext", cs: "postgres://probe:pw@localhost:" + plain + "/app",
			fields: map[string]any{"tls_ca_pem": caPEM(root)}, wantErr: "tls: "},
		{name: "ca against sslmode=disable", cs: "postgres://probe:pw@localhost:" + plain + "/app?sslmode=disable",
			fields: map[string]any{"tls_ca_pem": caPEM(root)}, wantErr: "config: the connection string and the TLS fields contradict"},
		{name: "unparsable string is not quoted", cs: "postgres://probe:pw@localhost:" + plain + "/app?sslmode=s3cret",
			wantErr: "config: invalid connection_string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{"connection_string": tc.cs, "host": "stale.example.com"}
			for k, v := range tc.fields {
				fields[k] = v
			}
			res := NewPostgresChecker(false, nil).Check(context.Background(), redisConfig(t, fields), 5)
			msg := errText(res.ErrorMessage)
			if tc.wantErr != "" {
				if res.Status == "success" || !strings.HasPrefix(msg, tc.wantErr) || strings.Contains(msg, "s3cret") {
					t.Fatalf("status %q error %q, want prefix %q", res.Status, msg, tc.wantErr)
				}
				return
			}
			if res.Status != "success" {
				t.Fatalf("status %q (%s), want success", res.Status, msg)
			}
			if got := strings.Contains(string(res.MetricsData), `"tls"`); got != tc.wantTLS {
				t.Fatalf("certificate recorded = %v, want %v: %s", got, tc.wantTLS, res.MetricsData)
			}
		})
	}
}

// Discrete fields with a client pair: the server is always reached over TLS,
// but ssl_mode left empty does not verify it, so a private CA that was never
// pasted does not fail the check.
func TestPostgresChecker_FieldModeClientPair(t *testing.T) {
	cert, root, leaf := redisTestServerCert(t)
	secure := startFakePostgres(t, &cert)
	plain := startFakePostgres(t, nil)
	keyDER, err := x509.MarshalECPrivateKey(leaf.key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))

	cases := []struct {
		name    string
		addr    string
		fields  map[string]any
		wantErr string // "" = success over TLS
	}{
		{name: "no ssl_mode, private CA", addr: secure},
		{name: "no ssl_mode never falls back to plaintext", addr: plain, wantErr: "tls: "},
		{name: "require", addr: secure, fields: map[string]any{"ssl_mode": "require"}},
		{name: "verify-full, private CA", addr: secure, fields: map[string]any{"ssl_mode": "verify-full"}, wantErr: "tls: "},
		{name: "with the ca", addr: secure, fields: map[string]any{"tls_ca_pem": caPEM(root)}},
		{name: "disable", addr: plain, fields: map[string]any{"ssl_mode": "disable"}, wantErr: "config: tls_ca_pem and tls_client_cert_pem need ssl_mode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			port, err := strconv.Atoi(portOf(t, tc.addr))
			if err != nil {
				t.Fatal(err)
			}
			fields := map[string]any{"host": "localhost", "port": port, "username": "probe", "password": "pw",
				"tls_client_cert_pem": caPEM(leaf), "tls_client_key_pem": keyPEM}
			for k, v := range tc.fields {
				fields[k] = v
			}
			res := NewPostgresChecker(false, nil).Check(context.Background(), redisConfig(t, fields), 5)
			msg := errText(res.ErrorMessage)
			if tc.wantErr != "" {
				if res.Status == "success" || !strings.HasPrefix(msg, tc.wantErr) {
					t.Fatalf("status %q error %q, want prefix %q", res.Status, msg, tc.wantErr)
				}
				return
			}
			if res.Status != "success" || !strings.Contains(string(res.MetricsData), `"tls"`) {
				t.Fatalf("status %q (%s) metrics %s, want success over TLS", res.Status, msg, res.MetricsData)
			}
		})
	}
}

// Turning TLS off in older forms left the client key stored without its
// certificate. Such a monitor keeps logging in over plaintext.
func TestPostgresChecker_LeftoverClientKeyWithTLSOff(t *testing.T) {
	port, err := strconv.Atoi(portOf(t, startFakePostgres(t, nil)))
	if err != nil {
		t.Fatal(err)
	}
	res := NewPostgresChecker(false, nil).Check(context.Background(), redisConfig(t, map[string]any{
		"host": "localhost", "port": port, "username": "probe", "password": "pw",
		"ssl_mode": "disable", "tls_client_key_pem": "leftover",
	}), 5)
	if res.Status != "success" {
		t.Fatalf("status %q (%s), want success", res.Status, errText(res.ErrorMessage))
	}
}

// Every host of a multi-host string is held to the mode, not only the first.
func TestBuildPostgresConfig_MultiHost(t *testing.T) {
	cfg, err := buildPostgresConfig(&models.PostgresMonitorConfig{
		ConnectionString: "postgres://probe@db1,db2:5433/app", SSLMode: "verify-full",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "db1" || cfg.TLSConfig == nil || cfg.TLSConfig.ServerName != "db1" || cfg.TLSConfig.InsecureSkipVerify {
		t.Fatalf("primary %s tls %+v", cfg.Host, cfg.TLSConfig)
	}
	if len(cfg.Fallbacks) != 1 {
		t.Fatalf("%d fallbacks, want db2 only", len(cfg.Fallbacks))
	}
	if f := cfg.Fallbacks[0]; f.Host != "db2" || f.Port != 5433 || f.TLSConfig == nil || f.TLSConfig.ServerName != "db2" || f.TLSConfig.InsecureSkipVerify {
		t.Fatalf("fallback %+v", f)
	}
}

// fakeMySQL speaks just enough of the MySQL protocol for the checker: the
// greeting, an optional TLS upgrade, an unconditional OK to the login and to
// pings, and an error to queries (the version is best effort). logins counts
// the logins it read, in plaintext and over TLS.
type fakeMySQL struct {
	port string

	mu            sync.Mutex
	plain, secure int
}

func (s *fakeMySQL) logins() (plain, secure int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.plain, s.secure
}

func startFakeMySQL(t *testing.T, cert *tls.Certificate) *fakeMySQL {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &fakeMySQL{port: portOf(t, ln.Addr().String())}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn, cert)
		}
	}()
	return s
}

func (s *fakeMySQL) serve(c net.Conn, cert *tls.Certificate) {
	defer func() { c.Close() }()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	// Protocol 41, secure connection, plugin auth; TLS when there is a cert.
	capabilities := uint32(0x1 | 0x200 | 0x8000 | 0x80000)
	if cert != nil {
		capabilities |= 0x800
	}
	greeting := append([]byte{10}, "8.0.0-fake\x00"...)
	greeting = append(greeting, 1, 0, 0, 0)
	greeting = append(greeting, "12345678\x00"...)
	greeting = append(greeting, byte(capabilities), byte(capabilities>>8), 45, 2, 0, byte(capabilities>>16), byte(capabilities>>24), 21)
	greeting = append(greeting, make([]byte, 10)...)
	greeting = append(greeting, "123456789012\x00mysql_native_password\x00"...)
	if writeMySQLPacket(c, 0, greeting) != nil {
		return
	}
	seq, login, err := readMySQLPacket(c)
	if err != nil {
		return
	}
	overTLS := false
	if len(login) == 32 && cert != nil { // SSLRequest: the login's fixed part alone
		c, overTLS = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{*cert}}), true
		if seq, _, err = readMySQLPacket(c); err != nil {
			return
		}
	}
	s.mu.Lock()
	if overTLS {
		s.secure++
	} else {
		s.plain++
	}
	s.mu.Unlock()
	ok := []byte{0, 0, 0, 2, 0, 0, 0}
	if writeMySQLPacket(c, seq+1, ok) != nil {
		return
	}
	for {
		seq, command, err := readMySQLPacket(c)
		if err != nil || len(command) == 0 || command[0] == 1 { // COM_QUIT
			return
		}
		reply := ok
		if command[0] == 3 { // COM_QUERY
			reply = append([]byte{0xff, 0x28, 0x04}, "#42000not here"...)
		}
		if writeMySQLPacket(c, seq+1, reply) != nil {
			return
		}
	}
}

func writeMySQLPacket(w io.Writer, seq byte, payload []byte) error {
	n := len(payload)
	_, err := w.Write(append([]byte{byte(n), byte(n >> 8), byte(n >> 16), seq}, payload...))
	return err
}

func readMySQLPacket(r io.Reader) (byte, []byte, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, nil, err
	}
	payload := make([]byte, int(header[0])|int(header[1])<<8|int(header[2])<<16)
	_, err := io.ReadFull(r, payload)
	return header[3], payload, err
}

func TestMySQLChecker_ConnectionStringTLS(t *testing.T) {
	cert, root, _ := redisTestServerCert(t)
	ca := caPEM(root)

	cases := []struct {
		name      string
		cs        string // %s is the port
		plainOnly bool
		fields    map[string]any
		wantErr   string
		wantTLS   bool
	}{
		{name: "no TLS field stays plaintext", cs: "mysql://probe:pw@localhost:%s/app"},
		{name: "tls_enabled verifies", cs: "mysql://probe:pw@localhost:%s/app",
			fields: map[string]any{"tls_enabled": true}, wantErr: "tls: "},
		{name: "tls_enabled with the ca", cs: "mysql://probe:pw@localhost:%s/app",
			fields: map[string]any{"tls_enabled": true, "tls_ca_pem": ca}, wantTLS: true},
		{name: "tls_enabled on a DSN", cs: "probe:pw@tcp(localhost:%s)/app",
			fields: map[string]any{"tls_enabled": true, "tls_skip_verify": true}, wantTLS: true},
		{name: "ca alone means TLS", cs: "probe:pw@tcp(localhost:%s)/app",
			fields: map[string]any{"tls_ca_pem": ca}, wantTLS: true},
		{name: "ca checks the name", cs: "probe:pw@tcp(127.0.0.1:%s)/app",
			fields: map[string]any{"tls_ca_pem": ca}, wantErr: "tls: "},
		{name: "tls_enabled against a plaintext server", cs: "mysql://probe:pw@localhost:%s/app", plainOnly: true,
			fields: map[string]any{"tls_enabled": true}, wantErr: "tls: "},
		{name: "tls=preferred alone falls back", cs: "probe:pw@tcp(localhost:%s)/app?tls=preferred", plainOnly: true},
		{name: "tls=preferred with tls_enabled does not", cs: "probe:pw@tcp(localhost:%s)/app?tls=preferred", plainOnly: true,
			fields: map[string]any{"tls_enabled": true}, wantErr: "tls: "},
		{name: "tls=preferred with tls_enabled verifies", cs: "probe:pw@tcp(localhost:%s)/app?tls=preferred",
			fields: map[string]any{"tls_enabled": true}, wantErr: "tls: "},
		{name: "tls=skip-verify stands", cs: "mysql://probe:pw@localhost:%s/app?tls=skip-verify",
			fields: map[string]any{"tls_enabled": true}, wantTLS: true},
		{name: "tls=false contradicts", cs: "mysql://probe:pw@localhost:%s/app?tls=false",
			fields: map[string]any{"tls_ca_pem": ca}, wantErr: "config: the connection string turns TLS off"},
		{name: "unparsable string is not quoted", cs: "mysql://probe:s3cret%%zz@localhost:%s/app",
			wantErr: "config: invalid connection_string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			serverCert := &cert
			if tc.plainOnly {
				serverCert = nil
			}
			srv := startFakeMySQL(t, serverCert)
			fields := map[string]any{"connection_string": fmt.Sprintf(tc.cs, srv.port)}
			for k, v := range tc.fields {
				fields[k] = v
			}
			res := NewMySQLChecker(false, nil).Check(context.Background(), redisConfig(t, fields), 5)
			msg := errText(res.ErrorMessage)
			plain, secure := srv.logins()
			if tc.wantErr != "" {
				if res.Status == "success" || !strings.HasPrefix(msg, tc.wantErr) || strings.Contains(msg, "s3cret") {
					t.Fatalf("status %q error %q, want prefix %q", res.Status, msg, tc.wantErr)
				}
				if plain+secure != 0 {
					t.Fatalf("a refused connection still logged in (%d plaintext, %d TLS)", plain, secure)
				}
				return
			}
			if res.Status != "success" {
				t.Fatalf("status %q (%s), want success", res.Status, msg)
			}
			if (secure > 0) != tc.wantTLS || (plain > 0) == tc.wantTLS {
				t.Fatalf("logins: %d plaintext, %d TLS; want TLS %v", plain, secure, tc.wantTLS)
			}
			if got := strings.Contains(string(res.MetricsData), `"tls"`); got != tc.wantTLS {
				t.Fatalf("certificate recorded = %v, want %v: %s", got, tc.wantTLS, res.MetricsData)
			}
		})
	}
}

func TestBuildMongoDBOptions_ConnectionStringTLS(t *testing.T) {
	yes := true
	root := issueTCPTestCert(t, "Mongo Test Root", time.Now().Add(time.Hour), nil, true)
	ca := caPEM(root)
	cases := []struct {
		name     string
		config   models.MongoDBMonitorConfig
		wantErr  error
		wantTLS  bool
		wantSkip bool
	}{
		{name: "no TLS field", config: models.MongoDBMonitorConfig{ConnectionString: "mongodb://h/"}},
		{name: "tls_enabled", config: models.MongoDBMonitorConfig{ConnectionString: "mongodb://h/", TLSEnabled: &yes}, wantTLS: true},
		{name: "tls_enabled skip verify", config: models.MongoDBMonitorConfig{ConnectionString: "mongodb://h/", TLSEnabled: &yes, TLSSkipVerify: &yes}, wantTLS: true, wantSkip: true},
		{name: "ca alone", config: models.MongoDBMonitorConfig{ConnectionString: "mongodb://h/", DBTLSConfig: models.DBTLSConfig{TLSCAPem: &ca}}, wantTLS: true},
		{name: "string's tlsInsecure stands", config: models.MongoDBMonitorConfig{ConnectionString: "mongodb://h/?tlsInsecure=true", TLSEnabled: &yes}, wantTLS: true, wantSkip: true},
		{name: "string's own TLS", config: models.MongoDBMonitorConfig{ConnectionString: "mongodb://h/?tls=true", TLSEnabled: &yes}, wantTLS: true},
		{name: "contradiction", config: models.MongoDBMonitorConfig{ConnectionString: "mongodb://h/?tls=false", TLSEnabled: &yes}, wantErr: models.ErrMongoDBTLSContradiction},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.config.Host = "stale.example.com"
			opts, err := buildMongoDBOptions(&tc.config)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err != nil {
				return
			}
			if (opts.TLSConfig != nil) != tc.wantTLS {
				t.Fatalf("TLSConfig = %+v, want TLS %v", opts.TLSConfig, tc.wantTLS)
			}
			if opts.TLSConfig == nil {
				return
			}
			if opts.TLSConfig.InsecureSkipVerify != tc.wantSkip || opts.TLSConfig.ServerName != "" {
				t.Fatalf("skip %v server name %q, want %v and the driver's own", opts.TLSConfig.InsecureSkipVerify, opts.TLSConfig.ServerName, tc.wantSkip)
			}
			if (tc.config.TLSCAPem != nil) != (opts.TLSConfig.RootCAs != nil) {
				t.Fatal("tls_ca_pem not applied")
			}
		})
	}
}

// With tls_enabled or a CA on a plain mongodb:// string the driver opens with
// a TLS handshake that verifies the string's host, not a leftover host field.
func TestMongoDBChecker_ConnectionStringHandshake(t *testing.T) {
	cert, root, _ := redisTestServerCert(t)
	other := issueTCPTestCert(t, "Other Root", time.Now().Add(time.Hour), nil, true)
	for _, tc := range []struct {
		name   string
		fields map[string]any
		wantOK bool
	}{
		{"ca", map[string]any{"tls_ca_pem": caPEM(root)}, true},
		{"tls_enabled and ca", map[string]any{"tls_enabled": true, "tls_ca_pem": caPEM(root)}, true},
		{"tls_enabled, unknown authority", map[string]any{"tls_enabled": true}, false},
		{"another ca", map[string]any{"tls_ca_pem": caPEM(other)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			handshake := make(chan error, 1)
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				server := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
				// The client's verdict on the certificate reaches the server
				// with its first read.
				_, err = server.Read(make([]byte, 1))
				handshake <- err
			}()
			fields := map[string]any{"connection_string": "mongodb://localhost:" + portOf(t, ln.Addr().String()) + "/", "host": "stale.example.com"}
			for k, v := range tc.fields {
				fields[k] = v
			}
			res := NewMongoDBChecker(false, nil).Check(context.Background(), redisConfig(t, fields), 1)
			if res.Status == "success" {
				t.Fatal("nothing speaks MongoDB behind this listener")
			}
			select {
			case err := <-handshake:
				if (err == nil) != tc.wantOK {
					t.Fatalf("server side: %v, want accepted %v", err, tc.wantOK)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no connection")
			}
		})
	}
}

func TestBuildMSSQLConfig_TLSEnabledWithConnectionString(t *testing.T) {
	yes := true
	ca := caPEM(issueTCPTestCert(t, "SQL Test Root", time.Now().Add(time.Hour), nil, true))
	for _, tc := range []struct {
		name     string
		config   models.MSSQLMonitorConfig
		wantErr  error
		wantSkip bool
	}{
		{name: "URI", config: models.MSSQLMonitorConfig{ConnectionString: "sqlserver://probe@sql.internal"}},
		{name: "ADO with a ca", config: models.MSSQLMonitorConfig{ConnectionString: "server=sql.internal;user id=probe", DBTLSConfig: models.DBTLSConfig{TLSCAPem: &ca}}},
		{name: "odbc", config: models.MSSQLMonitorConfig{ConnectionString: "odbc:server=sql.internal;uid=probe"}},
		{name: "tls_skip_verify", config: models.MSSQLMonitorConfig{ConnectionString: "sqlserver://probe@sql.internal", TLSSkipVerify: &yes}, wantSkip: true},
		{name: "string trusts the certificate", config: models.MSSQLMonitorConfig{ConnectionString: "server=sql.internal;user id=probe;TrustServerCertificate=true"}, wantSkip: true},
		{name: "string already strict", config: models.MSSQLMonitorConfig{ConnectionString: "sqlserver://probe@sql.internal?encrypt=strict"}},
		{name: "encrypt=disable", config: models.MSSQLMonitorConfig{ConnectionString: "sqlserver://probe@sql.internal?encrypt=disable"}, wantErr: models.ErrMSSQLTLSContradiction},
		{name: "encrypt=false", config: models.MSSQLMonitorConfig{ConnectionString: "server=sql.internal;user id=probe;encrypt=false"}, wantErr: models.ErrMSSQLTLSContradiction},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.config.TLSEnabled = &yes
			cfg, err := buildMSSQLConfig(&tc.config)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err != nil {
				return
			}
			if cfg.Encryption != msdsn.EncryptionRequired && cfg.Encryption != msdsn.EncryptionStrict || !mssqlRecordsTLS(cfg) {
				t.Fatalf("encryption = %v, want the whole connection encrypted and its certificate recorded", cfg.Encryption)
			}
			if cfg.TLSConfig.InsecureSkipVerify != tc.wantSkip || cfg.TLSConfig.ServerName != "sql.internal" {
				t.Fatalf("skip %v server name %q, want %v sql.internal", cfg.TLSConfig.InsecureSkipVerify, cfg.TLSConfig.ServerName, tc.wantSkip)
			}
			if (tc.config.TLSCAPem != nil) != (cfg.TLSConfig.RootCAs != nil) {
				t.Fatal("tls_ca_pem not applied")
			}
		})
	}
}
