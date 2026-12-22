package models

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestUDPMonitorConfigValidate(t *testing.T) {
	valid := []string{
		`{"host":"dns.internal","port":53,"send_hex":"00 01","expect_regex":"."}`,
		`{"host":"10.0.0.5","port":7,"send":"ping\r\n","expect":"pong"}`,
		`{"host":"game.example.com","port":27015,"send":"\\xff\\xff\\xff\\xffTSource Engine Query\\0","expect":"\\xff\\xff\\xff\\xff","expect_regex":"I","read_limit_bytes":4096}`,
		`{"host":"a.example","port":1,"send":"x","expect":"y","read_limit_bytes":1}`,
	}
	for _, raw := range valid {
		var c UDPMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("%s: Validate() = %v, want nil", raw, err)
		}
	}
	invalid := map[string]string{
		`{"host":"","port":1,"send":"x","expect":"y"}`:                                  "host is required",
		`{"host":"a b","port":1,"send":"x","expect":"y"}`:                               "host must be a valid IP address or hostname",
		`{"host":"a.example","port":0,"send":"x","expect":"y"}`:                         "port must be between",
		`{"host":"a.example","port":65536,"send":"x","expect":"y"}`:                     "port must be between",
		`{"host":"a.example","port":1,"expect":"y"}`:                                    "one of send or send_hex is required",
		`{"host":"a.example","port":1,"send":"x","send_hex":"00","expect":"y"}`:         "set only one of send and send_hex",
		`{"host":"a.example","port":1,"send_hex":"0g","expect":"y"}`:                    "send_hex must be an even number of hex digits",
		`{"host":"a.example","port":1,"send_hex":"001","expect":"y"}`:                   "send_hex must be an even number of hex digits",
		`{"host":"a.example","port":1,"send_hex":"   ","expect":"y"}`:                   "send_hex must not be empty",
		`{"host":"a.example","port":1,"send":"\\q","expect":"y"}`:                       "send: unknown escape \\q",
		`{"host":"a.example","port":1,"send":"x\\","expect":"y"}`:                       "send: a trailing backslash",
		`{"host":"a.example","port":1,"send":"\\x4","expect":"y"}`:                      "send: \\x needs two hex digits",
		`{"host":"a.example","port":1,"send":"x"}`:                                      "one of expect or expect_regex is required",
		`{"host":"a.example","port":1,"send":"x","expect":"\\z"}`:                       "expect: unknown escape",
		`{"host":"a.example","port":1,"send":"x","expect_regex":"("}`:                   "expect_regex is not a valid regular expression",
		`{"host":"a.example","port":1,"send":"x","expect":"y","read_limit_bytes":0}`:    "read_limit_bytes must be between 1 and 4096",
		`{"host":"a.example","port":1,"send":"x","expect":"y","read_limit_bytes":4097}`: "read_limit_bytes must be between 1 and 4096",
	}
	for raw, want := range invalid {
		var c UDPMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Validate() = %v, want %q", raw, err, want)
		}
	}
	tooBig := UDPMonitorConfig{Host: "a.example", Port: 1, Send: strings.Repeat("x", UDPMaxPayloadBytes+1), Expect: "y"}
	if err := tooBig.Validate(); err == nil || !strings.Contains(err.Error(), "at most 4096 bytes") {
		t.Errorf("oversized payload: Validate() = %v", err)
	}
}

func TestUDPPayloadDecoding(t *testing.T) {
	c := UDPMonitorConfig{Send: `\x00\r\n\t\\a\0é`}
	got, err := c.Payload()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0, '\r', '\n', '\t', '\\', 'a', 0, 0xc3, 0xa9}
	if !bytes.Equal(got, want) {
		t.Fatalf("Payload() = %v, want %v", got, want)
	}
	hexed, err := UDPMonitorConfig{SendHex: "de AD\nbe ef"}.Payload()
	if err != nil || !bytes.Equal(hexed, []byte{0xde, 0xad, 0xbe, 0xef}) {
		t.Fatalf("hex Payload() = %v, %v", hexed, err)
	}
	if got := (UDPMonitorConfig{}).EffectiveReadLimit(); got != UDPDefaultReadLimitBytes {
		t.Fatalf("default read limit = %d", got)
	}
}

