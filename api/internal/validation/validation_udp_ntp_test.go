package validation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yassinebenameur/probara/api/internal/models"
)

func TestUDPConfigValidator(t *testing.T) {
	v := &UDPConfigValidator{}
	for _, raw := range []string{
		`{"host":"10.0.0.5","port":7,"send":"ping\\r\\n","expect":"pong"}`,
		`{"host":"dns.internal","port":53,"send_hex":"00 01","expect_regex":".","read_limit_bytes":512}`,
	} {
		if err := v.ValidateConfig(json.RawMessage(raw)); err != nil {
			t.Errorf("ValidateConfig(%s) = %v", raw, err)
		}
	}
	for raw, want := range map[string]string{
		`{"port":7,"send":"x","expect":"y"}`:                                            "host is required",
		`{"host":"a.example","send":"x","expect":"y"}`:                                  "port must be between",
		`{"host":"a.example","port":7,"expect":"y"}`:                                    "one of send or send_hex is required",
		`{"host":"a.example","port":7,"send":"x","send_hex":"00"}`:                      "set only one of send and send_hex",
		`{"host":"a.example","port":7,"send":"x"}`:                                      "a UDP port that stays silent proves nothing",
		`{"host":"a.example","port":7,"send":"x","expect_regex":"["}`:                   "expect_regex is not a valid regular expression",
		`{"host":"a.example","port":7,"send":"x","expect":"y","read_limit_bytes":8192}`: "read_limit_bytes",
		`[]`: "invalid udp config",
	} {
		if err := v.ValidateConfig(json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateConfig(%s) = %v, want %q", raw, err, want)
		}
	}
}

func TestNTPConfigValidator(t *testing.T) {
	v := &NTPConfigValidator{}
	for _, raw := range []string{
		`{"host":"pool.ntp.org"}`,
		`{"host":"10.0.0.1","port":123,"max_offset_ms":100,"max_stratum":3}`,
	} {
		if err := v.ValidateConfig(json.RawMessage(raw)); err != nil {
			t.Errorf("ValidateConfig(%s) = %v", raw, err)
		}
	}
	for raw, want := range map[string]string{
		`{}`:                                     "host is required",
		`{"host":"a.example","max_stratum":16}`:  "max_stratum must be between 1 and 15",
		`{"host":"a.example","max_offset_ms":0}`: "max_offset_ms must be between",
		`{"host":"a.example","port":70000}`:      "port must be between",
		`[]`:                                     "invalid ntp config",
	} {
		if err := v.ValidateConfig(json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateConfig(%s) = %v, want %q", raw, err, want)
		}
	}
}

// Both are active check types: the timeout rules apply, as for TCP.
func TestValidateMonitor_UDPAndNTPAreActive(t *testing.T) {
	configs := map[models.MonitorType]string{
		models.MonitorTypeUDP: `{"host":"a.example","port":7,"send":"x","expect":"y"}`,
		models.MonitorTypeNTP: `{"host":"time.example.com"}`,
	}
	for monitorType, config := range configs {
		if !IsActiveCheckType(monitorType) {
			t.Errorf("%s is not an active check type", monitorType)
		}
		req := func(timeout int) *models.CreateMonitorRequest {
			return &models.CreateMonitorRequest{
				Name: "n", Type: monitorType, Config: json.RawMessage(config),
				IntervalSeconds: 60, TimeoutSeconds: timeout,
			}
		}
		if err := ValidateMonitor(req(10)); err != nil {
			t.Errorf("%s: ValidateMonitor = %v, want nil", monitorType, err)
		}
		if err := ValidateMonitor(req(60)); err == nil || !strings.Contains(err.Error(), "timeout_seconds must be less than interval_seconds") {
			t.Errorf("%s: ValidateMonitor with timeout = interval = %v", monitorType, err)
		}
	}
}
