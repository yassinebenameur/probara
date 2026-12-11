package worker

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAMQP serves just enough AMQP 0-9-1 for the checker's handshake:
// connection.start (PLAIN), tune, open-ok and close-ok. It records the raw
// bytes of every connection before any TLS and, separately, what it read
// after TLS, so a test can tell what crossed the wire in clear text.
type fakeAMQP struct {
	addr string

	mu    sync.Mutex
	raw   []*bytes.Buffer
	plain []*bytes.Buffer
}

func startFakeAMQP(t *testing.T, cert *tls.Certificate) *fakeAMQP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &fakeAMQP{addr: ln.Addr().String()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			raw, plain := &bytes.Buffer{}, &bytes.Buffer{}
			s.mu.Lock()
			s.raw = append(s.raw, raw)
			s.plain = append(s.plain, plain)
			s.mu.Unlock()
			var c net.Conn = &recordingConn{Conn: conn, mu: &s.mu, buf: raw}
			if cert != nil {
				c = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{*cert}})
			}
			go s.serve(&recordingConn{Conn: c, mu: &s.mu, buf: plain})
		}
	}()
	return s
}

func (s *fakeAMQP) port() int {
	_, p, _ := net.SplitHostPort(s.addr)
	n, _ := strconv.Atoi(p)
	return n
}

func (s *fakeAMQP) snapshot() (raw, plain [][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.raw {
		raw = append(raw, append([]byte(nil), s.raw[i].Bytes()...))
		plain = append(plain, append([]byte(nil), s.plain[i].Bytes()...))
	}
	return raw, plain
}

func amqpMethodFrame(class, method uint16, args []byte) []byte {
	payload := binary.BigEndian.AppendUint16(nil, class)
	payload = binary.BigEndian.AppendUint16(payload, method)
	payload = append(payload, args...)
	frame := []byte{1, 0, 0}
	frame = binary.BigEndian.AppendUint32(frame, uint32(len(payload)))
	frame = append(frame, payload...)
	return append(frame, 0xCE)
}

func amqpLongStr(s string) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(s))), s...)
}

// readAMQPMethod reads frames until a method frame and returns its class and
// method ids (heartbeats are skipped).
func readAMQPMethod(r io.Reader) (uint16, uint16, error) {
	for {
		head := make([]byte, 7)
		if _, err := io.ReadFull(r, head); err != nil {
			return 0, 0, err
		}
		size := binary.BigEndian.Uint32(head[3:])
		if size > 1<<20 {
			return 0, 0, fmt.Errorf("frame of %d bytes", size)
		}
		body := make([]byte, size+1)
		if _, err := io.ReadFull(r, body); err != nil {
			return 0, 0, err
		}
		if head[0] == 1 && size >= 4 {
			return binary.BigEndian.Uint16(body), binary.BigEndian.Uint16(body[2:]), nil
		}
	}
}

func (s *fakeAMQP) serve(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	header := make([]byte, 8)
	if _, err := io.ReadFull(c, header); err != nil || string(header[:4]) != "AMQP" {
		return
	}
	product := append([]byte{7}, "product"...)
	product = append(append(product, 'S'), amqpLongStr("RabbitMQ")...)
	start := []byte{0, 9}
	start = append(start, amqpLongStr(string(product))...) // server-properties table
	start = append(start, amqpLongStr("PLAIN")...)
	start = append(start, amqpLongStr("en_US")...)
	if _, err := c.Write(amqpMethodFrame(10, 10, start)); err != nil {
		return
	}
	if class, method, err := readAMQPMethod(c); err != nil || class != 10 || method != 11 { // start-ok
		return
	}
	tune := binary.BigEndian.AppendUint16(nil, 0)
	tune = binary.BigEndian.AppendUint32(tune, 131072)
	tune = binary.BigEndian.AppendUint16(tune, 0)
	if _, err := c.Write(amqpMethodFrame(10, 30, tune)); err != nil {
		return
	}
	for {
		class, method, err := readAMQPMethod(c)
		if err != nil {
			return
		}
		switch {
		case class == 10 && method == 40: // open
			if _, err := c.Write(amqpMethodFrame(10, 41, []byte{0})); err != nil {
				return
			}
		case class == 10 && method == 50: // close
			_, _ = c.Write(amqpMethodFrame(10, 51, nil))
			return
		}
	}
}

const rabbitTestPassword = "amqp-wire-check-7d2e"

