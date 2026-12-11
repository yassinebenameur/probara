package validation

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yassinebenameur/probara/api/internal/models"
	"github.com/yassinebenameur/probara/shared/tlscert"
)

// tlsExpiryKey is the setting of the tls_expiry alert.
const tlsExpiryKey = "tls_min_days_valid"

// tlsExpiryTypeLabels names the certificate-recording types in the refusal.
var tlsExpiryTypeLabels = map[string]string{
	"http": "HTTP", "sip": "SIP", "tcp": "TCP", "smtp": "SMTP", "imap": "IMAP", "pop3": "POP3",
	"grpc": "gRPC", "websocket": "WebSocket", "postgres": "PostgreSQL", "mysql": "MySQL",
	"mongodb": "MongoDB", "rabbitmq": "RabbitMQ", "mssql": "SQL Server", "redis": "Redis",
}

// rejectTLSExpiryThreshold refuses tls_min_days_valid on a type whose
// certificate is recorded (tlscert.Types, the inventory lists it) but does
// not alert (not in tlscert.ExpiryAlertTypes). Those structs have no such
// field, so the key would otherwise be stored as-is and mislead: the
// threshold would do nothing. The exact top-level key is refused, even null.
// Types that record no certificate are left to their own validators.
// ValidatorRegistry.Validate runs it for every type.
func rejectTLSExpiryThreshold(monitorType models.MonitorType, configRaw json.RawMessage) error {
	typ := string(monitorType)
	if !tlscert.RecordsCertificate(typ) || tlscert.AlertsOnExpiry(typ) {
		return nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(configRaw, &top); err != nil {
		return nil // the type's own decode reports malformed JSON
	}
	if _, ok := top[tlsExpiryKey]; !ok {
		return nil
	}
	alerting := make([]string, len(tlscert.ExpiryAlertTypes))
	for i, t := range tlscert.ExpiryAlertTypes {
		alerting[i] = tlsExpiryTypeLabel(t)
	}
	last := len(alerting) - 1
	return fmt.Errorf("%s is not supported on %s monitors: their certificate is listed in the certificate inventory, but certificate expiry alerts are available only on %s and %s monitors",
		tlsExpiryKey, tlsExpiryTypeLabel(typ), strings.Join(alerting[:last], ", "), alerting[last])
}

func tlsExpiryTypeLabel(typ string) string {
	if label := tlsExpiryTypeLabels[typ]; label != "" {
		return label
	}
	return typ
}
