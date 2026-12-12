package worker

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gobwas/ws"
	"github.com/jackc/pgx/v5/pgproto3"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/yassinebenameur/probara/shared/tlscert"
)

// tlsPair runs one handshake between a server presenting cert and a client
// using clientCfg, and returns the client's handshake error.
func tlsPair(t *testing.T, cert tls.Certificate, clientCfg *tls.Config) error {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	go func() {
		_ = tls.Server(serverConn, &tls.Config{Certificates: []tls.Certificate{cert}}).Handshake()
	}()
	return tls.Client(clientConn, clientCfg).Handshake()
}

func leafFingerprint(t *testing.T, cert tls.Certificate) string {
	t.Helper()
	sum := sha256.Sum256(cert.Certificate[0])
	return hex.EncodeToString(sum[:])
}

// The hook records a completed handshake, under skip-verify too, and leaves
// the handshake's outcome to crypto/tls and to any VerifyConnection already
// set: a refused certificate is never captured and still refused.
func TestTLSCaptureHook(t *testing.T) {
	cert := newSelfSignedCert(t)

	t.Run("skip-verify handshake is captured", func(t *testing.T) {
		var c tlsCapture
		if err := tlsPair(t, cert, c.hook(&tls.Config{InsecureSkipVerify: true, ServerName: "db.example.com"})); err != nil {
			t.Fatalf("handshake: %v", err)
		}
		info := c.info("db.example.com")
		if info == nil || info.FingerprintSHA256 != leafFingerprint(t, cert) || info.ServerName != "db.example.com" {
			t.Fatalf("info = %+v", info)
		}
	})

	t.Run("verification failure is neither captured nor softened", func(t *testing.T) {
		var c tlsCapture
		err := tlsPair(t, cert, c.hook(&tls.Config{ServerName: "db.example.com"}))
		// Which check refuses it first differs by platform verifier (unknown
		// authority on macOS, name mismatch on Linux); either way crypto/tls
		// reports a verification failure.
		var refused *tls.CertificateVerificationError
		if !errors.As(err, &refused) {
			t.Fatalf("handshake error = %v, want the untrusted certificate refused", err)
		}
		if c.info("db.example.com") != nil {
			t.Fatal("a refused handshake was captured")
		}
	})

	t.Run("an existing VerifyConnection still decides", func(t *testing.T) {
		var c tlsCapture
		refuse := errors.New("pinned certificate mismatch")
		cfg := &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(tls.ConnectionState) error { return refuse }}
		if err := tlsPair(t, cert, c.hook(cfg)); err == nil || !strings.Contains(err.Error(), refuse.Error()) {
			t.Fatalf("handshake error = %v, want the existing VerifyConnection's", err)
		}
		if c.info("") != nil {
			t.Fatal("a refused handshake was captured")
		}
	})

	t.Run("nil config stays nil", func(t *testing.T) {
		var c tlsCapture
		if c.hook(nil) != nil || c.info("x") != nil {
			t.Fatal("no TLS must capture nothing")
		}
	})

	t.Run("the preferred host wins, else the first", func(t *testing.T) {
		other := newSelfSignedCert(t)
		var c tlsCapture
		for _, h := range []struct {
			cert tls.Certificate
			name string
		}{{other, "member-2.example.com"}, {cert, "seed.example.com"}} {
			cfg := c.hook(&tls.Config{InsecureSkipVerify: true, ServerName: h.name})
			if err := tlsPair(t, h.cert, cfg); err != nil {
				t.Fatal(err)
			}
		}
		if got := c.info("SEED.example.com"); got == nil || got.FingerprintSHA256 != leafFingerprint(t, cert) {
			t.Fatalf("preferred = %+v, want the seed's certificate", got)
		}
		if got := c.info("unknown.example.com"); got == nil || got.FingerprintSHA256 != leafFingerprint(t, other) {
			t.Fatalf("fallback = %+v, want the first handshake's certificate", got)
		}
	})
}

// recordedTLS is the certificate shared/tlscert reads from a result, and the
// envelope key it was found under.
func recordedTLS(t *testing.T, raw json.RawMessage, envelope string) *tlscert.Info {
	t.Helper()
	var doc map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("metrics %s: %v", raw, err)
	}
	if _, ok := doc[envelope]["tls"]; !ok {
		t.Fatalf("metrics %s carry no %s.tls", raw, envelope)
	}
	return tlscert.Extract(raw)
}

func TestGRPCChecker_RecordsTLSCertificate(t *testing.T) {
	host, port, cleanup := startGRPCHealthServerWithCert(t, healthpb.HealthCheckResponse_SERVING)
	defer cleanup()

	result := NewGRPCChecker(false, nil).Check(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"host":%q,"port":%d,"use_tls":true}`, host, port)), 5)
	if result.Status != "success" {
		t.Fatalf("result = %+v, want success", result)
	}
	info := recordedTLS(t, result.MetricsData, "grpc")
	if info == nil || info.FingerprintSHA256 == "" || info.ServerName != host || info.VerifiedChains == 0 {
		t.Fatalf("grpc.tls = %+v", info)
	}
}

func TestGRPCChecker_PlaintextRecordsNoCertificate(t *testing.T) {
	host, port, cleanup := startGRPCHealthServer(t, false, healthpb.HealthCheckResponse_SERVING)
	defer cleanup()
	result := NewGRPCChecker(false, nil).Check(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"host":%q,"port":%d,"use_tls":false}`, host, port)), 5)
	if result.Status != "success" || strings.Contains(string(result.MetricsData), `"tls"`) {
		t.Fatalf("result = %s %s, want success without tls", result.Status, result.MetricsData)
	}
}

