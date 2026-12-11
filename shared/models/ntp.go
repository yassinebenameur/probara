package models

import (
	"fmt"
	"net"
	"strings"
)

// NTP monitor bounds. The API validator and the worker both apply them
// through NTPMonitorConfig.Validate.
const (
	// NTPDefaultPort is the port when port is absent (0).
	NTPDefaultPort = 123
	// NTPMaxStratum is the highest synchronised stratum (16 means
	// unsynchronised, RFC 5905).
	NTPMaxStratum = 15
	// NTPMaxOffsetLimitMs bounds max_offset_ms to a day: a larger bound
	// would never fire on a server that answers at all.
	NTPMaxOffsetLimitMs = 86_400_000
)

// NTPMonitorConfig asks an NTP server for the time with one SNTP request
// (RFC 4330 client mode, version 4) and checks that it answers as a
// synchronised server, optionally within an offset and stratum bound.
type NTPMonitorConfig struct {
	Host string `json:"host"`
	// Port is the server's UDP port; absent (0) means NTPDefaultPort.
	Port int `json:"port,omitempty"`
	// MaxOffsetMs fails the check when the server's clock is further than
	// this from the worker's, either way.
	MaxOffsetMs *int `json:"max_offset_ms,omitempty"`
	// MaxStratum fails the check when the server reports a higher stratum.
	MaxStratum *int `json:"max_stratum,omitempty"`
}

// EffectivePort is port or NTPDefaultPort.
func (c NTPMonitorConfig) EffectivePort() int {
	if c.Port == 0 {
		return NTPDefaultPort
	}
	return c.Port
}

// Validate checks an NTP config. The worker runs it on every job too.
func (c NTPMonitorConfig) Validate() error {
	host := strings.TrimSpace(c.Host)
	if host == "" {
		return fmt.Errorf("host is required")
	}
	if net.ParseIP(host) == nil && !IsValidHostname(host) {
		return fmt.Errorf("host must be a valid IP address or hostname")
	}
	if c.Port < 0 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if c.MaxOffsetMs != nil && (*c.MaxOffsetMs < 1 || *c.MaxOffsetMs > NTPMaxOffsetLimitMs) {
		return fmt.Errorf("max_offset_ms must be between 1 and %d", NTPMaxOffsetLimitMs)
	}
	if c.MaxStratum != nil && (*c.MaxStratum < 1 || *c.MaxStratum > NTPMaxStratum) {
		return fmt.Errorf("max_stratum must be between 1 and %d", NTPMaxStratum)
	}
	return nil
}
