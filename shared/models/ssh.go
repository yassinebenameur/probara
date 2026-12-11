package models

import (
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net"
	"strings"
)

// SSHDefaultPort is the port an ssh monitor dials when port is unset.
const SSHDefaultPort = 22

// SSHMonitorConfig is an SSH server check: a TCP connect and the SSH key
// exchange, recording the server's version string and host key, optionally
// followed by a login. It never opens a session, runs a command, requests a
// subsystem or forwards anything: a login is authenticated and the
// connection closed.
//
// Credentials are optional as a whole. Without a password or private_key the
// check stops after the key exchange (the server refusing the "none" login
// is expected); with one of them the login must succeed. password,
// private_key and private_key_passphrase are secret fields (see
// shared/secrets.MonitorSecretFields).
type SSHMonitorConfig struct {
	Host string `json:"host"`
	Port int    `json:"port,omitempty"` // default 22
	// HostKeySHA256 pins the server's host key: the OpenSSH fingerprint
	// ("SHA256:" + unpadded base64 of the key's SHA-256), with or without the
	// prefix. A different key fails the check. Empty accepts any key.
	HostKeySHA256 string `json:"host_key_sha256,omitempty"`
	// Username is the login name; it is only used with a password or a
	// private key.
	Username             string `json:"username,omitempty"`
	Password             string `json:"password,omitempty"`
	PrivateKey           string `json:"private_key,omitempty"`
	PrivateKeyPassphrase string `json:"private_key_passphrase,omitempty"`
}

// EffectivePort is the port the check dials.
func (c SSHMonitorConfig) EffectivePort() int {
	if c.Port == 0 {
		return SSHDefaultPort
	}
	return c.Port
}

// HasCredentials reports whether the check logs in: a password or a private
// key is set. A username alone is not a credential.
func (c SSHMonitorConfig) HasCredentials() bool {
	return c.Password != "" || c.PrivateKey != ""
}

// NormalizeSSHHostKeyFingerprint returns the canonical OpenSSH form
// ("SHA256:" + unpadded standard base64 of a 32-byte digest) of a pasted
// fingerprint. It accepts the value with or without the "SHA256:" prefix (in
// any case) and with base64 padding, as some tools print it.
func NormalizeSSHHostKeyFingerprint(value string) (string, error) {
	fp := strings.TrimSpace(value)
	if len(fp) >= len("sha256:") && strings.EqualFold(fp[:len("sha256:")], "sha256:") {
		fp = fp[len("sha256:"):]
	}
	fp = strings.TrimRight(fp, "=")
	digest, err := base64.RawStdEncoding.DecodeString(fp)
	if err != nil || len(digest) != 32 {
		return "", fmt.Errorf("host_key_sha256 must be a SHA256 host key fingerprint, e.g. SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU")
	}
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(digest), nil
}

// Validate checks an ssh config. The API runs it on the submitted config
// (where a stored secret may be the "***" placeholder or absent) and on the
// config merged with the stored secrets, and the worker on every job, so the
// rules read only what each of those has: presence for secrets, content only
// for a pasted key.
func (c SSHMonitorConfig) Validate() error {
	host := strings.TrimSpace(c.Host)
	if host == "" {
		return fmt.Errorf("host is required")
	}
	if net.ParseIP(host) == nil && !IsValidHostname(host) {
		return fmt.Errorf("host must be a valid IP address or hostname")
	}
	if c.Port != 0 && (c.Port < 1 || c.Port > 65535) {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if strings.TrimSpace(c.HostKeySHA256) != "" {
		if _, err := NormalizeSSHHostKeyFingerprint(c.HostKeySHA256); err != nil {
			return err
		}
	}
	if strings.ContainsAny(c.Username, "\r\n\x00") {
		return fmt.Errorf("username cannot contain line breaks")
	}
	if c.Password != "" && c.PrivateKey != "" {
		return fmt.Errorf("set either password or private_key, not both")
	}
	if c.HasCredentials() && strings.TrimSpace(c.Username) == "" {
		return fmt.Errorf("username is required with a password or private_key")
	}
	if c.Password != "" && c.PrivateKeyPassphrase != "" {
		return fmt.Errorf("private_key_passphrase only applies to a private_key")
	}
	if key := strings.TrimSpace(c.PrivateKey); key != "" && !isStoredSecretStandIn(key) {
		block, _ := pem.Decode([]byte(key))
		if block == nil || !strings.Contains(block.Type, "PRIVATE KEY") {
			return fmt.Errorf("private_key must be a PEM private key (-----BEGIN OPENSSH PRIVATE KEY----- or similar)")
		}
	}
	return nil
}

// isStoredSecretStandIn reports the values the API validates in place of a
// stored secret: the "***" mask (keep the stored value) and a ciphertext
// envelope (a JSON object, after the write-only merge). Neither carries the
// content a format check could read.
func isStoredSecretStandIn(value string) bool {
	return value == "***" || strings.HasPrefix(value, "{")
}