// startGRPCHealthServerWithCert is startGRPCHealthServer over TLS with the
// server's self-signed certificate trusted through grpcRootCAs.
func startGRPCHealthServerWithCert(t *testing.T, status healthpb.HealthCheckResponse_ServingStatus) (string, int, func()) {
	t.Helper()
	host, port, cleanup := startGRPCHealthServer(t, true, status)
	// startGRPCHealthServer mints its own certificate; trust whatever the
	// server presents by fetching it once.
	conn, err := tls.Dial("tcp", net.JoinHostPort(host, fmt.Sprint(port)), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2"}})
	if err != nil {
		cleanup()
		t.Fatal(err)
	}
	leaf := conn.ConnectionState().PeerCertificates[0]
	_ = conn.Close()
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	prev := grpcRootCAs
	grpcRootCAs = pool
	return host, port, func() {
		grpcRootCAs = prev
		cleanup()
	}
}

func TestWebSocketChecker_RecordsTLSCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, _, err := ws.UpgradeHTTP(r, w)
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer srv.Close()
	url := "wss" + strings.TrimPrefix(srv.URL, "https")

	result := NewWebSocketChecker(false, nil).Check(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"url":%q,"tls_skip_verify":true}`, url)), 5)
	if result.Status != "success" {
		t.Fatalf("result = %+v, want success", result)
	}
	info := recordedTLS(t, result.MetricsData, "websocket")
	sum := sha256.Sum256(srv.Certificate().Raw)
	if info == nil || info.FingerprintSHA256 != hex.EncodeToString(sum[:]) || info.ServerName != "127.0.0.1" {
		t.Fatalf("websocket.tls = %+v", info)
	}
	if !strings.Contains(string(result.MetricsData), `"tls_version"`) {
		t.Fatalf("tls_version dropped: %s", result.MetricsData)
	}
}

func TestPostgresChecker_RecordsTLSCertificate(t *testing.T) {
	cert := newSelfSignedCert(t)
	addr := startFakePostgres(t, &cert)
	result := NewPostgresChecker(false, nil).Check(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"connection_string":"postgres://probe@%s/app?sslmode=require"}`, addr)), 5)
	if result.Status != "success" {
		t.Fatalf("result = %+v, want success", result)
	}
	info := recordedTLS(t, result.MetricsData, "postgres")
	if info == nil || info.FingerprintSHA256 != leafFingerprint(t, cert) {
		t.Fatalf("postgres.tls = %+v", info)
	}
}

func TestPostgresChecker_PlaintextRecordsNoCertificate(t *testing.T) {
	addr := startFakePostgres(t, nil)
	result := NewPostgresChecker(false, nil).Check(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"connection_string":"postgres://probe@%s/app?sslmode=disable"}`, addr)), 5)
	if result.Status != "success" || strings.Contains(string(result.MetricsData), `"tls"`) {
		t.Fatalf("result = %s %s, want success without tls", result.Status, result.MetricsData)
	}
}

// startFakePostgres serves just enough of the PostgreSQL protocol for the
// checker: an optional TLS upgrade (cert nil refuses SSLRequest), trust
// authentication, and empty answers to simple queries (pgx's ping).
func startFakePostgres(t *testing.T, cert *tls.Certificate) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakePostgres(conn, cert)
		}
	}()
	return ln.Addr().String()
}

func serveFakePostgres(raw net.Conn, cert *tls.Certificate) {
	defer raw.Close()
	be := pgproto3.NewBackend(raw, raw)
	msg, err := be.ReceiveStartupMessage()
	if err != nil {
		return
	}
	if _, ok := msg.(*pgproto3.SSLRequest); ok {
		if cert == nil {
			if _, err := raw.Write([]byte{'N'}); err != nil {
				return
			}
		} else {
			if _, err := raw.Write([]byte{'S'}); err != nil {
				return
			}
			tlsConn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{*cert}})
			defer tlsConn.Close()
			be = pgproto3.NewBackend(tlsConn, tlsConn)
		}
		if msg, err = be.ReceiveStartupMessage(); err != nil {
			return
		}
	}
	if _, ok := msg.(*pgproto3.StartupMessage); !ok {
		return
	}
	be.Send(&pgproto3.AuthenticationOk{})
	be.Send(&pgproto3.ParameterStatus{Name: "server_version", Value: "16.4"})
	be.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{0, 0, 0, 2}})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if be.Flush() != nil {
		return
	}
	for {
		msg, err := be.Receive()
		if err != nil {
			return
		}
		switch msg.(type) {
		case *pgproto3.Query:
			be.Send(&pgproto3.EmptyQueryResponse{})
			be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			if be.Flush() != nil {
				return
			}
		case *pgproto3.Terminate:
			return
		}
	}
}
