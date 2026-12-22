package models

import (
	"encoding/json"
	"testing"
)

// The TLS rule the Redis and RabbitMQ checkers follow: the TLS scheme,
// tls_enabled or pasted material means TLS in either connection mode.
func TestDBUsesTLS(t *testing.T) {
	cases := []struct {
		config string
		redis  bool
		rabbit bool
	}{
		{config: `{"host":"h"}`},
		{config: `{"host":"h","tls_enabled":false}`},
		{config: `{"host":"h","tls_enabled":true}`, redis: true, rabbit: true},
		{config: `{"host":"h","tls_ca_pem":"  "}`},
		{config: `{"host":"h","tls_ca_pem":"-----BEGIN CERTIFICATE-----"}`, redis: true, rabbit: true},
		{config: `{"host":"h","tls_client_key_pem":"k"}`, redis: true, rabbit: true},
		{config: `{"connection_string":"redis://h:6379/0"}`},
		{config: `{"connection_string":"redis://h:6379/0","tls_enabled":true}`, redis: true, rabbit: true},
		{config: `{"connection_string":"rediss://h:6380/0"}`, redis: true},
		{config: `{"connection_string":"REDISS://h"}`, redis: true},
		{config: `{"connection_string":"amqp://u:p@h/"}`},
		{config: `{"connection_string":"amqp://u:p@h/","tls_ca_pem":"x"}`, redis: true, rabbit: true},
		{config: `{"connection_string":"amqps://u:p@h/"}`, rabbit: true},
	}
	for _, tc := range cases {
		var r RedisMonitorConfig
		var q RabbitMQMonitorConfig
		if err := json.Unmarshal([]byte(tc.config), &r); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(tc.config), &q); err != nil {
			t.Fatal(err)
		}
		if got := r.UsesTLS(); got != tc.redis {
			t.Errorf("redis %s: UsesTLS = %v, want %v", tc.config, got, tc.redis)
		}
		if got := q.UsesTLS(); got != tc.rabbit {
			t.Errorf("rabbitmq %s: UsesTLS = %v, want %v", tc.config, got, tc.rabbit)
		}
	}
}
