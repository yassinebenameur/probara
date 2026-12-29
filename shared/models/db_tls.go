package models

import (
	"errors"
	"net/url"
	"strings"
)

// What a check reports, and the API refuses on save, when the TLS fields and
// the connection string contradict each other. None quotes the connection
// string: it holds credentials.
var (
	ErrPostgresTLSContradiction = errors.New("the connection string and the TLS fields contradict each other: sslmode=disable cannot be combined with ssl_mode require or verify-full or with TLS certificates, nor ssl_mode disable with an sslmode that requires TLS")
	ErrPostgresTLSDisabled      = errors.New("tls_ca_pem and tls_client_cert_pem need ssl_mode require or verify-full, not disable")
	ErrPostgresSSLMode          = errors.New("ssl_mode must be one of: disable, require, verify-full")
	ErrMySQLTLSContradiction    = errors.New("the connection string turns TLS off (tls=false) but tls_enabled or TLS certificates ask for it; remove one of them")
	ErrMongoDBTLSContradiction  = errors.New("the connection string turns TLS off (tls=false or ssl=false) but tls_enabled or TLS certificates ask for it; remove one of them")
	ErrMSSQLTLSContradiction    = errors.New("the connection string turns encryption off (encrypt) but tls_enabled asks for it; remove one of them")
)

// HasMaterial reports whether any PEM field holds more than whitespace.
func (m DBTLSConfig) HasMaterial() bool {
	for _, v := range []*string{m.TLSCAPem, m.TLSClientCertPem, m.TLSClientKeyPem} {
		if v != nil && strings.TrimSpace(*v) != "" {
			return true
		}
	}
	return false
}

// UsesTLS reports whether a Redis check connects over TLS: a rediss://
// connection string, tls_enabled, or pasted TLS material, in either
// connection mode. A redis:// URL with tls_enabled or material is dialled as
// rediss:// would be, never in plaintext with the TLS options dropped. The
// worker's Redis checker decides from it; the API accepts every combination.
func (c RedisMonitorConfig) UsesTLS() bool {
	return boolSet(c.TLSEnabled) || c.HasMaterial() || urlScheme(c.ConnectionString) == "rediss"
}

// UsesTLS reports whether a RabbitMQ check connects over TLS: an amqps://
// connection string, tls_enabled, or pasted TLS material, in either
// connection mode. An amqp:// URL with tls_enabled or material is dialled as
// amqps:// (its explicit port kept, else 5671), since amqp091 applies a TLS
// config only to the amqps scheme. The worker's RabbitMQ checker decides
// from it; the API accepts every combination.
func (c RabbitMQMonitorConfig) UsesTLS() bool {
	return boolSet(c.TLSEnabled) || c.HasMaterial() || urlScheme(c.ConnectionString) == "amqps"
}

// postgresSSLModeRank orders the sslmodes by what they guarantee. Only
// "disable" is never raised: next to a request for TLS it is a contradiction.
var postgresSSLModeRank = map[string]int{
	"disable": 0, "allow": 1, "prefer": 2, "require": 3, "verify-ca": 4, "verify-full": 5,
}

// PostgresSSLModeRequiresTLS reports whether mode rules out plaintext.
func PostgresSSLModeRequiresTLS(mode string) bool {
	return postgresSSLModeRank[mode] >= postgresSSLModeRank["require"]
}