// With pasted CA material (or tls_enabled) an amqp:// URL is dialled as
// amqps://: the first bytes are a ClientHello, PLAIN credentials travel only
// inside TLS, the certificate is verified against the URL's host (not a
// leftover host field) and recorded at rabbitmq.tls.
func TestRabbitMQChecker_TLSOptionsUpgradeAMQPURL(t *testing.T) {
	root := issueTCPTestCert(t, "AMQP Test Root", time.Now().Add(3650*24*time.Hour), nil, true)
	leaf := issueTCPTestCert(t, "localhost", time.Now().Add(60*24*time.Hour+time.Hour), root, false)
	cert := tls.Certificate{Certificate: [][]byte{leaf.der}, PrivateKey: leaf.key}

	for name, extra := range map[string]map[string]any{
		"ca material": {"tls_ca_pem": caPEM(root), "host": "stale.example.com"},
		"tls_enabled": {"tls_enabled": true, "tls_skip_verify": true},
	} {
		t.Run(name, func(t *testing.T) {
			srv := startFakeAMQP(t, &cert)
			fields := map[string]any{"connection_string": fmt.Sprintf("amqp://probe:%s@localhost:%d/", rabbitTestPassword, srv.port())}
			for k, v := range extra {
				fields[k] = v
			}
			raw, _ := json.Marshal(fields)
			res := NewRabbitMQChecker(false, nil).Check(context.Background(), raw, 5)
			if res.Status != "success" {
				t.Fatalf("status = %q (%s), want success", res.Status, errText(res.ErrorMessage))
			}
			wire, plain := srv.snapshot()
			if len(wire) != 1 || len(wire[0]) == 0 || wire[0][0] != 0x16 {
				t.Fatalf("connections %d, first bytes %q, want one TLS ClientHello (0x16)", len(wire), wire)
			}
			if bytes.Contains(wire[0], []byte(rabbitTestPassword)) {
				t.Fatal("the AMQP PLAIN credentials crossed the wire in clear text")
			}
			if !bytes.Contains(plain[0], []byte("\x00probe\x00"+rabbitTestPassword)) {
				t.Fatal("the server never received the PLAIN credentials: the clear-text assertion proves nothing")
			}
			info := recordedTLS(t, res.MetricsData, "rabbitmq")
			if info == nil || info.ServerName != "localhost" || info.Subject != "CN=localhost" {
				t.Fatalf("rabbitmq.tls = %+v", info)
			}
		})
	}
}

// A plain amqp:// URL without TLS options is unchanged: AMQP in the clear,
// no certificate.
func TestRabbitMQChecker_PlainAMQPUnchanged(t *testing.T) {
	srv := startFakeAMQP(t, nil)
	raw, _ := json.Marshal(map[string]any{"connection_string": fmt.Sprintf("amqp://probe:%s@127.0.0.1:%d/", rabbitTestPassword, srv.port())})
	res := NewRabbitMQChecker(false, nil).Check(context.Background(), raw, 5)
	if res.Status != "success" {
		t.Fatalf("status = %q (%s), want success", res.Status, errText(res.ErrorMessage))
	}
	wire, _ := srv.snapshot()
	if len(wire) != 1 || !bytes.HasPrefix(wire[0], []byte("AMQP")) {
		t.Fatalf("first bytes %q, want the AMQP protocol header", wire)
	}
	if strings.Contains(string(res.MetricsData), `"tls"`) || !strings.Contains(string(res.MetricsData), `"product":"RabbitMQ"`) {
		t.Fatalf("metrics = %s, want the product and no certificate", res.MetricsData)
	}
}

func TestAMQPSURL(t *testing.T) {
	for in, want := range map[string]string{
		"amqp://u:p@mq.example.com/vh":                  "amqps://u:p@mq.example.com:5671/vh",
		"amqp://u:p@mq.example.com:5672/vh?heartbeat=5": "amqps://u:p@mq.example.com:5672/vh?heartbeat=5",
		"amqp://u:p@[2001:db8::1]/":                     "amqps://u:p@[2001:db8::1]:5671/",
		"amqps://u:p@mq.example.com:6000/":              "amqps://u:p@mq.example.com:6000/",
		"AMQP://mq.example.com":                         "amqps://mq.example.com:5671",
	} {
		if got := amqpsURL(in); got != want {
			t.Errorf("amqpsURL(%q) = %q, want %q", in, got, want)
		}
	}
}