// EscapeBytes writes what DecodeEscapes reads back, in ASCII.
func TestEscapeBytesRoundTrip(t *testing.T) {
	raw := []byte("ok\x00\xff\\\r\n\t~ é")
	escaped := EscapeBytes(raw)
	if escaped != `ok\x00\xff\\\r\n\t~ \xc3\xa9` {
		t.Fatalf("EscapeBytes = %q", escaped)
	}
	back, err := DecodeEscapes(escaped)
	if err != nil || !bytes.Equal(back, raw) {
		t.Fatalf("round trip = %v, %v", back, err)
	}
}

func TestNTPMonitorConfigValidate(t *testing.T) {
	valid := []string{
		`{"host":"pool.ntp.org"}`,
		`{"host":"10.0.0.1","port":123,"max_offset_ms":100,"max_stratum":3}`,
		`{"host":"time.example.com","port":1123,"max_stratum":15,"max_offset_ms":86400000}`,
		`{"host":"2001:db8::1","max_stratum":1,"max_offset_ms":1}`,
	}
	for _, raw := range valid {
		var c NTPMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("%s: Validate() = %v, want nil", raw, err)
		}
	}
	invalid := map[string]string{
		`{"host":""}`:                                   "host is required",
		`{"host":"bad host"}`:                           "host must be a valid IP address or hostname",
		`{"host":"a.example","port":-1}`:                "port must be between",
		`{"host":"a.example","port":70000}`:             "port must be between",
		`{"host":"a.example","max_offset_ms":0}`:        "max_offset_ms must be between 1 and",
		`{"host":"a.example","max_offset_ms":86400001}`: "max_offset_ms must be between 1 and",
		`{"host":"a.example","max_stratum":0}`:          "max_stratum must be between 1 and 15",
		`{"host":"a.example","max_stratum":16}`:         "max_stratum must be between 1 and 15",
	}
	for raw, want := range invalid {
		var c NTPMonitorConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Validate() = %v, want %q", raw, err, want)
		}
	}
	if got := (NTPMonitorConfig{}).EffectivePort(); got != 123 {
		t.Fatalf("default port = %d", got)
	}
}

// expect_regex is matched against Latin1View, one character per byte, so
// \xHH means the byte 0xHH; the API refuses patterns that could never match
// under that reading.
func TestUDPExpectRegexMatchesBytes(t *testing.T) {
	reply := Latin1View([]byte{0xff, 0xff, 0xff, 0xff, 'I', 0xc3, 0xa9})
	for pattern, want := range map[string]bool{
		`^\xff\xff\xff\xffI`: true,
		`^\xff{4}I`:          true,
		`\xc3\xa9$`:          true,
		`^\xff\xfe`:          false,
		`\xe9`:               false,
	} {
		re, err := CompileUDPExpectRegex(pattern)
		if err != nil {
			t.Fatalf("%s: %v", pattern, err)
		}
		if got := re.MatchString(reply); got != want {
			t.Errorf("/%s/ matched %v, want %v", pattern, got, want)
		}
	}
	for pattern, want := range map[string]string{
		`é`:        "expect_regex must be ASCII",
		`\x{263a}`: "above \\xff and can never match",
		`(`:        "expect_regex is not a valid regular expression",
	} {
		if _, err := CompileUDPExpectRegex(pattern); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", pattern, err, want)
		}
	}
	if err := (UDPMonitorConfig{Host: "a.example", Port: 1, Send: "x", ExpectRegex: "é"}).Validate(); err == nil {
		t.Error("Validate accepted a non-ASCII expect_regex")
	}
	if got := Latin1View([]byte{0x41, 0x80, 0xff}); got != "A\u0080ÿ" {
		t.Errorf("Latin1View = %q", got)
	}
}
