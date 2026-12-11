package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yassinebenameur/probara/shared/models"
)

// udpMaxDatagram is the read buffer: the largest UDP payload, so the reply's
// real size is known even when only read_limit_bytes of it are matched.
const udpMaxDatagram = 65535

// udpExcerptBytes caps the reply bytes recorded in response_excerpt (before
// escaping).
const udpExcerptBytes = 256

// UDPChecker implements Checker for UDP request/reply monitors: it sends one
// datagram and succeeds when a reply arrives before the timeout and matches
// the expectation. It sends once and never retransmits, since a datagram can
// have effects on the target; a lost packet fails that check, and the
// confirmation threshold absorbs it. The socket is dialled through dialGuard,
// so the target is vetted by the worker's SSRF policy, and being connected
// it only accepts replies from that address.
type UDPChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewUDPChecker creates a UDP request/reply checker.
func NewUDPChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *UDPChecker {
	return &UDPChecker{blockPrivateIPs: blockPrivateIPs, allowedCIDRs: allowedCIDRs}
}

type udpMetricsEnvelope struct {
	UDP *udpMetrics `json:"udp,omitempty"`
}

// udpMetrics is metrics_data.udp, recorded once a datagram was sent.
type udpMetrics struct {
	// ResponseBytes is the size of the reply datagram, 0 when none came.
	ResponseBytes int `json:"response_bytes"`
	// ResponseExcerpt is the start of the reply (udpExcerptBytes at most),
	// escaped as models.EscapeBytes writes it, "…" marking a cut.
	ResponseExcerpt string `json:"response_excerpt,omitempty"`
	// Truncated reports a reply longer than read_limit_bytes: only its
	// first read_limit_bytes were matched.
	Truncated bool `json:"truncated,omitempty"`
	Matched   bool `json:"matched"`
}

// Check sends the payload and matches the reply.
func (c *UDPChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.UDPMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		errMsg := fmt.Sprintf("failed to unmarshal udp config: %v", err)
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	if err := config.Validate(); err != nil {
		errMsg := err.Error()
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	// Validate decoded all three, so these cannot fail.
	payload, _ := config.Payload()
	expect, _ := config.ExpectBytes()
	var expectRe *regexp.Regexp
	if config.ExpectRegex != "" {
		expectRe, _ = models.CompileUDPExpectRegex(config.ExpectRegex)
	}
	limit := config.EffectiveReadLimit()

	timeout := time.Duration(timeoutSeconds) * time.Second
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	address := net.JoinHostPort(strings.TrimSpace(config.Host), strconv.Itoa(config.Port))
	conn, err := newDialGuard(c.blockPrivateIPs, c.allowedCIDRs, timeout).DialContext(checkCtx, "udp", address)
	if err != nil {
		if ctx.Err() != nil {
			return udpInterrupted(ctx, nil)
		}
		return udpDialFailure(err)
	}
	defer conn.Close()
	defer udpArm(ctx, checkCtx, conn)()

	reply, latencyMs, err := udpExchange(conn, payload, udpMaxDatagram)
	if err != nil {
		if ctx.Err() != nil {
			return udpInterrupted(ctx, &latencyMs)
		}
		errMsg := udpNoReplyMessage(err, timeoutSeconds)
		metricsJSON, _ := json.Marshal(udpMetricsEnvelope{UDP: &udpMetrics{}})
		return CheckResult{Status: "failure", ErrorMessage: &errMsg, LatencyMs: &latencyMs, MetricsData: metricsJSON}
	}

	metrics := udpMetrics{ResponseBytes: len(reply), ResponseExcerpt: udpExcerpt(reply)}
	matched := reply
	if len(matched) > limit {
		matched = matched[:limit]
		metrics.Truncated = true
	}
	var mismatch []string
	if expect != nil && !bytes.Contains(matched, expect) {
		// The operator's own text, as typed (escapes and all).
		mismatch = append(mismatch, fmt.Sprintf(`no "%s"`, config.Expect))
	}
	if expectRe != nil && !expectRe.MatchString(models.Latin1View(matched)) {
		mismatch = append(mismatch, fmt.Sprintf("no match for /%s/", config.ExpectRegex))
	}
	metrics.Matched = len(mismatch) == 0
	metricsJSON, _ := json.Marshal(udpMetricsEnvelope{UDP: &metrics})
	if !metrics.Matched {
		scope := fmt.Sprintf("%d bytes", len(reply))
		if metrics.Truncated {
			scope = fmt.Sprintf("first %d of %d bytes", limit, len(reply))
		}
		errMsg := fmt.Sprintf("reply did not match: %s in %s", strings.Join(mismatch, ", "), scope)
		return CheckResult{Status: "failure", ErrorMessage: &errMsg, LatencyMs: &latencyMs, MetricsData: metricsJSON}
	}
	return CheckResult{Status: "success", LatencyMs: &latencyMs, MetricsData: metricsJSON}
}

// udpDialFailure is the result of a dial that never produced a socket: a
// refused destination is a checker-policy error, a name that does not
// resolve is a failure of the target.
func udpDialFailure(err error) CheckResult {
	if isSSRFBlocked(err) {
		errMsg := err.Error()
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	errMsg := fmt.Sprintf("%s: %v", tcpErrorReason(err), err)
	return CheckResult{Status: "failure", ErrorMessage: &errMsg}
}

// udpArm bounds conn's reads by checkCtx's deadline and makes a cancelled
// parent ctx (the worker shutting down) unblock a pending read at once,
// instead of holding the shutdown for the whole timeout. Call the returned
// stop when done.
func udpArm(ctx, checkCtx context.Context, conn net.Conn) (stop func()) {
	if deadline, ok := checkCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	unregister := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	return func() { unregister() }
}

// udpInterrupted is the result of a check the worker's own shutdown cut
// short: it says nothing about the target, so it is an error marked
// Interrupted, never a "no reply" failure.
func udpInterrupted(ctx context.Context, latencyMs *int64) CheckResult {
	errMsg := fmt.Sprintf("check cancelled: %v", ctx.Err())
	return CheckResult{Status: "error", ErrorMessage: &errMsg, LatencyMs: latencyMs, Interrupted: true}
}

// udpExchange writes payload on a connected UDP socket (armed by udpArm)
// and reads the first reply, up to bufSize bytes. latencyMs is the round
// trip, or the time waited when no reply came.
func udpExchange(conn net.Conn, payload []byte, bufSize int) (reply []byte, latencyMs int64, err error) {
	start := time.Now()
	if _, err := conn.Write(payload); err != nil {
		return nil, time.Since(start).Milliseconds(), err
	}
	buf := make([]byte, bufSize)
	n, err := conn.Read(buf)
	latencyMs = time.Since(start).Milliseconds()
	if err != nil {
		return nil, latencyMs, err
	}
	return buf[:n], latencyMs, nil
}

// udpNoReplyMessage names why no reply was read: the deadline passed, or the
// host answered with an ICMP port unreachable, which a connected socket
// reports as a refused read.
func udpNoReplyMessage(err error, timeoutSeconds int) string {
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		return fmt.Sprintf("no reply: nothing received within %ds", timeoutSeconds)
	case errors.Is(err, syscall.ECONNREFUSED):
		return "no reply: port unreachable (ICMP)"
	default:
		return fmt.Sprintf("no reply: %v", err)
	}
}

// udpExcerpt is the start of a reply for metrics, escaped.
func udpExcerpt(reply []byte) string {
	if len(reply) <= udpExcerptBytes {
		return models.EscapeBytes(reply)
	}
	return models.EscapeBytes(reply[:udpExcerptBytes]) + "…"
}
