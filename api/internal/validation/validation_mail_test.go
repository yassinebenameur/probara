package validation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yassinebenameur/probara/api/internal/models"
)

func TestValidateMonitor_MailTypes(t *testing.T) {
	tests := []struct {
		config      string
		errContains string
	}{
		{config: `{"host":"mail.example.com","security":"starttls","username":"probe","password":"pw","tls_min_days_valid":14}`},
		{config: `{"host":"mail.example.com","security":"tls","username":"probe","password":"***"}`},
		{config: `{"host":"mail.example.com","port":2525,"security":"none"}`},
		{config: `{"host":"mail.example.com","security":"none","username":"probe","password":"pw","allow_plaintext_auth":true}`},
		{config: `{"host":"mail.example.com"}`, errContains: "security is required"},
		{config: `{"host":"mail.example.com","security":"none","username":"probe","password":"pw"}`, errContains: "credentials over security none would be sent in cleartext"},
		{config: `{"host":"mail.example.com","security":"none","tls_min_days_valid":14}`, errContains: "tls_min_days_valid requires security starttls or tls"},
		{config: `{"host":"mail.example.com","security":"tls","username":"probe"}`, errContains: "username and password must be provided together"},
		// Secret keys are spelled exactly (validateSecretKeySpelling).
		{config: `{"host":"mail.example.com","security":"tls","username":"probe","Password":"pw"}`, errContains: "Password"},
		{config: `{"host":"mail.example.com","security":"tls","port":"25"}`, errContains: "invalid"},
	}
	for _, monitorType := range []models.MonitorType{models.MonitorTypeSMTP, models.MonitorTypeIMAP, models.MonitorTypePOP3} {
		if !IsActiveCheckType(monitorType) {
			t.Errorf("%s must be an active check type", monitorType)
		}
		for _, tt := range tests {
			err := ValidateMonitor(&models.CreateMonitorRequest{
				Name: "mail", Type: monitorType, Config: json.RawMessage(tt.config),
				IntervalSeconds: 60, TimeoutSeconds: 10,
			})
			if tt.errContains == "" && err != nil || tt.errContains != "" && (err == nil || !strings.Contains(err.Error(), tt.errContains)) {
				t.Errorf("%s %s: ValidateMonitor() = %v, want %q", monitorType, tt.config, err, tt.errContains)
			}
		}
	}
}

func TestValidateMonitor_SMTPOnlyFields(t *testing.T) {
	ok := `{"host":"mx.example.com","security":"none","ehlo_name":"probe.example.com","expect_banner":"ESMTP"}`
	if err := ValidateMonitor(&models.CreateMonitorRequest{
		Name: "mx", Type: models.MonitorTypeSMTP, Config: json.RawMessage(ok), IntervalSeconds: 60, TimeoutSeconds: 10,
	}); err != nil {
		t.Fatalf("smtp with ehlo_name and expect_banner: %v", err)
	}
	bad := `{"host":"mx.example.com","security":"none","ehlo_name":"not a name"}`
	if err := ValidateMonitor(&models.CreateMonitorRequest{
		Name: "mx", Type: models.MonitorTypeSMTP, Config: json.RawMessage(bad), IntervalSeconds: 60, TimeoutSeconds: 10,
	}); err == nil || !strings.Contains(err.Error(), "ehlo_name") {
		t.Fatalf("bad ehlo_name: %v", err)
	}
}