// EffectiveSSLMode is the sslmode a PostgreSQL check holds to, in either
// connection mode; "" means nothing names one (the driver's prefer). The
// stricter of ssl_mode and the connection string's own sslmode counts, then:
//   - a pasted CA is always enforced: verify-full, or the verify-ca the
//     string or field asks for (chain checked, host name not);
//   - a client pair never travels without TLS. Where no mode has settled
//     verification (none, allow, prefer) a connection string gets verify-full;
//     the discrete fields get require, since an empty ssl_mode there is the
//     form's "Prefer" and has never verified the server. An explicit require
//     keeps its meaning, TLS without verification.
//
// "disable" against a request for TLS, on either side, is an error. The API
// refuses it on save; the worker applies the mode to what the driver parsed
// and never lowers that.
func (c PostgresMonitorConfig) EffectiveSSLMode() (string, error) {
	if _, known := postgresSSLModeRank[c.SSLMode]; c.SSLMode != "" && !known {
		return "", ErrPostgresSSLMode
	}
	named := PostgresConnectionStringSSLMode(c.ConnectionString)
	hasCA := c.TLSCAPem != nil && strings.TrimSpace(*c.TLSCAPem) != ""
	hasCert := c.TLSClientCertPem != nil && strings.TrimSpace(*c.TLSClientCertPem) != ""
	// A key without its certificate asks for nothing: older forms left one
	// stored when TLS was turned off, and such a monitor must keep passing.
	// Where TLS is attempted, the worker still refuses the incomplete pair.
	material := hasCA || hasCert
	switch {
	case c.SSLMode == "disable" && material:
		return "", ErrPostgresTLSDisabled
	case c.SSLMode == "disable" && PostgresSSLModeRequiresTLS(named),
		named == "disable" && (PostgresSSLModeRequiresTLS(c.SSLMode) || material):
		return "", ErrPostgresTLSContradiction
	}

	mode := named
	if named == "" || (c.SSLMode != "" && postgresSSLModeRank[c.SSLMode] > postgresSSLModeRank[named]) {
		mode = c.SSLMode
	}
	switch {
	case hasCA && postgresSSLModeRank[mode] < postgresSSLModeRank["verify-ca"]:
		mode = "verify-full"
	case material && !PostgresSSLModeRequiresTLS(mode):
		mode = "verify-full"
		if c.ConnectionString == "" {
			mode = "require"
		}
	}
	return mode, nil
}

// PostgresConnectionStringSSLMode reads the sslmode a connection string names
// ("" when it names none), from a postgres:// URI (where ssl=true is require)
// or a key=value DSN, the way pgx does: the last occurrence wins.
func PostgresConnectionStringSSLMode(cs string) string {
	rest, isURI := strings.CutPrefix(cs, "postgres://")
	if !isURI {
		rest, isURI = strings.CutPrefix(cs, "postgresql://")
	}
	if !isURI {
		return postgresDSNValue(cs, "sslmode")
	}
	// A '?' before the '@' belongs to the credentials.
	if i := strings.IndexAny(rest, "@/"); i >= 0 && rest[i] == '@' {
		rest = rest[i+1:]
	}
	_, query, _ := strings.Cut(rest, "?")
	mode, sslTrue := "", false
	for _, opt := range queryOptions(query, "&") {
		switch opt.key {
		case "sslmode":
			mode, sslTrue = opt.value, false
		case "ssl":
			sslTrue = opt.value == "true"
		}
	}
	if sslTrue {
		return "require"
	}
	return mode
}

// postgresDSNValue is the last value of key in a libpq key=value string:
// optional spaces around "=", single-quoted values, backslash escapes.
func postgresDSNValue(dsn, key string) string {
	const spaces = " \t\n\r\v\f"
	found := ""
	for {
		name, rest, ok := strings.Cut(dsn, "=")
		if !ok {
			return found
		}
		rest = strings.TrimLeft(rest, spaces)
		quoted := strings.HasPrefix(rest, "'")
		if quoted {
			rest = rest[1:]
		}
		var value strings.Builder
		i := 0
		for ; i < len(rest); i++ {
			if quoted && rest[i] == '\'' || !quoted && strings.IndexByte(spaces, rest[i]) >= 0 {
				i++
				break
			}
			if rest[i] == '\\' {
				if i++; i == len(rest) {
					break
				}
			}
			value.WriteByte(rest[i])
		}
		if strings.Trim(name, spaces) == key {
			found = value.String()
		}
		dsn = rest[i:]
	}
}

// RequestsTLS reports whether the fields of a MySQL check ask for TLS:
// tls_enabled or pasted material, in either connection mode. The connection
// is then never plaintext (tls=preferred loses its fallback) and the
// certificate is verified, unless tls_skip_verify or the connection string's
// tls=skip-verify says otherwise.
func (c MySQLMonitorConfig) RequestsTLS() bool {
	return boolSet(c.TLSEnabled) || c.HasMaterial()
}

