package models

import (
	"encoding/hex"
	"fmt"
	"net"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

// UDP monitor bounds. The API validator and the worker both apply them
// through UDPMonitorConfig.Validate.
const (
	// UDPDefaultReadLimitBytes is how much of the reply is matched when
	// read_limit_bytes is absent.
	UDPDefaultReadLimitBytes = 1024
	// UDPMaxReadLimitBytes bounds read_limit_bytes.
	UDPMaxReadLimitBytes = 4096
	// UDPMaxPayloadBytes bounds the datagram a check sends (send or
	// send_hex, decoded).
	UDPMaxPayloadBytes = 4096
)

// UDPMonitorConfig sends one datagram to host:port and expects a reply that
// matches. UDP has no handshake, so a port that answers nothing looks the
// same as a port nobody listens on: a check without an expectation would
// prove nothing, and Validate refuses it.
type UDPMonitorConfig struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	// Send is the payload as text with backslash escapes decoded
	// (DecodeEscapes: \\ \n \r \t \0 \xHH). Exactly one of send and
	// send_hex is set.
	Send string `json:"send,omitempty"`
	// SendHex is the payload as hex digits; whitespace is ignored.
	SendHex string `json:"send_hex,omitempty"`
	// Expect must occur in the reply, escapes decoded as for send.
	Expect string `json:"expect,omitempty"`
	// ExpectRegex must match the reply (Go RE2 syntax) read one byte per
	// character (Latin1View), so \xHH in the pattern means the byte 0xHH.
	// The pattern must be ASCII: a non-ASCII byte is written \xHH. With
	// both expect and expect_regex set, both must hold.
	ExpectRegex string `json:"expect_regex,omitempty"`
	// ReadLimitBytes is how much of the reply is matched and kept;
	// absent means UDPDefaultReadLimitBytes.
	ReadLimitBytes *int `json:"read_limit_bytes,omitempty"`
}

// Payload is the datagram the check sends.
func (c UDPMonitorConfig) Payload() ([]byte, error) {
	if c.SendHex != "" {
		digits := strings.Join(strings.Fields(c.SendHex), "")
		b, err := hex.DecodeString(digits)
		if err != nil {
			return nil, fmt.Errorf("send_hex must be an even number of hex digits")
		}
		return b, nil
	}
	b, err := DecodeEscapes(c.Send)
	if err != nil {
		return nil, fmt.Errorf("send: %w", err)
	}
	return b, nil
}

// ExpectBytes is the decoded expect substring (nil when unset).
func (c UDPMonitorConfig) ExpectBytes() ([]byte, error) {
	if c.Expect == "" {
		return nil, nil
	}
	b, err := DecodeEscapes(c.Expect)
	if err != nil {
		return nil, fmt.Errorf("expect: %w", err)
	}
	return b, nil
}

// EffectiveReadLimit is read_limit_bytes or its default.
func (c UDPMonitorConfig) EffectiveReadLimit() int {
	if c.ReadLimitBytes == nil {
		return UDPDefaultReadLimitBytes
	}
	return *c.ReadLimitBytes
}

