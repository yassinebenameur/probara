package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// startUDPServer listens on loopback and answers every datagram with
// reply(request); a nil answer stays silent. It returns host and port.
func startUDPServer(t *testing.T, reply func([]byte) []byte) (string, int) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if out := reply(append([]byte(nil), buf[:n]...)); out != nil {
				_, _ = pc.WriteTo(out, addr)
			}
		}
	}()
	addr := pc.LocalAddr().(*net.UDPAddr)
	return addr.IP.String(), addr.Port
}

func runUDPCheck(t *testing.T, checker *UDPChecker, cfg map[string]any, timeoutSeconds int) (CheckResult, *udpMetrics) {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	res := checker.Check(context.Background(), raw, timeoutSeconds)
	var env udpMetricsEnvelope
	if len(res.MetricsData) > 0 {
		if err := json.Unmarshal(res.MetricsData, &env); err != nil {
			t.Fatalf("metrics: %v", err)
		}
	}
	return res, env.UDP
}

func TestUDPChecker_ReplyMatches(t *testing.T) {
	received := make(chan []byte, 1)
	host, port := startUDPServer(t, func(req []byte) []byte {
		received <- req
		return []byte("PONG\x00\xff ok\r\n")
	})
	res, m := runUDPCheck(t, NewUDPChecker(false, nil), map[string]any{
		"host": host, "port": port, "send": `PING\x00\r\n`, "expect": `\x00\xff`, "expect_regex": `^PONG`,
	}, 2)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success", res.Status, derefErr(res.ErrorMessage))
	}
	if got := <-received; !bytes.Equal(got, []byte("PING\x00\r\n")) {
		t.Fatalf("server received %q, want the decoded payload", got)
	}
	if res.LatencyMs == nil {
		t.Fatal("latency not recorded")
	}
	if m == nil || !m.Matched || m.ResponseBytes != 11 || m.ResponseExcerpt != `PONG\x00\xff ok\r\n` || m.Truncated {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestUDPChecker_SendHex(t *testing.T) {
	host, port := startUDPServer(t, func(req []byte) []byte {
		if bytes.Equal(req, []byte{0xde, 0xad}) {
			return []byte{0xbe, 0xef}
		}
		return []byte("wrong")
	})
	res, _ := runUDPCheck(t, NewUDPChecker(false, nil), map[string]any{
		"host": host, "port": port, "send_hex": "de ad", "expect": `\xbe\xef`,
	}, 2)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success", res.Status, derefErr(res.ErrorMessage))
	}
}

