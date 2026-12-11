package worker

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeNTPServer shapes the reply of the in-process NTP server.
type fakeNTPServer struct {
	leap, version, mode, stratum byte
	refID                        string
	skew                         time.Duration // server clock minus real time
	// origin overrides the echoed origin timestamp (a spoofed reply).
	origin uint64
	// before is sent ahead of the real reply (a stray datagram).
	before []byte
}

func (s fakeNTPServer) reply(req []byte) []byte {
	if len(req) < ntpPacketLen {
		return nil
	}
	recv := toNTPTime(time.Now().Add(s.skew))
	out := make([]byte, ntpPacketLen)
	out[0] = s.leap<<6 | s.version<<3 | s.mode
	out[1] = s.stratum
	copy(out[12:16], s.refID)
	origin := binary.BigEndian.Uint64(req[40:48])
	if s.origin != 0 {
		origin = s.origin
	}
	binary.BigEndian.PutUint64(out[24:], origin)
	binary.BigEndian.PutUint64(out[32:], recv)
	binary.BigEndian.PutUint64(out[40:], toNTPTime(time.Now().Add(s.skew)))
	return out
}

func goodNTPServer() fakeNTPServer {
	return fakeNTPServer{version: 4, mode: ntpModeServer, stratum: 2, refID: "\xc0\x00\x02\x01"}
}

// startNTPServer runs srv on loopback and returns its host and port.
func startNTPServer(t *testing.T, srv fakeNTPServer) (string, int) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 1024)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if srv.before != nil {
				_, _ = pc.WriteTo(srv.before, addr)
			}
			if out := srv.reply(buf[:n]); out != nil {
				_, _ = pc.WriteTo(out, addr)
			}
		}
	}()
	addr := pc.LocalAddr().(*net.UDPAddr)
	return addr.IP.String(), addr.Port
}

func runNTPCheck(t *testing.T, checker *NTPChecker, cfg map[string]any, timeoutSeconds int) (CheckResult, *ntpMetrics) {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	res := checker.Check(context.Background(), raw, timeoutSeconds)
	var env ntpMetricsEnvelope
	if len(res.MetricsData) > 0 {
		if err := json.Unmarshal(res.MetricsData, &env); err != nil {
			t.Fatalf("metrics: %v", err)
		}
	}
	return res, env.NTP
}

func TestNTPChecker_GoodReply(t *testing.T) {
	host, port := startNTPServer(t, goodNTPServer())
	res, m := runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{
		"host": host, "port": port, "max_offset_ms": 100, "max_stratum": 3,
	}, 2)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success", res.Status, derefErr(res.ErrorMessage))
	}
	if res.LatencyMs == nil {
		t.Fatal("latency not recorded")
	}
	if m == nil {
		t.Fatal("no metrics_data.ntp")
	}
	if math.Abs(m.OffsetMs) > 50 || m.DelayMs < 0 || m.DelayMs > 1000 {
		t.Fatalf("offset %v ms, delay %v ms: want about zero on loopback", m.OffsetMs, m.DelayMs)
	}
	if m.Stratum != 2 || m.ReferenceID != "192.0.2.1" || m.Leap != 0 || m.Version != 4 {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestNTPChecker_KissOfDeath(t *testing.T) {
	srv := goodNTPServer()
	srv.stratum, srv.refID = 0, "RATE"
	host, port := startNTPServer(t, srv)
	res, m := runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port}, 2)
	if res.Status != "failure" || derefErr(res.ErrorMessage) != "kiss-of-death: RATE (rate limited)" {
		t.Fatalf("result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
	if m == nil || m.Stratum != 0 || m.ReferenceID != "RATE" {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestNTPChecker_Unsynchronised(t *testing.T) {
	srv := goodNTPServer()
	srv.leap = ntpLeapAlarm
	host, port := startNTPServer(t, srv)
	res, m := runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port}, 2)
	if res.Status != "failure" || derefErr(res.ErrorMessage) != "unsynchronised: leap indicator 3 (alarm)" {
		t.Fatalf("result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
	if m == nil || m.Leap != 3 {
		t.Fatalf("metrics = %+v", m)
	}

	srv = goodNTPServer()
	srv.stratum = 16
	host, port = startNTPServer(t, srv)
	res, _ = runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port}, 2)
	if res.Status != "failure" || derefErr(res.ErrorMessage) != "unsynchronised: stratum 16" {
		t.Fatalf("stratum 16 result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
}

func TestNTPChecker_StratumTooHigh(t *testing.T) {
	srv := goodNTPServer()
	srv.stratum = 4
	host, port := startNTPServer(t, srv)
	res, m := runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port, "max_stratum": 3}, 2)
	if res.Status != "failure" || derefErr(res.ErrorMessage) != "stratum: 4 > 3" {
		t.Fatalf("result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
	if m == nil || m.Stratum != 4 {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestNTPChecker_OffsetTooLarge(t *testing.T) {
	for _, skew := range []time.Duration{5 * time.Second, -5 * time.Second} {
		srv := goodNTPServer()
		srv.skew = skew
		host, port := startNTPServer(t, srv)
		res, m := runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port, "max_offset_ms": 100}, 2)
		if res.Status != "failure" || !strings.HasPrefix(derefErr(res.ErrorMessage), "offset: ") || !strings.HasSuffix(derefErr(res.ErrorMessage), "exceeds 100ms") {
			t.Fatalf("skew %v: result = %q %q", skew, res.Status, derefErr(res.ErrorMessage))
		}
		want := float64(skew.Milliseconds())
		if m == nil || math.Abs(m.OffsetMs-want) > 50 {
			t.Fatalf("skew %v: metrics = %+v, want offset about %v", skew, m, want)
		}
	}
}

// A reply that does not echo the request's transmit timestamp is not an
// answer to it: ignored, and the check fails for want of a real one.
func TestNTPChecker_SpoofedOriginIgnored(t *testing.T) {
	srv := goodNTPServer()
	srv.origin = 0x0123456789abcdef
	host, port := startNTPServer(t, srv)
	res, m := runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port}, 1)
	if res.Status != "failure" || !strings.HasPrefix(derefErr(res.ErrorMessage), "no reply: no valid answer within 1s (ignored 1 datagram(s)") {
		t.Fatalf("result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
	if m != nil {
		t.Fatalf("metrics recorded from a spoofed reply: %+v", m)
	}
}

// A stray datagram before the real reply (wrong mode, short) is skipped.
func TestNTPChecker_StrayBeforeRealReply(t *testing.T) {
	srv := goodNTPServer()
	srv.before = []byte("junk")
	host, port := startNTPServer(t, srv)
	res, _ := runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port}, 2)
	if res.Status != "success" {
		t.Fatalf("result = %q %q, want success", res.Status, derefErr(res.ErrorMessage))
	}

	srv = goodNTPServer()
	srv.mode = ntpModeClient // a reflected request
	host, port = startNTPServer(t, srv)
	res, _ = runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port}, 1)
	if res.Status != "failure" || !strings.Contains(derefErr(res.ErrorMessage), "ignored 1 datagram(s)") {
		t.Fatalf("client-mode reply: result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
}

func TestNTPChecker_NoReply(t *testing.T) {
	host, port := startUDPServer(t, func([]byte) []byte { return nil })
	res, m := runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port}, 1)
	if res.Status != "failure" || derefErr(res.ErrorMessage) != "no reply: nothing received within 1s" {
		t.Fatalf("result = %q %q", res.Status, derefErr(res.ErrorMessage))
	}
	if m != nil {
		t.Fatalf("metrics = %+v, want none", m)
	}
}

