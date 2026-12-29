package worker

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/yassinebenameur/probara/shared/models"
)

// PostgresChecker implements Checker for PostgreSQL monitors: connect,
// authenticate, optionally run an assertion query, and measure latency.
type PostgresChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewPostgresChecker creates a new PostgreSQL checker
func NewPostgresChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *PostgresChecker {
	return &PostgresChecker{
		blockPrivateIPs: blockPrivateIPs,
		allowedCIDRs:    allowedCIDRs,
	}
}

// Check performs a PostgreSQL check
func (c *PostgresChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.PostgresMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		return dbErrorResult("config", fmt.Errorf("failed to unmarshal postgres config: %w", err), nil)
	}

	timeout := time.Duration(timeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	connCfg, err := buildPostgresConfig(&config)
	if err != nil {
		return dbErrorResult("config", err, nil)
	}
	connCfg.ConnectTimeout = timeout
	connCfg.DialFunc = newDialGuard(c.blockPrivateIPs, c.allowedCIDRs, timeout).DialContext

	// Pasted TLS material (private CA, mTLS pair) is merged into every TLS
	// attempt pgx derived from sslmode — including fallback configs. With any
	// material buildPostgresConfig has left no plaintext attempt.
	if connCfg.TLSConfig != nil {
		patched, err := applyDBTLSMaterial(connCfg.TLSConfig, config.DBTLSConfig, connCfg.Host)
		if err != nil {
			return dbErrorResult("config", err, nil)
		}
		connCfg.TLSConfig = patched
	}
	for _, fallback := range connCfg.Fallbacks {
		if fallback == nil || fallback.TLSConfig == nil {
			continue
		}
		patched, err := applyDBTLSMaterial(fallback.TLSConfig, config.DBTLSConfig, fallback.Host)
		if err != nil {
			return dbErrorResult("config", err, nil)
		}
		fallback.TLSConfig = patched
	}

	startTime := time.Now()
	conn, err := pgx.ConnectConfig(ctx, connCfg)
	if err != nil {
		latencyMs := time.Since(startTime).Milliseconds()
		return dbErrorResult(classifyDBError(err), err, &latencyMs)
	}
	defer conn.Close(context.WithoutCancel(ctx))

	metrics := &dbMetrics{ServerVersion: conn.PgConn().ParameterStatus("server_version")}
	// pgx keeps the *tls.Conn it negotiated (sslmode prefer may have fallen
	// back to plaintext: then there is nothing to record).
	if tlsConn, ok := conn.PgConn().Conn().(*tls.Conn); ok {
		metrics.TLS = certInfo(tlsConn.ConnectionState(), conn.Config().Host)
	}

	if config.Query != nil && strings.TrimSpace(*config.Query) != "" {
		rows, err := conn.Query(ctx, *config.Query)
		if err != nil {
			latencyMs := time.Since(startTime).Milliseconds()
			return dbErrorResult("query", err, &latencyMs)
		}
		rowCount := 0
		firstValue := ""
		for rows.Next() {
			if rowCount == 0 {
				if values, err := rows.Values(); err == nil && len(values) > 0 {
					firstValue = fmt.Sprint(values[0])
				}
			}
			rowCount++
		}
		rows.Close()
		latencyMs := time.Since(startTime).Milliseconds()
		if err := rows.Err(); err != nil {
			return dbErrorResult("query", err, &latencyMs)
		}
		if rowCount == 0 {
			return dbFailureResult("postgres", latencyMs, metrics, "query: returned 0 rows")
		}
		if config.QueryValueOp != "" {
			ok, err := evaluateValueAssertion(config.QueryValueOp, firstValue, config.QueryValue)
			if err != nil {
				return dbErrorResult("query_value", err, &latencyMs)
			}
			if !ok {
				return dbFailureResult("postgres", latencyMs, metrics,
					fmt.Sprintf("query_value: %q %s %q failed", firstValue, config.QueryValueOp, config.QueryValue))
			}
		}
	} else if err := conn.Ping(ctx); err != nil {
		latencyMs := time.Since(startTime).Milliseconds()
		return dbErrorResult(classifyDBError(err), err, &latencyMs)
	}

	latencyMs := time.Since(startTime).Milliseconds()
	return dbLatencyResult("postgres", latencyMs, config.MaxLatencyMs, config.WarnLatencyMs, metrics)
}

