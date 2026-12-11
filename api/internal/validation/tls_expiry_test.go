package validation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yassinebenameur/probara/api/internal/models"
	"github.com/yassinebenameur/probara/shared/tlscert"
)

// Every type whose results carry a certificate (tlscert.MetricsPaths, which
// also feeds the inventory) either supports tls_min_days_valid, and with it
// the tls_expiry alert, or refuses it on create: the alerter keys on the
// presence of the field alone, whatever the type.
func TestTLSExpiryThresholdOnlyWhereSupported(t *testing.T) {
	// A valid config per certificate-recording type, TLS on.
	configs := map[string]string{
		"http":      `{"url":"https://example.com","method":"GET"}`,
		"sip":       `{"host":"sip.example.com","transport":"tls","method":"options"}`,
		"tcp":       `{"host":"imap.example.com","port":993,"use_tls":true}`,
		"grpc":      `{"host":"grpc.example.com","port":443,"use_tls":true}`,
		"websocket": `{"url":"wss://ws.example.com/socket"}`,
		"postgres":  `{"host":"db.example.com","port":5432,"username":"probe","ssl_mode":"require"}`,
		"mysql":     `{"host":"db.example.com","port":3306,"username":"probe","tls_enabled":true}`,
		"mongodb":   `{"host":"db.example.com","port":27017,"tls_enabled":true}`,
		"rabbitmq":  `{"host":"mq.example.com","port":5671,"username":"probe","tls_enabled":true}`,
		"smtp":      `{"host":"mx.example.com","security":"starttls"}`,
		"imap":      `{"host":"imap.example.com","security":"tls"}`,
		"pop3":      `{"host":"pop.example.com","security":"tls"}`,
		"mssql":     `{"host":"db.example.com","port":1433,"username":"probe","tls_enabled":true}`,
	}
	supported := map[string]bool{"http": true, "sip": true, "tcp": true, "smtp": true, "imap": true, "pop3": true}

	for _, typ := range tlscert.Types() {
		t.Run(typ, func(t *testing.T) {
			base, ok := configs[typ]
			if !ok {
				t.Fatalf("no fixture for %s: add one, and decide whether it supports tls_min_days_valid", typ)
			}
			req := func(config string) *models.CreateMonitorRequest {
				return &models.CreateMonitorRequest{Name: typ, Type: models.MonitorType(typ), Config: json.RawMessage(config), IntervalSeconds: 60, TimeoutSeconds: 10}
			}
			if err := ValidateMonitor(req(base)); err != nil {
				t.Fatalf("fixture is not valid: %v", err)
			}
			withKey := base[:len(base)-1] + `,"tls_min_days_valid":14}`
			err := ValidateMonitor(req(withKey))
			if supported[typ] {
				if err != nil {
					t.Fatalf("tls_min_days_valid refused on %s: %v", typ, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "tls_min_days_valid is not supported") {
				t.Fatalf("tls_min_days_valid on %s: err = %v, want it refused", typ, err)
			}
			// Even null: the alerter selects on the key, not its value.
			if err := ValidateMonitor(req(base[:len(base)-1] + `,"tls_min_days_valid":null}`)); err == nil {
				t.Fatalf("tls_min_days_valid: null accepted on %s", typ)
			}
		})
	}
}