func TestNTPChecker_SSRFBlockedIsError(t *testing.T) {
	var hits atomic.Int32
	host, port := startUDPServer(t, func([]byte) []byte { hits.Add(1); return nil })
	res, _ := runNTPCheck(t, NewNTPChecker(true, nil), map[string]any{"host": host, "port": port}, 1)
	if res.Status != "error" || !strings.Contains(derefErr(res.ErrorMessage), "ssrf_blocked") {
		t.Fatalf("result = %q %q, want an ssrf_blocked error", res.Status, derefErr(res.ErrorMessage))
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("server saw %d datagrams through a blocking policy, want 0", n)
	}
}

func TestNTPChecker_RequestShape(t *testing.T) {
	got := make(chan []byte, 1)
	host, port := startUDPServer(t, func(req []byte) []byte { got <- req; return nil })
	runNTPCheck(t, NewNTPChecker(false, nil), map[string]any{"host": host, "port": port}, 1)
	req := <-got
	if len(req) != ntpPacketLen || req[0] != 0x23 {
		t.Fatalf("request = %d bytes, first byte %#x; want 48 bytes, LI 0, VN 4, mode 3 (0x23)", len(req), req[0])
	}
	sent := binary.BigEndian.Uint64(req[40:48])
	now := toNTPTime(time.Now())
	if diff := int64(now - sent); diff < 0 || diff > int64(5)<<32 {
		t.Fatalf("transmit timestamp %#x is not the worker's clock (now %#x)", sent, now)
	}
}

func TestNTPTimeConversion(t *testing.T) {
	ts := time.Date(2026, 12, 11, 0, 0, 0, 500_000_000, time.UTC)
	v := toNTPTime(ts)
	if secs := v >> 32; secs != uint64(ts.Unix()+ntpEpochOffset) {
		t.Fatalf("seconds = %d", secs)
	}
	if frac := v & 0xffffffff; frac != 1<<31 {
		t.Fatalf("fraction = %#x, want half a second", frac)
	}
	// Past the 2036 era boundary the seconds wrap, and differences still
	// come out right.
	before := time.Date(2036, 2, 7, 6, 28, 15, 0, time.UTC)
	after := before.Add(2 * time.Second)
	if d := ntpFixedToMs(int64(toNTPTime(after) - toNTPTime(before))); d != 2000 {
		t.Fatalf("difference across the era boundary = %v ms, want 2000", d)
	}
	if got := ntpReferenceID(1, [4]byte{'G', 'P', 'S', 0}); got != "GPS" {
		t.Fatalf("stratum 1 reference = %q", got)
	}
}