// Validate checks a UDP config. The worker runs it on every job too.
func (c UDPMonitorConfig) Validate() error {
	host := strings.TrimSpace(c.Host)
	if host == "" {
		return fmt.Errorf("host is required")
	}
	if net.ParseIP(host) == nil && !IsValidHostname(host) {
		return fmt.Errorf("host must be a valid IP address or hostname")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	switch {
	case c.Send == "" && c.SendHex == "":
		return fmt.Errorf("one of send or send_hex is required")
	case c.Send != "" && c.SendHex != "":
		return fmt.Errorf("set only one of send and send_hex")
	}
	payload, err := c.Payload()
	if err != nil {
		return err
	}
	if len(payload) == 0 {
		return fmt.Errorf("send_hex must not be empty")
	}
	if len(payload) > UDPMaxPayloadBytes {
		return fmt.Errorf("the payload must be at most %d bytes", UDPMaxPayloadBytes)
	}
	if c.Expect == "" && c.ExpectRegex == "" {
		return fmt.Errorf("one of expect or expect_regex is required: a UDP port that stays silent proves nothing")
	}
	if _, err := c.ExpectBytes(); err != nil {
		return err
	}
	if c.ExpectRegex != "" {
		if _, err := CompileUDPExpectRegex(c.ExpectRegex); err != nil {
			return err
		}
	}
	if c.ReadLimitBytes != nil && (*c.ReadLimitBytes < 1 || *c.ReadLimitBytes > UDPMaxReadLimitBytes) {
		return fmt.Errorf("read_limit_bytes must be between 1 and %d", UDPMaxReadLimitBytes)
	}
	return nil
}

// CompileUDPExpectRegex compiles expect_regex for matching against
// Latin1View of a reply, where every byte is one character U+0000-U+00FF.
// Under that convention \xHH is the byte 0xHH, and a character above \xff
// could never match, so the pattern must be ASCII (non-ASCII bytes written
// \xHH) and may not name a character above \xff. The API validator and the
// worker both compile through it.
func CompileUDPExpectRegex(pattern string) (*regexp.Regexp, error) {
	for _, r := range pattern {
		if r >= utf8.RuneSelf {
			return nil, fmt.Errorf("expect_regex must be ASCII: write the byte of a non-ASCII character as \\xHH (é in UTF-8 is \\xc3\\xa9)")
		}
	}
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return nil, fmt.Errorf("expect_regex is not a valid regular expression: %v", err)
	}
	if above := runeAboveByte(parsed); above >= 0 {
		return nil, fmt.Errorf("expect_regex matches bytes: \\x{%x} is above \\xff and can never match", above)
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("expect_regex is not a valid regular expression: %v", err)
	}
	return re, nil
}

// runeAboveByte returns the first literal character above U+00FF in re, or
// -1. Character classes are left alone: a class reaching past \xff still
// matches its bytes.
func runeAboveByte(re *syntax.Regexp) rune {
	if re.Op == syntax.OpLiteral {
		for _, r := range re.Rune {
			if r > 0xff {
				return r
			}
		}
	}
	for _, sub := range re.Sub {
		if r := runeAboveByte(sub); r >= 0 {
			return r
		}
	}
	return -1
}

// Latin1View is b as a string of one character per byte (byte 0xHH is
// U+00HH), the text expect_regex is matched against: Go's regexp reads its
// input as UTF-8, so on the raw bytes every byte of 0x80 and above that is not
// valid UTF-8 would read as U+FFFD and \xff could never match it.
func Latin1View(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

// DecodeEscapes turns the text form of a payload into bytes: \\ \n \r \t
// \0 and \xHH (two hex digits) are decoded, every other character stands for
// its UTF-8 bytes, and any other backslash sequence is an error, so a typo
// is refused on save rather than sent.
func DecodeEscapes(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			out = append(out, s[i])
			continue
		}
		if i+1 >= len(s) {
			return nil, fmt.Errorf("a trailing backslash must be written \\\\")
		}
		i++
		switch s[i] {
		case '\\':
			out = append(out, '\\')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case '0':
			out = append(out, 0)
		case 'x':
			if i+2 >= len(s) {
				return nil, fmt.Errorf("\\x needs two hex digits")
			}
			b, err := hex.DecodeString(s[i+1 : i+3])
			if err != nil {
				return nil, fmt.Errorf("\\x needs two hex digits")
			}
			out = append(out, b[0])
			i += 2
		default:
			return nil, fmt.Errorf("unknown escape \\%c (use \\\\ \\n \\r \\t \\0 or \\xHH)", s[i])
		}
	}
	return out, nil
}

// EscapeBytes is the inverse of DecodeEscapes for display: printable ASCII
// stays as is, a backslash doubles, \n \r \t keep their short form and every
// other byte reads \xHH. The result is ASCII, so it is valid UTF-8 whatever
// the peer sent, and pasting it into send or expect gives the same bytes.
func EscapeBytes(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch {
		case c == '\\':
			sb.WriteString(`\\`)
		case c == '\n':
			sb.WriteString(`\n`)
		case c == '\r':
			sb.WriteString(`\r`)
		case c == '\t':
			sb.WriteString(`\t`)
		case c >= 0x20 && c <= 0x7e:
			sb.WriteByte(c)
		default:
			fmt.Fprintf(&sb, `\x%02x`, c)
		}
	}
	return sb.String()
}
