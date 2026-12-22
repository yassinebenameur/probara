package secrets

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// MonitorSecretFields maps a monitor type to the top-level config keys that
// hold secrets. Types not listed here have no secret fields and their configs
// pass through every helper unchanged. Keep this in sync with the config
// structs in shared/models and the validators in api/internal/validation.
// connection_string is secret in its entirety because URIs commonly embed
// credentials (redis://user:pass@host, postgres://user:pass@host/db, …);
// tls_client_key_pem is the private half of an mTLS client pair.
var MonitorSecretFields = map[string][]string{
	"prometheus": {"password", "bearer_token"},
	"redis":      {"password", "connection_string", "tls_client_key_pem"},
	"postgres":   {"password", "connection_string", "tls_client_key_pem"},
	"mongodb":    {"password", "connection_string", "tls_client_key_pem"},
	"rabbitmq":   {"password", "connection_string", "tls_client_key_pem"},
	"mysql":      {"password", "connection_string", "tls_client_key_pem"},
	"mssql":      {"password", "connection_string"}, // no client certificates: see models.MSSQLMonitorConfig
	"sip":        {"password"},
	"smtp":       {"password"},
	"imap":       {"password"},
	"pop3":       {"password"},
	// Older push forms persisted a redundant copy of the webhook credential
	// in config as well as monitors.push_token. Protect that copy on exports
	// and all config reads too; the dedicated push-info endpoint owns access.
	"push": {"push_token"},
	// http basic auth: the username is plain config, the password secret.
	"http": {"basic_auth_password"},
	// ssh logs in with a password or a private key (and its passphrase).
	"ssh": {"password", "private_key", "private_key_passphrase"},
}

// MonitorSecretMapFields maps monitor types to config objects whose values are
// all secrets. WebSocket handshake headers are protected as a unit because
// credentials are not limited to Authorization: Cookie and arbitrary custom
// headers routinely carry bearer tokens too. Map keys remain visible so a
// client can edit the write-only values individually.
//
// http and grpc keep a plain map beside the secret one (`headers` /
// `secret_headers`, `metadata` / `secret_metadata`), and
// NormalizeSensitiveHeaders moves credential-named entries into the secret
// side on every write. A secret nested deeper than a top-level key (a
// synthetic step's header, a browser step's fill value) is never registered
// as a nested path: it is written as a {{name}} reference to the top-level
// `secret_variables` map, which the worker resolves and then redacts from
// everything a check reports.
var MonitorSecretMapFields = map[string][]string{
	"websocket":         {"headers"},
	"http":              {"secret_headers"},
	"grpc":              {"secret_metadata"},
	"synthetic_api":     {"secret_variables"},
	"synthetic_browser": {"secret_variables"},
}

// PlainCredentialPaths lists, per type, the plain config keys
// NormalizeSensitiveHeaders reads to find credentials, as paths from the
// config root ("*" is every element of an array). Config structs decode keys
// case-insensitively but the normalization matches them exactly, so a key on
// one of these paths spelled in another case (`Headers`, a step's `Request`)
// would carry a credential past it in plain text; validation refuses one
// (validateSecretKeySpelling in api/internal/validation).
var PlainCredentialPaths = map[string][][]string{
	"http":              {{"headers"}},
	"grpc":              {{"metadata"}},
	"synthetic_api":     {{"variables"}, {"steps"}, {"steps", "*", "request"}, {"steps", "*", "request", "headers"}},
	"synthetic_browser": {{"variables"}},
}

// HasMonitorSecrets reports whether a monitor type carries secret config fields.
func HasMonitorSecrets(monitorType string) bool {
	return len(MonitorSecretFields[monitorType]) > 0 || len(MonitorSecretMapFields[monitorType]) > 0
}

