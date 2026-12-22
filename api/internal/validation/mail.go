package validation

import (
	"encoding/json"
	"fmt"

	"github.com/yassinebenameur/probara/shared/models"
)

// SMTPConfigValidator, IMAPConfigValidator and POP3ConfigValidator validate
// mail server monitors. The rules live on the shared config structs
// (shared/models/mail.go), which the worker applies too.
type SMTPConfigValidator struct{}

func (*SMTPConfigValidator) ValidateConfig(raw json.RawMessage) error {
	var config models.SMTPMonitorConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		return fmt.Errorf("invalid smtp config: %w", err)
	}
	return config.Validate()
}

type IMAPConfigValidator struct{}

func (*IMAPConfigValidator) ValidateConfig(raw json.RawMessage) error {
	var config models.IMAPMonitorConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		return fmt.Errorf("invalid imap config: %w", err)
	}
	return config.Validate()
}

type POP3ConfigValidator struct{}

func (*POP3ConfigValidator) ValidateConfig(raw json.RawMessage) error {
	var config models.POP3MonitorConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		return fmt.Errorf("invalid pop3 config: %w", err)
	}
	return config.Validate()
}