// ValidateTLS refuses TLS fields next to a connection string that turns TLS
// off. The worker applies it again to the decrypted value.
func (c MySQLMonitorConfig) ValidateTLS() error {
	if !c.RequestsTLS() {
		return nil
	}
	switch strings.ToLower(mysqlConnectionStringTLS(c.ConnectionString)) {
	case "false", "0":
		return ErrMySQLTLSContradiction
	}
	return nil
}

// mysqlConnectionStringTLS reads the tls parameter of a mysql:// URI (the
// first one, as url.Values.Get) or of a driver DSN, whose parameters follow
// the last '/' (the last one).
func mysqlConnectionStringTLS(cs string) string {
	cs = strings.TrimSpace(cs)
	if strings.HasPrefix(cs, "mysql://") {
		u, err := url.Parse(cs)
		if err != nil {
			return ""
		}
		return u.Query().Get("tls")
	}
	_, params, _ := strings.Cut(cs[strings.LastIndexByte(cs, '/')+1:], "?")
	value := ""
	for _, opt := range queryOptions(params, "&") {
		if opt.key == "tls" {
			value = opt.value
		}
	}
	return value
}

// RequestsTLS reports whether the fields of a MongoDB check ask for TLS:
// tls_enabled or pasted material, in either connection mode. The certificate
// is then verified, unless tls_skip_verify or the connection string's
// tlsInsecure=true says otherwise.
func (c MongoDBMonitorConfig) RequestsTLS() bool {
	return boolSet(c.TLSEnabled) || c.HasMaterial()
}

// ValidateTLS refuses TLS fields next to a connection string that turns TLS
// off. The worker applies it again to the decrypted value.
func (c MongoDBMonitorConfig) ValidateTLS() error {
	if c.RequestsTLS() && mongoDBURIOption(c.ConnectionString, "tls", "ssl") == "false" {
		return ErrMongoDBTLSContradiction
	}
	return nil
}

// ConnectionStringSkipsVerify reports whether the connection string itself
// asks not to verify the certificate. The driver drops the option when the
// string does not turn TLS on, so it is read here for a check whose TLS comes
// from the fields.
func (c MongoDBMonitorConfig) ConnectionStringSkipsVerify() bool {
	return mongoDBURIOption(c.ConnectionString, "tlsinsecure", "sslinsecure") == "true"
}

// mongoDBURIOption is the last value of an option (keys lower case: the
// driver compares them that way) under any of its names.
func mongoDBURIOption(uri string, names ...string) string {
	_, rest, _ := strings.Cut(uri, "@")
	if rest == "" {
		rest = uri
	}
	_, query, _ := strings.Cut(rest, "?")
	value := ""
	for _, opt := range queryOptions(query, "&;") {
		for _, name := range names {
			if strings.ToLower(opt.key) == name {
				value = opt.value
			}
		}
	}
	return value
}

type queryOption struct{ key, value string }

// queryOptions splits "k=v" pairs at any of the separators, percent-decoded;
// a pair that does not decode is skipped (the driver refuses it).
func queryOptions(query, separators string) []queryOption {
	var out []queryOption
	for _, pair := range strings.FieldsFunc(query, func(r rune) bool { return strings.ContainsRune(separators, r) }) {
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key, keyErr := url.QueryUnescape(rawKey)
		value, valueErr := url.QueryUnescape(rawValue)
		if keyErr == nil && valueErr == nil {
			out = append(out, queryOption{key, value})
		}
	}
	return out
}

func boolSet(b *bool) bool { return b != nil && *b }

// urlScheme is the lower-cased scheme of a URL-shaped string, "" otherwise.
func urlScheme(raw string) string {
	scheme, _, ok := strings.Cut(strings.TrimSpace(raw), "://")
	if !ok {
		return ""
	}
	return strings.ToLower(scheme)
}