// HasSecretValues reports whether raw may hold a value in one of its type's
// secret fields. It is a byte-level pre-check with no JSON decode: false is
// definitive (no secret key appears anywhere in the document), true only
// means "decode and look". The transforms below short-circuit on it, so a
// config without secrets (most http monitors) costs one scan instead of a
// decode and re-encode on every dispatch to a location, check and read.
func HasSecretValues(monitorType string, raw json.RawMessage) bool {
	if len(raw) == 0 || !HasMonitorSecrets(monitorType) {
		return false
	}
	// A key can only hide from a literal match behind a \u escape; such a
	// document takes the slow path rather than skip encryption.
	if bytes.Contains(raw, []byte(`\u`)) {
		return true
	}
	for _, field := range MonitorSecretFields[monitorType] {
		if containsJSONKey(raw, field) {
			return true
		}
	}
	for _, field := range MonitorSecretMapFields[monitorType] {
		if containsJSONKey(raw, field) {
			return true
		}
	}
	return false
}

// containsJSONKey reports whether `"key"` occurs in raw. Registry field names
// are plain snake_case, so their JSON encoding is the literal name; an
// occurrence inside a string value is a harmless false positive. A key
// spelled in another case is not matched, which is why validation refuses
// one (validateSecretKeySpelling in api/internal/validation).
func containsJSONKey(raw []byte, key string) bool {
	return bytes.Contains(raw, []byte(`"`+key+`"`))
}

// EncryptMonitorConfig encrypts the secret fields of a monitor config. Values
// that already look like ciphertext envelopes (e.g. preserved on update) pass
// through unchanged. Configs for types without secret fields are returned as-is.
func EncryptMonitorConfig(enc Encryptor, monitorType string, raw json.RawMessage) (json.RawMessage, error) {
	return transformMonitorSecrets(monitorType, raw, func(field, value string) (string, error) {
		if value == "" || LooksLikeEnvelope(value) {
			return value, nil
		}
		ct, err := enc.Encrypt(value)
		if err != nil {
			return "", fmt.Errorf("encrypt field %q: %w", field, err)
		}
		return ct, nil
	})
}

// DecryptMonitorConfig decrypts the secret fields of a monitor config. Plain
// values pass through, which tolerates rows written before encryption was
// configured.
func DecryptMonitorConfig(enc Encryptor, monitorType string, raw json.RawMessage) (json.RawMessage, error) {
	return transformMonitorSecrets(monitorType, raw, func(field, value string) (string, error) {
		if value == "" {
			return value, nil
		}
		plain, err := enc.Decrypt(value)
		if err != nil {
			return "", fmt.Errorf("decrypt field %q: %w", field, err)
		}
		return plain, nil
	})
}

// MaskMonitorConfig replaces every non-empty secret field with MaskedSecret so
// plaintext (or ciphertext) never reaches API clients.
func MaskMonitorConfig(monitorType string, raw json.RawMessage) (json.RawMessage, error) {
	return transformMonitorSecrets(monitorType, raw, func(_, value string) (string, error) {
		if value == "" {
			return value, nil
		}
		return MaskedSecret, nil
	})
}

