package worker

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/yassinebenameur/probara/shared/models"
)

// RedisChecker implements Checker for Redis monitors: connect, AUTH if
// configured, PING, and an optional latency assertion.
type RedisChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewRedisChecker creates a new Redis checker
func NewRedisChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *RedisChecker {
	return &RedisChecker{
		blockPrivateIPs: blockPrivateIPs,
		allowedCIDRs:    allowedCIDRs,
	}
}

// Check performs a Redis check
func (c *RedisChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.RedisMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		return dbErrorResult("config", fmt.Errorf("failed to unmarshal redis config: %w", err), nil)
	}

	timeout := time.Duration(timeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// UsesTLS is the one rule (shared/models): rediss://, tls_enabled or
	// pasted material means TLS in either mode, so a redis:// URL with TLS
	// options is dialled as rediss:// would be. serverName is the host the
	// operator named, the URL's in URL mode (a leftover host field next to a
	// URL must not become the verification name).
	useTLS := config.UsesTLS()
	var opts *redis.Options
	var serverName string
	if config.ConnectionString != "" {
		parsed, err := redis.ParseURL(config.ConnectionString)
		if err != nil {
			return dbErrorResult("config", fmt.Errorf("invalid connection_string: %w", err), nil)
		}
		opts = parsed
		serverName = hostOnly(opts.Addr)
		if useTLS && opts.TLSConfig == nil {
			// What ParseURL builds for rediss://.
			opts.TLSConfig = &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
		}
	} else {
		port := config.Port
		if port == 0 {
			port = 6379
		}
		opts = &redis.Options{
			Addr:     net.JoinHostPort(config.Host, strconv.Itoa(port)),
			Username: config.Username,
			Password: config.Password,
			DB:       config.DB,
		}
		serverName = config.Host
		if useTLS {
			opts.TLSConfig = &tls.Config{ServerName: serverName}
		}
	}

	tlsCfg, err := applyDBTLSMaterial(opts.TLSConfig, config.DBTLSConfig, serverName)
	if err != nil {
		return dbErrorResult("config", err, nil)
	}
	opts.TLSConfig = tlsCfg

	if config.TLSSkipVerify != nil && *config.TLSSkipVerify && opts.TLSConfig != nil {
		opts.TLSConfig.InsecureSkipVerify = true
	}
	var capture tlsCapture
	capture.hook(opts.TLSConfig)

	opts.DialTimeout = timeout
	opts.ReadTimeout = timeout
	opts.WriteTimeout = timeout
	opts.MaxRetries = -1 // single attempt; the scheduler owns retry cadence
	// One dial attempt too: go-redis retries a failed dial (5 by default) in
	// a goroutine detached from the check, which would keep handshaking
	// after the check returned.
	opts.DialerRetries = 1
	opts.Dialer = redisDialer(ctx, newDialGuard(c.blockPrivateIPs, c.allowedCIDRs, timeout), opts.TLSConfig,
		time.Now().Add(redisHandshakeBudget(timeout)))

	client := redis.NewClient(opts)
	defer client.Close()

	startTime := time.Now()
	err = client.Ping(ctx).Err()
	latencyMs := time.Since(startTime).Milliseconds()

	if err != nil {
		return dbErrorResult(classifyRedisError(err), err, &latencyMs)
	}

	// INFO is best-effort enrichment: role/version/clients/memory for the
	// detail panel and the optional role assertion. ACL users without INFO
	// permission still get a working PING monitor.
	metrics := &dbMetrics{}
	if opts.TLSConfig != nil {
		metrics.TLS = capture.info(opts.TLSConfig.ServerName)
	}
	info, infoErr := client.Info(ctx, "server", "replication", "clients", "memory").Result()
	if infoErr == nil {
		fields := parseRedisInfo(info)
		metrics.ServerVersion = fields["redis_version"]
		metrics.Role = fields["role"]
		if v, err := strconv.ParseInt(fields["connected_clients"], 10, 64); err == nil {
			metrics.ConnectedClients = &v
		}
		if v, err := strconv.ParseInt(fields["used_memory"], 10, 64); err == nil {
			metrics.UsedMemoryBytes = &v
		}
	}
	latencyMs = time.Since(startTime).Milliseconds()

	if config.ExpectedRole != "" {
		if infoErr != nil {
			return dbFailureResult("redis", latencyMs, metrics, fmt.Sprintf("role: expected %q but INFO failed: %v", config.ExpectedRole, infoErr))
		}
		// Redis 7 reports "master"/"slave"; accept the modern "replica" alias.
		observed := metrics.Role
		expected := config.ExpectedRole
		if expected == "replica" {
			expected = "slave"
		}
		if observed != expected {
			display := observed
			if display == "slave" {
				display = "replica"
			}
			return dbFailureResult("redis", latencyMs, metrics, fmt.Sprintf("role: %s (expected %s)", display, config.ExpectedRole))
		}
	}

	return dbLatencyResult("redis", latencyMs, config.MaxLatencyMs, config.WarnLatencyMs, metrics)
}

