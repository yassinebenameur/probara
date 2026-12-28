package models

import (
	"encoding/json"
	"errors"
	"testing"
)

// The TLS rule the Redis and RabbitMQ checkers follow: the TLS scheme,
// tls_enabled or pasted material means TLS in either connection mode.
func TestDBUsesTLS(t *testing.T) {
	cases := []struct {
		config string
		redis  bool
		rabbit bool
	}{
		{config: `{"host":"h"}`},
		{config: `{"host":"h","tls_enabled":false}`},
		{config: `{"host":"h","tls_enabled":true}`, redis: true, rabbit: true},
		{config: `{"host":"h","tls_ca_pem":"  "}`},
		{config: `{"host":"h","tls_ca_pem":"-----BEGIN CERTIFICATE-----"}`, redis: true, rabbit: true},
		{config: `{"host":"h","tls_client_key_pem":"k"}`, redis: true, rabbit: true},
		{config: `{"connection_string":"redis://h:6379/0"}`},
		{config: `{"connection_string":"redis://h:6379/0","tls_enabled":true}`, redis: true, rabbit: true},
		{config: `{"connection_string":"rediss://h:6380/0"}`, redis: true},
		{config: `{"connection_string":"REDISS://h"}`, redis: true},
		{config: `{"connection_string":"amqp://u:p@h/"}`},
		{config: `{"connection_string":"amqp://u:p@h/","tls_ca_pem":"x"}`, redis: true, rabbit: true},
		{config: `{"connection_string":"amqps://u:p@h/"}`, rabbit: true},
	}
	for _, tc := range cases {
		var r RedisMonitorConfig
		var q RabbitMQMonitorConfig
		if err := json.Unmarshal([]byte(tc.config), &r); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(tc.config), &q); err != nil {
			t.Fatal(err)
		}
		if got := r.UsesTLS(); got != tc.redis {
			t.Errorf("redis %s: UsesTLS = %v, want %v", tc.config, got, tc.redis)
		}
		if got := q.UsesTLS(); got != tc.rabbit {
			t.Errorf("rabbitmq %s: UsesTLS = %v, want %v", tc.config, got, tc.rabbit)
		}
	}
}

// The sslmode a PostgreSQL check holds to: the stricter of ssl_mode and the
// connection string's, raised by pasted material.
func TestPostgresEffectiveSSLMode(t *testing.T) {
	const (
		ca   = `,"tls_ca_pem":"x"`
		pair = `,"tls_client_cert_pem":"x","tls_client_key_pem":"x"`
	)
	uri := func(query string) string { return `{"connection_string":"postgres://u:p@h/db` + query + `"` }
	cases := []struct {
		config string
		want   string
		err    error
	}{
		// Discrete fields.
		{config: `{"host":"h"`},
		{config: `{"host":"h","ssl_mode":"require"`, want: "require"},
		{config: `{"host":"h"` + ca, want: "verify-full"},
		{config: `{"host":"h","ssl_mode":"require"` + ca, want: "verify-full"},
		{config: `{"host":"h"` + pair, want: "require"},
		{config: `{"host":"h","ssl_mode":"verify-full"` + pair, want: "verify-full"},
		{config: `{"host":"h"` + pair + ca, want: "verify-full"},
		{config: `{"host":"h","ssl_mode":"require"` + pair, want: "require"},
		{config: `{"host":"h","ssl_mode":"disable"` + ca, err: ErrPostgresTLSDisabled},
		{config: `{"host":"h","ssl_mode":"disable"` + pair, err: ErrPostgresTLSDisabled},
		// A key an older form left behind when TLS was turned off.
		{config: `{"host":"h","ssl_mode":"disable","tls_client_key_pem":"key"`, want: "disable"},
		{config: `{"host":"h","tls_client_key_pem":"key"`},
		// Connection string alone: its own mode.
		{config: uri("")},
		{config: uri("?sslmode=disable"), want: "disable"},
		{config: uri("?sslmode=prefer"), want: "prefer"},
		{config: uri("?sslmode=verify-ca"), want: "verify-ca"},
		// ssl_mode next to it.
		{config: uri("") + `,"ssl_mode":"disable"`, want: "disable"},
		{config: uri("") + `,"ssl_mode":"require"`, want: "require"},
		{config: uri("?sslmode=prefer") + `,"ssl_mode":"require"`, want: "require"},
		{config: uri("?sslmode=prefer") + `,"ssl_mode":"disable"`, want: "prefer"},
		{config: uri("?sslmode=require") + `,"ssl_mode":"verify-full"`, want: "verify-full"},
		{config: uri("?sslmode=verify-full") + `,"ssl_mode":"require"`, want: "verify-full"},
		{config: uri("?sslmode=disable") + `,"ssl_mode":"disable"`, want: "disable"},
		{config: uri("?sslmode=disable") + `,"ssl_mode":"require"`, err: ErrPostgresTLSContradiction},
		{config: uri("?sslmode=require") + `,"ssl_mode":"disable"`, err: ErrPostgresTLSContradiction},
		{config: uri("") + `,"ssl_mode":"sometimes"`, err: ErrPostgresSSLMode},
		// Material next to it.
		{config: uri("") + ca, want: "verify-full"},
		{config: uri("?sslmode=allow") + ca, want: "verify-full"},
		{config: uri("?sslmode=require") + ca, want: "verify-full"},
		{config: uri("?sslmode=verify-ca") + ca, want: "verify-ca"},
		{config: uri("?sslmode=disable") + ca, err: ErrPostgresTLSContradiction},
		{config: uri("") + pair, want: "verify-full"},
		{config: uri("?sslmode=prefer") + pair, want: "verify-full"},
		{config: uri("?sslmode=require") + pair, want: "require"},
		{config: uri("?sslmode=disable") + pair, err: ErrPostgresTLSContradiction},
		{config: uri("?sslmode=disable") + `,"tls_client_key_pem":"key"`, want: "disable"},
		{config: uri("?sslmode=disable") + `,"tls_ca_pem":"  "`, want: "disable"},
	}
	for _, tc := range cases {
		var c PostgresMonitorConfig
		if err := json.Unmarshal([]byte(tc.config+"}"), &c); err != nil {
			t.Fatal(err)
		}
		if got, err := c.EffectiveSSLMode(); got != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("%s}: %q, %v; want %q, %v", tc.config, got, err, tc.want, tc.err)
		}
	}
}