// MergeMonitorConfigSecrets resolves write-only secret placeholders in
// `incoming` against the previously stored config. A preserved value is the
// stored ciphertext, which EncryptMonitorConfig later passes through.
//
// Per scalar secret field the contract is:
//
//	absent                    -> keep the stored secret
//	MaskedSecret ("***")      -> keep the stored secret
//	"" (empty string)         -> clear the secret
//	any other value           -> replace with that value
//
// "Absent keeps" is deliberate and unambiguous because clearing already has an
// explicit spelling (""). A monitor update replaces the whole config, so a
// client that simply round-trips the config it read back — which never carries
// plaintext secrets — would otherwise silently destroy the credential. That is
// what happened to postgres monitors edited only to change tags. A UI switching
// between connection-string and discrete-field modes must therefore send the
// field it abandons as "" rather than omitting it.
//
// Map secret fields (MonitorSecretMapFields) follow the same rule at the level
// of the whole object: an entirely absent map field keeps the stored map. When
// the field IS present, its per-key semantics are unchanged — a key set to
// MaskedSecret keeps its stored value, a key set to "" or omitted from the
// submitted object is removed, because editing a map is explicit intent.
//
// On create `existing` is empty, so every "keep" degenerates to dropping the
// field and the rules above are a no-op.
func MergeMonitorConfigSecrets(monitorType string, incoming, existing json.RawMessage) (json.RawMessage, error) {
	fields := MonitorSecretFields[monitorType]
	mapFields := MonitorSecretMapFields[monitorType]
	if (len(fields) == 0 && len(mapFields) == 0) || len(incoming) == 0 {
		return incoming, nil
	}
	// No secret key on either side: nothing to keep, clear or resolve, so
	// the config passes through byte for byte.
	if !HasSecretValues(monitorType, incoming) && !HasSecretValues(monitorType, existing) {
		return incoming, nil
	}

	in, err := unmarshalConfigMap(incoming)
	if err != nil {
		return nil, err
	}
	prev := map[string]any{}
	if len(existing) > 0 {
		if prev, err = unmarshalConfigMap(existing); err != nil {
			return nil, err
		}
	}

	for _, field := range fields {
		v, present := in[field]
		if !present {
			// Absent means "keep": carry the stored secret forward instead of
			// destroying it. Clearing has its own spelling ("").
			if prevVal, ok := prev[field]; ok {
				in[field] = prevVal
			}
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		switch s {
		case MaskedSecret:
			if prevVal, ok := prev[field]; ok {
				in[field] = prevVal
			} else {
				delete(in, field)
			}
		case "":
			delete(in, field)
		}
	}

	for _, field := range mapFields {
		if _, present := in[field]; !present {
			// The whole map field is absent: keep the stored map rather than
			// dropping every value. A present map is edited per key below.
			if prevVal, ok := prev[field]; ok {
				in[field] = prevVal
			}
			continue
		}
		incomingValues, ok := stringMap(in[field])
		if !ok {
			continue
		}
		previousValues, _ := stringMap(prev[field])
		for key, value := range incomingValues {
			switch value {
			case MaskedSecret:
				if previous, found := lookupFold(previousValues, key); found {
					incomingValues[key] = previous
				} else {
					delete(incomingValues, key)
				}
			case "":
				delete(incomingValues, key)
			}
		}
		if len(incomingValues) == 0 {
			delete(in, field)
		} else {
			in[field] = incomingValues
		}
	}

	return json.Marshal(in)
}

// transformMonitorSecrets applies fn to each secret string field of the config.
// Non-string secret values are left untouched (validation rejects them upstream).
func transformMonitorSecrets(monitorType string, raw json.RawMessage, fn func(field, value string) (string, error)) (json.RawMessage, error) {
	fields := MonitorSecretFields[monitorType]
	mapFields := MonitorSecretMapFields[monitorType]
	if (len(fields) == 0 && len(mapFields) == 0) || !HasSecretValues(monitorType, raw) {
		return raw, nil
	}

	cfg, err := unmarshalConfigMap(raw)
	if err != nil {
		return nil, err
	}

	changed := false
	for _, field := range fields {
		v, ok := cfg[field]
		if !ok {
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		out, err := fn(field, s)
		if err != nil {
			return nil, err
		}
		if out != s {
			cfg[field] = out
			changed = true
		}
	}
	for _, field := range mapFields {
		values, ok := stringMap(cfg[field])
		if !ok {
			continue
		}
		for key, value := range values {
			out, err := fn(field+"."+key, value)
			if err != nil {
				return nil, err
			}
			if out != value {
				values[key] = out
				changed = true
			}
		}
		cfg[field] = values
	}

	if !changed {
		return raw, nil
	}
	return json.Marshal(cfg)
}

func stringMap(value any) (map[string]string, bool) {
	if value == nil {
		return nil, false
	}
	switch values := value.(type) {
	case map[string]string:
		return values, true
	case map[string]any:
		out := make(map[string]string, len(values))
		for key, value := range values {
			text, ok := value.(string)
			if !ok {
				return nil, false
			}
			out[key] = text
		}
		return out, true
	default:
		return nil, false
	}
}

func lookupFold(values map[string]string, key string) (string, bool) {
	for candidate, value := range values {
		if candidate == key || strings.EqualFold(candidate, key) {
			return value, true
		}
	}
	return "", false
}

func unmarshalConfigMap(raw json.RawMessage) (map[string]any, error) {
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("secrets: decode monitor config: %w", err)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	return cfg, nil
}
