package validation

import (
	"encoding/json"
	"fmt"

	"github.com/yassinebenameur/probara/shared/models"
)

// UDPConfigValidator validates UDP request/reply monitors. The rules live on
// models.UDPMonitorConfig, which the worker applies too.
type UDPConfigValidator struct{}

func (*UDPConfigValidator) ValidateConfig(raw json.RawMessage) error {
	var config models.UDPMonitorConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		return fmt.Errorf("invalid udp config: %w", err)
	}
	return config.Validate()
}

// NTPConfigValidator validates NTP server monitors. The rules live on
// models.NTPMonitorConfig, which the worker applies too.
type NTPConfigValidator struct{}

func (*NTPConfigValidator) ValidateConfig(raw json.RawMessage) error {
	var config models.NTPMonitorConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		return fmt.Errorf("invalid ntp config: %w", err)
	}
	return config.Validate()
}
