package worker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"

	"github.com/yassinebenameur/probara/shared/models"
	"github.com/yassinebenameur/probara/shared/tlscert"
)

// grpcRootCAs is the trust store a TLS dial verifies against: nil (the
// system roots) in production. A test seam: gRPC monitors have no CA or
// skip-verify setting, so a test server's certificate is trusted here.
var grpcRootCAs *x509.CertPool

// GRPCChecker implements Checker for gRPC health monitors.
type GRPCChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewGRPCChecker creates a new gRPC checker.
func NewGRPCChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *GRPCChecker {
	return &GRPCChecker{
		blockPrivateIPs: blockPrivateIPs,
		allowedCIDRs:    allowedCIDRs,
	}
}

type grpcMetricsEnvelope struct {
	GRPC *grpcMetrics `json:"grpc,omitempty"`
}

type grpcMetrics struct {
	Target        string `json:"target,omitempty"`
	Host          string `json:"host,omitempty"`
	Port          int    `json:"port,omitempty"`
	Service       string `json:"service,omitempty"`
	UseTLS        bool   `json:"use_tls"`
	ServingStatus string `json:"serving_status,omitempty"`
	// TLS is the server certificate of a TLS connection (shared/tlscert owns
	// where readers find it: grpc.tls).
	TLS *tlscert.Info `json:"tls,omitempty"`
}

// Check performs a gRPC health check.
func (c *GRPCChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.GRPCMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		errMsg := fmt.Sprintf("failed to unmarshal grpc config: %v", err)
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}

	host := strings.TrimSpace(config.Host)
	if host == "" {
		errMsg := "host is required"
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}

	useTLS := true
	if config.UseTLS != nil {
		useTLS = *config.UseTLS
	}

	port := config.Port
	if port == 0 {
		if useTLS {
			port = 443
		} else {
			port = 80
		}
	}

	target := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	service := strings.TrimSpace(config.Service)

	timeout := time.Duration(timeoutSeconds) * time.Second
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// NewClient connects lazily; the blocking dial is what tells a failure to
	// connect from a failed RPC, with its own latency.
	//lint:ignore SA1019 the blocking dial is deliberate and supported throughout gRPC 1.x
	dialOptions := []grpc.DialOption{grpc.WithBlock()}
	if useTLS {
		tlsCfg := &tls.Config{RootCAs: grpcRootCAs}
		if host != "" {
			tlsCfg.ServerName = host
		}
		dialOptions = append(dialOptions, grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)))
	} else {
		dialOptions = append(dialOptions, grpc.WithTransportCredentials(insecure.NewCredentials()))
	}

	if c.blockPrivateIPs {
		dialer := c.safeDialContext(timeout)
		dialOptions = append(dialOptions, grpc.WithContextDialer(dialer))
	}

	startTime := time.Now()
	//lint:ignore SA1019 the blocking dial is deliberate, see dialOptions
	conn, err := grpc.DialContext(checkCtx, target, dialOptions...)
	latencyMs := time.Since(startTime).Milliseconds()
	if err != nil {
		errMsg := fmt.Sprintf("%s: %v", grpcErrorReason(err), err)
		return CheckResult{
			Status:       "error",
			ErrorMessage: &errMsg,
			LatencyMs:    &latencyMs,
		}
	}
	defer conn.Close()

	client := healthpb.NewHealthClient(conn)
	// The peer of the RPC carries the TLS handshake of its connection.
	var rpcPeer peer.Peer
	resp, err := client.Check(grpcOutgoingMetadata(checkCtx, config), &healthpb.HealthCheckRequest{Service: service}, grpc.Peer(&rpcPeer))
	latencyMs = time.Since(startTime).Milliseconds()
	if err != nil {
		errMsg := fmt.Sprintf("%s: %v", grpcErrorReason(err), err)
		return CheckResult{
			Status:       "error",
			ErrorMessage: &errMsg,
			LatencyMs:    &latencyMs,
		}
	}

	servingStatus := resp.GetStatus().String()
	metricsJSON, _ := json.Marshal(grpcMetricsEnvelope{GRPC: &grpcMetrics{
		Target:        target,
		Host:          host,
		Port:          port,
		Service:       service,
		UseTLS:        useTLS,
		ServingStatus: servingStatus,
		TLS:           grpcPeerCertificate(&rpcPeer, host),
	}})

	if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		errMsg := fmt.Sprintf("grpc health status: %s", servingStatus)
		return CheckResult{
			Status:       "failure",
			ErrorMessage: &errMsg,
			LatencyMs:    &latencyMs,
			MetricsData:  metricsJSON,
		}
	}

	return CheckResult{
		Status:      "success",
		LatencyMs:   &latencyMs,
		MetricsData: metricsJSON,
	}
}

// grpcPeerCertificate snapshots the certificate of a TLS peer; nil for a
// plaintext connection.
func grpcPeerCertificate(p *peer.Peer, host string) *tlscert.Info {
	if p == nil {
		return nil
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok {
		return nil
	}
	return certInfo(info.State, host)
}

// grpcOutgoingMetadata attaches the configured metadata to the health RPC.
// Secret metadata is applied after the plain map, so it wins a same-named key
// (validation refuses that pairing). Keys are lowercased, as gRPC requires.
func grpcOutgoingMetadata(ctx context.Context, config models.GRPCMonitorConfig) context.Context {
	if len(config.Metadata) == 0 && len(config.SecretMetadata) == 0 {
		return ctx
	}
	md := metadata.MD{}
	for _, values := range []map[string]string{config.Metadata, config.SecretMetadata} {
		for key, value := range values {
			md.Set(strings.ToLower(strings.TrimSpace(key)), value)
		}
	}
	return metadata.NewOutgoingContext(ctx, md)
}

func grpcErrorReason(err error) string {
	errStr := strings.ToLower(err.Error())
	switch {
	case strings.Contains(errStr, "timeout"), strings.Contains(errStr, "deadline"):
		return "timeout"
	case strings.Contains(errStr, "no such host"), strings.Contains(errStr, "dns"):
		return "dns"
	case strings.Contains(errStr, "connection refused"), strings.Contains(errStr, "connect"):
		return "connect"
	default:
		return "grpc"
	}
}

// safeDialContext adapts the shared SSRF dial guard to gRPC's dialer shape.
func (c *GRPCChecker) safeDialContext(timeout time.Duration) func(context.Context, string) (net.Conn, error) {
	guard := newDialGuard(c.blockPrivateIPs, c.allowedCIDRs, timeout)
	return func(ctx context.Context, address string) (net.Conn, error) {
		return guard.DialContext(ctx, "tcp", address)
	}
}
