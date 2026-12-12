package worker

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yassinebenameur/probara/shared/models"
)

// NTP packet layout (RFC 5905 §7.3): the 48-byte header, without extension
// fields or MAC, is all SNTP needs.
const (
	ntpPacketLen   = 48
	ntpVersion     = 4
	ntpModeClient  = 3
	ntpModeServer  = 4
	ntpLeapAlarm   = 3  // leap indicator 3: clock unsynchronised
	ntpStratumKiss = 0  // stratum 0: kiss-of-death, reference ID is the code
	ntpStratumUnsy = 16 // stratum 16: unsynchronised
	// ntpEpochOffset is the seconds from 1900-01-01 (NTP era 0) to the
	// Unix epoch.
	ntpEpochOffset = 2_208_988_800
)

// ntpKissMeanings explains the kiss codes a server sends to turn a client
// away (RFC 5905 §7.4).
var ntpKissMeanings = map[string]string{
	"DENY": "access denied",
	"RSTR": "access restricted",
	"RATE": "rate limited",
}

// NTPChecker implements Checker for NTP server monitors with an in-house
// SNTP client (RFC 4330): one version-4 client-mode request over UDP, and
// the server's reply judged on its own report (kiss-of-death, leap
// indicator, stratum) and on its clock offset from the worker's. The socket
// is dialled through dialGuard, so the server is vetted by the worker's SSRF
// policy. The request's transmit timestamp is 64 random bits, not the
// worker's clock (which is kept locally as T1, and not disclosed): a reply
// counts only when it is in server mode and echoes that nonce as its origin
// timestamp, so a blind spoofer cannot forge one.
type NTPChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewNTPChecker creates an NTP checker.
func NewNTPChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *NTPChecker {
	return &NTPChecker{blockPrivateIPs: blockPrivateIPs, allowedCIDRs: allowedCIDRs}
}

type ntpMetricsEnvelope struct {
	NTP *ntpMetrics `json:"ntp,omitempty"`
}

// ntpMetrics is metrics_data.ntp, recorded once a valid reply arrived.
type ntpMetrics struct {
	// OffsetMs is how far the server's clock is ahead of the worker's
	// (negative: behind), ((T2-T1)+(T3-T4))/2. Absent when the reply was
	// refused before its timestamps were read (kiss-of-death,
	// unsynchronised), never a false zero.
	OffsetMs *float64 `json:"offset_ms,omitempty"`
	// DelayMs is the network round trip without the server's own
	// processing time, (T4-T1)-(T3-T2). Absent with OffsetMs.
	DelayMs *float64 `json:"delay_ms,omitempty"`
	Stratum int      `json:"stratum"`
	// ReferenceID is the server's reference: a four-letter source or kiss
	// code at stratum 0 and 1, an IPv4 address (or IPv6 hash) above.
	ReferenceID string `json:"reference_id"`
	Leap        int    `json:"leap"`
	Version     int    `json:"version"`
}

// ntpReply is the part of a server reply the check reads.
type ntpReply struct {
	leap, version, mode, stratum int
	refID                        [4]byte
	origin, receive, transmit    uint64
}

func parseNTPReply(b []byte) ntpReply {
	r := ntpReply{
		leap:     int(b[0] >> 6),
		version:  int(b[0]>>3) & 7,
		mode:     int(b[0]) & 7,
		stratum:  int(b[1]),
		origin:   binary.BigEndian.Uint64(b[24:32]),
		receive:  binary.BigEndian.Uint64(b[32:40]),
		transmit: binary.BigEndian.Uint64(b[40:48]),
	}
	copy(r.refID[:], b[12:16])
	return r
}

// Check queries the server once and judges its reply.
func (c *NTPChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.NTPMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		errMsg := fmt.Sprintf("failed to unmarshal ntp config: %v", err)
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	if err := config.Validate(); err != nil {
		errMsg := err.Error()
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}

	timeout := time.Duration(timeoutSeconds) * time.Second
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	address := net.JoinHostPort(strings.TrimSpace(config.Host), strconv.Itoa(config.EffectivePort()))
	conn, err := newDialGuard(c.blockPrivateIPs, c.allowedCIDRs, timeout).DialContext(checkCtx, "udp", address)
	if err != nil {
		if ctx.Err() != nil {
			return udpInterrupted(ctx, nil)
		}
		return udpDialFailure(err)
	}
	defer conn.Close()
	defer udpArm(ctx, checkCtx, conn)()

	// The transmit timestamp is a random nonce (RFC 9109's data
	// minimisation does the same); T1 stays local.
	req := make([]byte, ntpPacketLen)
	req[0] = ntpVersion<<3 | ntpModeClient
	nonce := rand.Uint64()
	binary.BigEndian.PutUint64(req[40:], nonce)

	t1 := time.Now()
	if _, err := conn.Write(req); err != nil {
		latencyMs := time.Since(t1).Milliseconds()
		if ctx.Err() != nil {
			return udpInterrupted(ctx, &latencyMs)
		}
		errMsg := fmt.Sprintf("no reply: %v", err)
		return CheckResult{Status: "failure", ErrorMessage: &errMsg, LatencyMs: &latencyMs}
	}

	buf := make([]byte, udpMaxDatagram)
	ignored := 0
	for {
		n, err := conn.Read(buf)
		rtt := time.Since(t1)
		latencyMs := rtt.Milliseconds()
		if err != nil {
			if ctx.Err() != nil {
				return udpInterrupted(ctx, &latencyMs)
			}
			errMsg := ntpNoReplyMessage(err, timeoutSeconds, ignored)
			return CheckResult{Status: "failure", ErrorMessage: &errMsg, LatencyMs: &latencyMs}
		}
		if n < ntpPacketLen {
			ignored++
			continue
		}
		reply := parseNTPReply(buf[:n])
		// Not an answer to this request: a stray or spoofed datagram, or a
		// late answer to an earlier one. Keep waiting for ours.
		if reply.mode != ntpModeServer || reply.origin != nonce {
			ignored++
			continue
		}
		// T4 on the same clock as T1, advanced by the monotonic round trip
		// so a wall-clock step during the exchange does not skew it.
		return c.judge(config, reply, toNTPTime(t1), toNTPTime(t1.Add(rtt)), latencyMs)
	}
}