// errPostgresConnectionStringUnparsable is the only parse failure a check
// reports for a connection string: pgx's own message quotes the string, with
// only its passwords masked, on a best-effort basis.
var errPostgresConnectionStringUnparsable = errors.New("invalid connection_string: connection string could not be parsed")

// buildPostgresConfig parses the connection string, or the discrete fields as
// a URI, and holds the result to config.EffectiveSSLMode. A connection string
// with no TLS field next to it is used exactly as pgx parsed it.
func buildPostgresConfig(config *models.PostgresMonitorConfig) (*pgx.ConnConfig, error) {
	sslMode, err := config.EffectiveSSLMode()
	if err != nil {
		return nil, err
	}
	if config.ConnectionString == "" {
		connCfg, err := pgx.ParseConfig(buildPostgresURI(config, sslMode))
		if err != nil {
			return nil, fmt.Errorf("invalid connection config: %w", err)
		}
		return connCfg, nil
	}
	connCfg, err := pgx.ParseConfig(config.ConnectionString)
	if err != nil {
		return nil, errPostgresConnectionStringUnparsable
	}
	if config.SSLMode != "" || config.HasMaterial() {
		if err := applyPostgresSSLMode(connCfg, sslMode); err != nil {
			return nil, err
		}
	}
	return connCfg, nil
}

// applyPostgresSSLMode raises the connection attempts pgx derived from a
// connection string (one or two per host) to mode. It works on those rather
// than on the string, so what pgx really read decides, and it only drops
// attempts or tightens them: a mode that requires TLS drops the plaintext
// ones, "disable" the TLS ones, and verify-full checks chain and host name.
// verify-ca is the string's own, set up by pgx already; an attempt where pgx
// did not gets the full check.
func applyPostgresSSLMode(connCfg *pgx.ConnConfig, mode string) error {
	attempts := append([]*pgconn.FallbackConfig{{Host: connCfg.Host, Port: connCfg.Port, TLSConfig: connCfg.TLSConfig}}, connCfg.Fallbacks...)
	kept := attempts[:0]
	for _, attempt := range attempts {
		switch {
		case models.PostgresSSLModeRequiresTLS(mode) && attempt.TLSConfig == nil,
			mode == "disable" && attempt.TLSConfig != nil:
			continue
		}
		unverified := attempt.TLSConfig != nil && attempt.TLSConfig.InsecureSkipVerify && attempt.TLSConfig.VerifyPeerCertificate == nil
		if mode == "verify-full" || mode == "verify-ca" && unverified {
			attempt.TLSConfig.InsecureSkipVerify = false
			attempt.TLSConfig.VerifyPeerCertificate = nil // pgx's verify-ca check, which ignores the name
			attempt.TLSConfig.ServerName = attempt.Host
		}
		kept = append(kept, attempt)
	}
	if len(kept) == 0 {
		return models.ErrPostgresTLSContradiction
	}
	connCfg.Host, connCfg.Port, connCfg.TLSConfig = kept[0].Host, kept[0].Port, kept[0].TLSConfig
	connCfg.Fallbacks = kept[1:]
	return nil
}

// buildPostgresURI assembles a postgres:// URI from discrete config fields.
// url.URL handles escaping, so credentials with special characters survive.
func buildPostgresURI(config *models.PostgresMonitorConfig, sslMode string) string {
	port := config.Port
	if port == 0 {
		port = 5432
	}
	database := config.Database
	if database == "" {
		database = "postgres"
	}
	// Default to "prefer": try TLS, fall back to plaintext.
	if sslMode == "" {
		sslMode = "prefer"
	}

	u := url.URL{
		Scheme:   "postgres",
		Host:     net.JoinHostPort(config.Host, strconv.Itoa(port)),
		Path:     "/" + database,
		RawQuery: url.Values{"sslmode": []string{sslMode}}.Encode(),
	}
	if config.Username != "" {
		if config.Password != "" {
			u.User = url.UserPassword(config.Username, config.Password)
		} else {
			u.User = url.User(config.Username)
		}
	}
	return u.String()
}