// redisDialer is the go-redis Dialer of a check: the SSRF-guarded TCP dial,
// then, when tlsCfg is set, the TLS handshake. go-redis applies
// Options.TLSConfig only in its default dialer (NewDialer), which a custom
// Dialer replaces, so without this step a TLS monitor would talk plaintext
// and send AUTH in the clear.
//
// go-redis dials on a context detached from the command, so the dial is tied
// back to checkCtx: nothing keeps dialing once the check has returned. The
// handshake ends at handshakeDeadline, before the check's own deadline: a
// plaintext Redis never answers a ClientHello (it waits for a newline), and
// the check should say so instead of reporting a bare timeout.
func redisDialer(checkCtx context.Context, guard *dialGuard, tlsCfg *tls.Config, handshakeDeadline time.Time) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(checkCtx, cancel)
		defer stop()

		conn, err := guard.DialContext(ctx, network, addr)
		if err != nil || tlsCfg == nil {
			return conn, err
		}
		hctx, hcancel := context.WithDeadline(ctx, handshakeDeadline)
		defer hcancel()
		tlsConn := tls.Client(conn, tlsCfg)
		if err := tlsConn.HandshakeContext(hctx); err != nil {
			_ = conn.Close()
			return nil, &redisTLSError{err: err, timedOut: errors.Is(hctx.Err(), context.DeadlineExceeded)}
		}
		return tlsConn, nil
	}
}

// redisHandshakeBudget is how long after the check starts the TLS handshake
// may run: min(timeout - 1s, 80% of timeout), at least half a second, so the
// handshake's own error reaches the result before the check's deadline.
func redisHandshakeBudget(timeout time.Duration) time.Duration {
	budget := min(timeout-time.Second, timeout*8/10)
	return max(budget, 500*time.Millisecond)
}

// redisTLSError is a failed TLS handshake. go-redis returns the dial error
// as is, so the checker can tell it from an AUTH failure: classifyDBError
// would file "certificate signed by unknown authority" under auth.
type redisTLSError struct {
	err      error
	timedOut bool
}

func (e *redisTLSError) Error() string {
	if e.timedOut {
		return "handshake timed out: the server did not answer the TLS handshake; is this a plaintext Redis port?"
	}
	return "tls handshake: " + e.err.Error()
}

func (e *redisTLSError) Unwrap() error { return e.err }

// classifyRedisError is classifyDBError with a failed TLS handshake filed
// under tls.
func classifyRedisError(err error) string {
	var tlsErr *redisTLSError
	if errors.As(err, &tlsErr) {
		return "tls"
	}
	return classifyDBError(err)
}

// parseRedisInfo extracts key:value lines from an INFO response.
func parseRedisInfo(info string) map[string]string {
	fields := make(map[string]string)
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if key, value, ok := strings.Cut(line, ":"); ok {
			fields[key] = value
		}
	}
	return fields
}
