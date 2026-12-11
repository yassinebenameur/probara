package models

import (
	"encoding/json"
	"strings"
	"testing"
)

const testSSHKeyPEM = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----"

func TestSSHMonitorConfigValidate(t *testing.T) {
	key, _ := json.Marshal(testSSHKeyPEM)
	valid := []string{
		`{"host":"bastion.example.com"}`,
		`{"host":"10.0.0.5","port":2222}`,
		`{"host":"bastion.example.com","host_key_sha256":"SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU"}`,
		`{"host":"bastion.example.com","host_key_sha256":"47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="}`,
		`{"host":"bastion.example.com","username":"probe","password":"pw"}`,
		`{"host":"bastion.example.com","username":"probe","private_key":` + string(key) + `}`,
		`{"host":"bastion.example.com","username":"probe","private_key":` + string(key) + `,"private_key_passphrase":"pp"}`,
		// Placeholders: the API validates a submitted config before the
		// write-only merge, and the merged one holds ciphertext envelopes.
		`{"host":"bastion.example.com","username":"probe","password":"***"}`,
		`{"host":"bastion.example.com","username":"probe","private_key":"***","private_key_passphrase":"***"}`,
		`{"host":"bastion.example.com","username":"probe","private_key":"{\"alg\":\"x\",\"ct\":\"y\"}"}`,
		// A username alone is not a credential (the form never sends one,
		// and an API update may omit a stored secret).
		`{"host":"bastion.example.com","username":"probe"}`,
	}
	for _, raw := range valid {
		var c SSHMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("%s: Validate() = %v, want nil", raw, err)
		}
	}

	invalid := map[string]string{
		`{"host":""}`:                                                                           "host is required",
		`{"host":"bad host"}`:                                                                   "host must be a valid IP address or hostname",
		`{"host":"a.example","port":70000}`:                                                     "port must be between 1 and 65535",
		`{"host":"a.example","port":-1}`:                                                        "port must be between 1 and 65535",
		`{"host":"a.example","host_key_sha256":"nope"}`:                                         "host_key_sha256 must be a SHA256 host key fingerprint",
		`{"host":"a.example","host_key_sha256":"SHA256:AAAA"}`:                                  "host_key_sha256 must be a SHA256",
		`{"host":"a.example","username":"pro\nbe","password":"pw"}`:                             "username cannot contain line breaks",
		`{"host":"a.example","username":"probe","password":"pw","private_key":"k"}`:             "set either password or private_key, not both",
		`{"host":"a.example","username":"probe","password":"***","private_key":"***"}`:          "set either password or private_key, not both",
		`{"host":"a.example","password":"pw"}`:                                                  "username is required with a password or private_key",
		`{"host":"a.example","private_key":"***"}`:                                              "username is required",
		`{"host":"a.example","username":"probe","password":"pw","private_key_passphrase":"pp"}`: "private_key_passphrase only applies to a private_key",
		`{"host":"a.example","username":"probe","private_key":"not a key"}`:                     "private_key must be a PEM private key",
		`{"host":"a.example","username":"probe","private_key":"-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----"}`: "private_key must be a PEM private key",
	}
	for raw, want := range invalid {
		var c SSHMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Validate() = %v, want %q", raw, err, want)
		}
		if err != nil && (strings.Contains(err.Error(), `"pw"`) || strings.Contains(err.Error(), "not a key")) {
			t.Errorf("%s: error %q echoes a secret", raw, err)
		}
	}
}

func TestNormalizeSSHHostKeyFingerprint(t *testing.T) {
	const canonical = "SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU"
	for _, in := range []string{
		canonical,
		"47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU",
		"sha256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU",
		" SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU= ",
	} {
		got, err := NormalizeSSHHostKeyFingerprint(in)
		if err != nil || got != canonical {
			t.Errorf("NormalizeSSHHostKeyFingerprint(%q) = %q, %v; want %q", in, got, err, canonical)
		}
	}
	for _, in := range []string{"", "SHA256:", "MD5:aa:bb", "SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFUAA"} {
		if got, err := NormalizeSSHHostKeyFingerprint(in); err == nil {
			t.Errorf("NormalizeSSHHostKeyFingerprint(%q) = %q, want an error", in, got)
		}
	}
}

func TestSSHMonitorConfigDefaults(t *testing.T) {
	if got := (SSHMonitorConfig{Host: "a"}).EffectivePort(); got != 22 {
		t.Fatalf("EffectivePort = %d, want 22", got)
	}
	if got := (SSHMonitorConfig{Host: "a", Port: 2222}).EffectivePort(); got != 2222 {
		t.Fatalf("EffectivePort = %d, want 2222", got)
	}
	if (SSHMonitorConfig{Username: "probe"}).HasCredentials() {
		t.Fatal("a username alone must not count as credentials")
	}
	if !(SSHMonitorConfig{Username: "probe", PrivateKey: "k"}).HasCredentials() {
		t.Fatal("a private key is a credential")
	}
}