func TestUDPChecker_ReplyDoesNotMatch(t *testing.T) {
	host, port := startUDPServer(t, func([]byte) []byte { return []byte("ERROR busy") })
	res, m := runUDPCheck(t, NewUDPChecker(false, nil), map[string]any{
		"host": host, "port": port, "send": "hello", "expect": "OK", "expect_regex": `^\d+$`,
	}, 2)
	if res.Status != "failure" {
		t.Fatalf("status = %q, want failure", res.Status)
	}
	msg := derefErr(res.ErrorMessage)
	if !strings.HasPrefix(msg, "reply did not match:") || !strings.Contains(msg, `no "OK"`) || !strings.Contains(msg, `no match for /^\d+$/`) || !strings.Contains(msg, "in 10 bytes") {
		t.Fatalf("message = %q", msg)
	}
	if m == nil || m.Matched || m.ResponseBytes != 10 || m.ResponseExcerpt != "ERROR busy" {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestUDPChecker_NoReply(t *testing.T) {
	host, port := startUDPServer(t, func([]byte) []byte { return nil })
	res, m := runUDPCheck(t, NewUDPChecker(false, nil), map[string]any{
		"host": host, "port": port, "send": "hello", "expect": "OK",
	}, 1)
	if res.Status != "failure" {
		t.Fatalf("status = %q, want failure", res.Status)
	}
	if msg := derefErr(res.ErrorMessage); msg != "no reply: nothing received within 1s" {
		t.Fatalf("message = %q", msg)
	}
	if res.LatencyMs == nil || *res.LatencyMs < 900 {
		t.Fatalf("latency = %v, want about the timeout", res.LatencyMs)
	}
	if m == nil || m.Matched || m.ResponseBytes != 0 {
		t.Fatalf("metrics = %+v", m)
	}
}

// A closed port answers with ICMP port unreachable on loopback, which the
// connected socket reports at once: still "no reply", not a timeout.
func TestUDPChecker_PortUnreachable(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	pc.Close()
	res, _ := runUDPCheck(t, NewUDPChecker(false, nil), map[string]any{
		"host": "127.0.0.1", "port": port, "send": "hello", "expect": "OK",
	}, 1)
	t.Logf("message: %s", derefErr(res.ErrorMessage))
	if res.Status != "failure" || !strings.HasPrefix(derefErr(res.ErrorMessage), "no reply: ") {
		t.Fatalf("result = %q %q, want a no-reply failure", res.Status, derefErr(res.ErrorMessage))
	}
}

func TestUDPChecker_OversizedReplyTruncated(t *testing.T) {
	big := append(bytes.Repeat([]byte("a"), 600), []byte("TAIL")...)
	host, port := startUDPServer(t, func([]byte) []byte { return big })
	checker := NewUDPChecker(false, nil)

	// The expectation lies past read_limit_bytes: not seen.
	res, m := runUDPCheck(t, checker, map[string]any{
		"host": host, "port": port, "send": "x", "expect": "TAIL", "read_limit_bytes": 512,
	}, 2)
	if res.Status != "failure" || !strings.Contains(derefErr(res.ErrorMessage), "in first 512 of 604 bytes") {
		t.Fatalf("result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
	if m == nil || !m.Truncated || m.ResponseBytes != 604 {
		t.Fatalf("metrics = %+v", m)
	}
	// The excerpt is capped at 256 bytes and marks the cut.
	if want := strings.Repeat("a", 256) + "…"; m.ResponseExcerpt != want {
		t.Fatalf("excerpt = %q (%d bytes)", m.ResponseExcerpt, len(m.ResponseExcerpt))
	}

	// Within the limit it matches.
	res, m = runUDPCheck(t, checker, map[string]any{
		"host": host, "port": port, "send": "x", "expect_regex": "^a{512}", "read_limit_bytes": 512,
	}, 2)
	if res.Status != "success" || m == nil || !m.Truncated || !m.Matched {
		t.Fatalf("result = %q %q, metrics %+v", res.Status, derefErr(res.ErrorMessage), m)
	}
}

func TestUDPChecker_SSRFBlockedIsError(t *testing.T) {
	var hits atomic.Int32
	host, port := startUDPServer(t, func([]byte) []byte { hits.Add(1); return []byte("OK") })
	cfg := map[string]any{"host": host, "port": port, "send": "hello", "expect": "OK"}

	res, _ := runUDPCheck(t, NewUDPChecker(true, nil), cfg, 1)
	if res.Status != "error" || !strings.Contains(derefErr(res.ErrorMessage), "ssrf_blocked") {
		t.Fatalf("result = %q %q, want an ssrf_blocked error", res.Status, derefErr(res.ErrorMessage))
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("server saw %d datagrams through a blocking policy, want 0", n)
	}

	_, loopback, _ := net.ParseCIDR("127.0.0.0/8")
	res, _ = runUDPCheck(t, NewUDPChecker(true, []*net.IPNet{loopback}), cfg, 1)
	if res.Status != "success" {
		t.Fatalf("allow-listed result = %q %q, want success", res.Status, derefErr(res.ErrorMessage))
	}
}

func TestUDPChecker_InvalidConfigIsError(t *testing.T) {
	res, _ := runUDPCheck(t, NewUDPChecker(false, nil), map[string]any{"host": "a.example", "port": 1, "send": "x"}, 1)
	if res.Status != "error" || !strings.Contains(derefErr(res.ErrorMessage), "expect") {
		t.Fatalf("result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
}

// expect_regex reads the reply one byte per character, so \xHH in a
// pattern is that byte, also for bytes above 0x7f that are not UTF-8.
func TestUDPChecker_RegexMatchesHighBytes(t *testing.T) {
	host, port := startUDPServer(t, func([]byte) []byte { return []byte{0xff, 0xff, 0xff, 0xff, 'I', 0x11, 0xc3, 0xa9} })
	checker := NewUDPChecker(false, nil)
	for pattern, want := range map[string]string{
		`^\xff\xff\xff\xffI`: "success",
		`^\xff{4}I\x11`:      "success",
		`\xc3\xa9$`:          "success", // UTF-8 text written as its bytes
		`[\x80-\xff]{4}`:     "success",
		`^\xff\xfe`:          "failure",
		`^\xfe`:              "failure",
		`\xe9`:               "failure", // é is two bytes in the reply, not 0xe9
	} {
		res, m := runUDPCheck(t, checker, map[string]any{"host": host, "port": port, "send": "x", "expect_regex": pattern}, 2)
		if res.Status != want {
			t.Errorf("/%s/: status %q (%s), want %s", pattern, res.Status, derefErr(res.ErrorMessage), want)
		}
		if m == nil || m.Matched != (want == "success") {
			t.Errorf("/%s/: metrics %+v", pattern, m)
		}
	}
}

// A worker shutdown (the parent context cancelled) unblocks the read at
// once and reports an interrupted error, never a "no reply" failure.
func TestUDPChecker_CancelledIsInterrupted(t *testing.T) {
	host, port := startUDPServer(t, func([]byte) []byte { return nil })
	raw, _ := json.Marshal(map[string]any{"host": host, "port": port, "send": "x", "expect": "y"})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	res := NewUDPChecker(false, nil).Check(ctx, raw, 10)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("check took %v after cancellation, want it unblocked at once", elapsed)
	}
	if res.Status != "error" || !res.Interrupted || !strings.HasPrefix(derefErr(res.ErrorMessage), "check cancelled") {
		t.Fatalf("result = %q %q interrupted=%v", res.Status, derefErr(res.ErrorMessage), res.Interrupted)
	}
}