func TestPostgresConnectionStringSSLMode(t *testing.T) {
	for cs, want := range map[string]string{
		"":                                    "",
		"postgres://u:p@h/db":                 "",
		"postgresql://h?sslmode=require":      "require",
		"postgres://u:p?sslmode=disable@h/db": "", // inside the password
		"postgres://h1,h2:5433/db?a=b&sslmode=verify%2Dca": "verify-ca",
		"postgres://h/db?sslmode=disable&sslmode=require":  "require",
		"postgres://h/db?sslmode=disable&ssl=true":         "require",
		"postgres://h/db?ssl=true&sslmode=disable":         "disable",
		"host=h user=u sslmode=disable":                    "disable",
		"host=h sslmode = 'verify-full' user=u":            "verify-full",
		"sslmode=disable host=h sslmode=require":           "require",
		`host=h password='a sslmode=disable \' b' user=u`:  "",
		`host=h password=a\ sslmode=disable`:               "",
		"host=h sslmode='disable":                          "disable",
	} {
		if got := PostgresConnectionStringSSLMode(cs); got != want {
			t.Errorf("%q: %q, want %q", cs, got, want)
		}
	}
}

// TLS fields next to a connection string that turns TLS off are refused for
// MySQL and MongoDB; next to any other string they ask for TLS.
func TestMySQLAndMongoDBValidateTLS(t *testing.T) {
	const (
		enabled = `,"tls_enabled":true`
		ca      = `,"tls_ca_pem":"x"`
	)
	cases := []struct {
		cs, fields   string
		mysql, mongo error
	}{
		{cs: "mysql://u:p@h/db", fields: enabled},
		{cs: "mysql://u:p@h/db?tls=false"},
		{cs: "mysql://u:p@h/db?tls=false", fields: `,"tls_skip_verify":true`},
		{cs: "mysql://u:p@h/db?tls=false", fields: enabled, mysql: ErrMySQLTLSContradiction, mongo: ErrMongoDBTLSContradiction},
		{cs: "mysql://u:p@h/db?tls=preferred", fields: ca},
		{cs: "u:p?tls=false/@tcp(h:3306)/db", fields: enabled},
		{cs: "u:p@tcp(h:3306)/db?tls=0", fields: ca, mysql: ErrMySQLTLSContradiction},
		{cs: "u:p@tcp(h:3306)/db?tls=false&tls=true", fields: ca},
		{cs: "mongodb://u:p@h/?ssl=false", fields: ca, mongo: ErrMongoDBTLSContradiction},
		{cs: "mongodb+srv://u:p@h/?w=1;TLS=false", fields: enabled, mongo: ErrMongoDBTLSContradiction},
		{cs: "mongodb://u:p@h/?tls=true", fields: ca},
	}
	for _, tc := range cases {
		raw := []byte(`{"connection_string":"` + tc.cs + `"` + tc.fields + `}`)
		var my MySQLMonitorConfig
		var mo MongoDBMonitorConfig
		if err := errors.Join(json.Unmarshal(raw, &my), json.Unmarshal(raw, &mo)); err != nil {
			t.Fatal(err)
		}
		if err := my.ValidateTLS(); !errors.Is(err, tc.mysql) {
			t.Errorf("mysql %s: %v, want %v", raw, err, tc.mysql)
		}
		if err := mo.ValidateTLS(); !errors.Is(err, tc.mongo) {
			t.Errorf("mongodb %s: %v, want %v", raw, err, tc.mongo)
		}
	}
}

func TestMSSQLTLSEnabledWithConnectionString(t *testing.T) {
	const (
		enabled = `,"tls_enabled":true`
		ca      = `,"tls_ca_pem":"x"`
	)
	cases := []struct {
		cs, fields    string
		wantErr       bool
		contradiction bool
	}{
		{cs: "sqlserver://u@h", fields: enabled},
		{cs: "sqlserver://u@h", fields: enabled + ca},
		{cs: "sqlserver://u@h", fields: ca, wantErr: true},
		{cs: "server=h;user id=u;TrustServerCertificate=true", fields: enabled},
		{cs: "server=h;user id=u;TrustServerCertificate=true", fields: enabled + ca, wantErr: true},
		{cs: "sqlserver://u@h?encrypt=strict", fields: enabled + ca},
		{cs: "sqlserver://u@h?encrypt=disable"},
		{cs: "sqlserver://u@h?encrypt=disable", fields: enabled, wantErr: true, contradiction: true},
		{cs: "server=h;user id=u;Encrypt=False", fields: enabled, wantErr: true, contradiction: true},
	}
	for _, tc := range cases {
		var c MSSQLMonitorConfig
		if err := json.Unmarshal([]byte(`{"connection_string":"`+tc.cs+`"`+tc.fields+`}`), &c); err != nil {
			t.Fatal(err)
		}
		err := c.Validate()
		if (err != nil) != tc.wantErr || errors.Is(err, ErrMSSQLTLSContradiction) != tc.contradiction {
			t.Errorf("%s %s: err = %v", tc.cs, tc.fields, err)
		}
	}
}