// judge turns a valid reply into the check's result.
func (c *NTPChecker) judge(config models.NTPMonitorConfig, reply ntpReply, t1, t4 uint64, latencyMs int64) CheckResult {
	metrics := ntpMetrics{
		Stratum:     reply.stratum,
		ReferenceID: ntpReferenceID(reply.stratum, reply.refID),
		Leap:        reply.leap,
		Version:     reply.version,
	}
	fail := func(msg string) CheckResult {
		metricsJSON, _ := json.Marshal(ntpMetricsEnvelope{NTP: &metrics})
		return CheckResult{Status: "failure", ErrorMessage: &msg, LatencyMs: &latencyMs, MetricsData: metricsJSON}
	}

	if reply.stratum == ntpStratumKiss {
		code := metrics.ReferenceID
		if meaning, ok := ntpKissMeanings[code]; ok {
			return fail(fmt.Sprintf("kiss-of-death: %s (%s)", code, meaning))
		}
		return fail(fmt.Sprintf("kiss-of-death: %s", code))
	}
	if reply.leap == ntpLeapAlarm {
		return fail("unsynchronised: leap indicator 3 (alarm)")
	}
	if reply.stratum >= ntpStratumUnsy {
		return fail(fmt.Sprintf("unsynchronised: stratum %d", reply.stratum))
	}
	if reply.transmit == 0 {
		return fail("invalid reply: zero transmit timestamp")
	}

	// Timestamp differences as signed 32.32 fixed point: the subtraction
	// wraps modulo 2^64, so the result is right across an NTP era
	// boundary (2036) as long as the clocks are within 68 years.
	d1 := int64(reply.receive - t1)  // T2 - T1
	d2 := int64(reply.transmit - t4) // T3 - T4
	offset := d1/2 + d2/2
	delay := int64(t4-t1) - int64(reply.transmit-reply.receive)
	if delay < 0 {
		delay = 0
	}
	offsetMs, delayMs := ntpFixedToMs(offset), ntpFixedToMs(delay)
	metrics.OffsetMs, metrics.DelayMs = &offsetMs, &delayMs

	if config.MaxStratum != nil && reply.stratum > *config.MaxStratum {
		return fail(fmt.Sprintf("stratum: %d > %d", reply.stratum, *config.MaxStratum))
	}
	if config.MaxOffsetMs != nil && math.Abs(offsetMs) > float64(*config.MaxOffsetMs) {
		return fail(fmt.Sprintf("offset: %+.1fms exceeds %dms", offsetMs, *config.MaxOffsetMs))
	}
	metricsJSON, _ := json.Marshal(ntpMetricsEnvelope{NTP: &metrics})
	return CheckResult{Status: "success", LatencyMs: &latencyMs, MetricsData: metricsJSON}
}

// ntpNoReplyMessage names why no valid reply was read, and how many
// datagrams were turned away while waiting.
func ntpNoReplyMessage(err error, timeoutSeconds, ignored int) string {
	var msg string
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		msg = fmt.Sprintf("no reply: nothing received within %ds", timeoutSeconds)
		if ignored > 0 {
			msg = fmt.Sprintf("no reply: no valid answer within %ds", timeoutSeconds)
		}
	case errors.Is(err, syscall.ECONNREFUSED):
		msg = "no reply: port unreachable (ICMP)"
	default:
		msg = fmt.Sprintf("no reply: %v", err)
	}
	if ignored > 0 {
		msg += fmt.Sprintf(" (ignored %d datagram(s) that were not a server reply to this request: short, wrong mode, or origin timestamp not echoed)", ignored)
	}
	return msg
}

// toNTPTime is t as a 64-bit NTP timestamp (32.32 fixed point seconds since
// 1900). The seconds wrap at the 2036 era boundary, which the signed
// differences in judge absorb.
func toNTPTime(t time.Time) uint64 {
	secs := uint64(t.Unix() + ntpEpochOffset)
	frac := (uint64(t.Nanosecond()) << 32) / uint64(time.Second)
	return secs<<32 | frac
}

// ntpFixedToMs converts a signed 32.32 fixed-point duration to milliseconds,
// rounded to the microsecond.
func ntpFixedToMs(v int64) float64 {
	ms := float64(v) / (1 << 32) * 1000
	return math.Round(ms*1000) / 1000
}

// ntpReferenceID renders the reference ID: ASCII at stratum 0 (kiss code)
// and 1 (source, e.g. GPS), a dotted quad above.
func ntpReferenceID(stratum int, id [4]byte) string {
	if stratum <= 1 {
		return models.EscapeBytes([]byte(strings.TrimRight(string(id[:]), "\x00")))
	}
	return net.IP(id[:]).String()
}
