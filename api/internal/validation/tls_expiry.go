package validation

import (
	"encoding/json"
	"fmt"
)

// tlsExpiryKey is the config key the alerter's tls_expiry evaluation selects
// monitors by (`config ? 'tls_min_days_valid'`, whatever the type).
const tlsExpiryKey = "tls_min_days_valid"

// rejectTLSExpiryThreshold refuses tls_min_days_valid on a type whose
// certificate the inventory lists but which has no certificate expiry alert
// (gRPC, WebSocket, PostgreSQL, MySQL, MongoDB, RabbitMQ, SQL Server). Their
// structs have no such field, so the key would otherwise be stored as-is and
// the alerter, which keys on its presence alone, would start alerting for the
// type.
func rejectTLSExpiryThreshold(configRaw json.RawMessage, typeLabel string) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(configRaw, &top); err != nil {
		return nil // the type's own decode reports malformed JSON
	}
	if _, ok := top[tlsExpiryKey]; ok {
		return fmt.Errorf("%s is not supported on %s monitors: their certificate is listed in the certificate inventory, but certificate expiry alerts are available only on HTTP, SIP, TCP, SMTP, IMAP and POP3 monitors", tlsExpiryKey, typeLabel)
	}
	return nil
}
