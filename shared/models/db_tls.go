package models

import "strings"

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

func boolSet(b *bool) bool { return b != nil && *b }

// urlScheme is the lower-cased scheme of a URL-shaped string, "" otherwise.
func urlScheme(raw string) string {
	scheme, _, ok := strings.Cut(strings.TrimSpace(raw), "://")
	if !ok {
		return ""
	}
	return strings.ToLower(scheme)
}
