package worker

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"

	"github.com/yassinebenameur/probara/shared/models"
	"github.com/yassinebenameur/probara/shared/tlscert"
)

// MSSQLChecker implements Checker for Microsoft SQL Server monitors: connect,
// log in, optionally run an assertion query, and measure latency.
type MSSQLChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewMSSQLChecker creates a new SQL Server checker.
func NewMSSQLChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *MSSQLChecker {
	return &MSSQLChecker{blockPrivateIPs: blockPrivateIPs, allowedCIDRs: allowedCIDRs}
}

// mssqlMetrics is dbMetrics plus the server certificate of an encrypted
// connection (shared/tlscert owns where readers find it: mssql.tls).
type mssqlMetrics struct {
	dbMetrics
	TLS *tlscert.Info `json:"tls,omitempty"`
}

// mssqlGuardDialer hands every connection the driver makes to the dial
// guard: the TCP connection to the server (and to a failover partner or a
// routed replica), and the SQL Server Browser query (UDP 1434) a named
// instance needs. It is a HostDialer, so the driver passes host names through
// instead of resolving them itself, and the guard resolves and vets them.
type mssqlGuardDialer struct {
	guard *dialGuard
	host  string
}

func (d *mssqlGuardDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return d.guard.DialContext(ctx, network, addr)
}

// HostName marks the dialer as a mssql.HostDialer.
func (d *mssqlGuardDialer) HostName() string { return d.host }

// mssqlTLSCapture records the certificate an encrypted connection presented.
// The driver runs the handshake itself; VerifyConnection is the hook it
// leaves (it also runs under TrustServerCertificate).
type mssqlTLSCapture struct {
	mu   sync.Mutex
	info *tlscert.Info
}

func (c *mssqlTLSCapture) hook(cfg *tls.Config) {
	previous := cfg.VerifyConnection
	cfg.VerifyConnection = func(state tls.ConnectionState) error {
		if previous != nil {
			if err := previous(state); err != nil {
				return err
			}
		}
		serverName := state.ServerName
		if serverName == "" {
			serverName = cfg.ServerName
		}
		info := tlscert.FromConnectionState(state, serverName, time.Now())
		c.mu.Lock()
		c.info = info
		c.mu.Unlock()
		return nil
	}
}

func (c *mssqlTLSCapture) get() *tlscert.Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info
}

// Check performs a SQL Server check.
func (c *MSSQLChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.MSSQLMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		return dbErrorResult("config", fmt.Errorf("failed to unmarshal mssql config: %w", err), nil)
	}

	timeout := time.Duration(timeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cfg, err := buildMSSQLConfig(&config)
	if err != nil {
		return dbErrorResult("config", err, nil)
	}
	cfg.DialTimeout = timeout

	var capture *mssqlTLSCapture
	if mssqlRecordsTLS(cfg) {
		capture = &mssqlTLSCapture{}
		capture.hook(cfg.TLSConfig)
	}

	connector := newMSSQLConnector(cfg, newDialGuard(c.blockPrivateIPs, c.allowedCIDRs, timeout))
	db := sql.OpenDB(connector)
	defer db.Close()
	db.SetMaxOpenConns(1)

	startTime := time.Now()
	if err := db.PingContext(ctx); err != nil {
		latencyMs := time.Since(startTime).Milliseconds()
		return dbErrorResult(classifyMSSQLError(err), err, &latencyMs)
	}

	metrics := &mssqlMetrics{}
	if capture != nil {
		metrics.TLS = capture.get()
	}
	// Version is best-effort enrichment; a locked-down monitoring login
	// still gets a working ping monitor.
	var version sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT CAST(SERVERPROPERTY('ProductVersion') AS nvarchar(128))").Scan(&version); err == nil {
		metrics.ServerVersion = version.String
	}

	if config.Query != nil && strings.TrimSpace(*config.Query) != "" {
		rows, err := db.QueryContext(ctx, *config.Query)
		if err != nil {
			latencyMs := time.Since(startTime).Milliseconds()
			return dbErrorResult("query", err, &latencyMs)
		}
		rowCount := 0
		firstValue := ""
		for rows.Next() {
			if rowCount == 0 {
				if cols, err := rows.Columns(); err == nil && len(cols) > 0 {
					var raw any
					dest := make([]any, len(cols))
					dest[0] = &raw
					for i := 1; i < len(dest); i++ {
						dest[i] = new(any)
					}
					if err := rows.Scan(dest...); err == nil {
						firstValue = mssqlValueString(raw)
					}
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
			return dbFailureResultEnvelope("mssql", latencyMs, metrics, "query: returned 0 rows")
		}
		if config.QueryValueOp != "" {
			ok, err := evaluateValueAssertion(config.QueryValueOp, firstValue, config.QueryValue)
			if err != nil {
				return dbErrorResult("query_value", err, &latencyMs)
			}
			if !ok {
				return dbFailureResultEnvelope("mssql", latencyMs, metrics,
					fmt.Sprintf("query_value: %q %s %q failed", firstValue, config.QueryValueOp, config.QueryValue))
			}
		}
	}

	latencyMs := time.Since(startTime).Milliseconds()
	return dbLatencyResultEnvelope("mssql", latencyMs, config.MaxLatencyMs, config.WarnLatencyMs, &metrics.dbMetrics, metrics)
}

// mssqlRecordsTLS reports whether the check records the server certificate:
// only when the operator asked for an encrypted connection. Without one,
// SQL Server still wraps the login packet in TLS, typically with the
// server's self-signed certificate, which is not one anyone monitors.
func mssqlRecordsTLS(cfg msdsn.Config) bool {
	return cfg.TLSConfig != nil && (cfg.Encryption == msdsn.EncryptionRequired || cfg.Encryption == msdsn.EncryptionStrict)
}

// newMSSQLConnector builds the driver connector with every dial going
// through guard.
func newMSSQLConnector(cfg msdsn.Config, guard *dialGuard) *mssql.Connector {
	connector := mssql.NewConnectorConfig(cfg)
	connector.Dialer = &mssqlGuardDialer{guard: guard, host: cfg.Host}
	return connector
}

// errMSSQLConnectionStringUnparsable is the only parse failure a check
// reports for a connection string: the driver's own message can quote
// values, credentials and paths from it.
var errMSSQLConnectionStringUnparsable = errors.New("invalid connection_string: connection string could not be parsed")

// buildMSSQLConfig assembles the driver config from either a connection
// string (sqlserver:// URI, ADO or odbc: string) or the discrete fields, then
// layers tls_skip_verify and the pasted CA on top.
func buildMSSQLConfig(config *models.MSSQLMonitorConfig) (msdsn.Config, error) {
	// Before any parsing: the driver reads certificate files named in a
	// connection string while it parses it. Validate scans every syntax the
	// driver could read the string as, with no stored-secret exemption: the
	// worker always holds the decrypted value.
	if err := config.Validate(); err != nil {
		return msdsn.Config{}, err
	}

	cs := strings.TrimSpace(config.ConnectionString)
	usingConnString := cs != ""
	if !usingConnString {
		cs = mssqlURLFromFields(config)
	}
	cfg, err := msdsn.Parse(cs)
	if err != nil {
		if usingConnString {
			return msdsn.Config{}, errMSSQLConnectionStringUnparsable
		}
		return msdsn.Config{}, errors.New("host, username or database could not be used in a connection")
	}
	// The driver's own reading backs up the scan in Validate: plain TCP
	// only (never the dedicated admin connection), and no password change.
	if len(cfg.Protocols) != 1 || cfg.Protocols[0] != "tcp" || cfg.BrowserMessage == msdsn.BrowserDAC {
		return msdsn.Config{}, errors.New("only plain tcp connections are supported (no dedicated admin connection, named pipes or shared memory)")
	}
	if cfg.ChangePassword != "" {
		return msdsn.Config{}, errors.New(`connection_string parameter "change password" changes the login's password; a monitor only logs in`)
	}

	if usingConnString && config.TLSEnabled != nil && *config.TLSEnabled {
		if err := requireMSSQLEncryption(&cfg); err != nil {
			return msdsn.Config{}, err
		}
	}

	skipVerify := config.TLSSkipVerify != nil && *config.TLSSkipVerify
	hasCA := pemValue(config.TLSCAPem) != ""
	if cfg.TLSConfig == nil {
		// encrypt=disable: no TLS at all, so pasted CA material has
		// nothing to verify.
		if hasCA {
			return msdsn.Config{}, errors.New("tls_ca_pem needs an encrypted connection (the connection string disables encryption)")
		}
		return cfg, nil
	}
	// A CA only counts where the driver verifies the certificate: encrypt
	// required or strict, and no TrustServerCertificate. The driver's
	// default (no encrypt key) trusts anything.
	if hasCA && (!mssqlRecordsTLS(cfg) || cfg.TLSConfig.InsecureSkipVerify || skipVerify) {
		return msdsn.Config{}, errors.New("tls_ca_pem requires an encrypted, verified connection: set encrypt=true (or strict) and leave TrustServerCertificate and tls_skip_verify off")
	}
	patched, err := applyDBTLSMaterial(cfg.TLSConfig, config.DBTLSConfig, cfg.TLSConfig.ServerName)
	if err != nil {
		return msdsn.Config{}, err
	}
	if skipVerify {
		patched.InsecureSkipVerify = true
		cfg.TrustServerCertificate = true
	}
	cfg.TLSConfig = patched
	return cfg, nil
}

// requireMSSQLEncryption applies tls_enabled to a parsed connection string:
// without an encrypt parameter the connection becomes what encrypt=true gives
// (TrustServerCertificate, when the string sets it, stands; its default is
// then to verify). The driver's reading of the parameters decides, behind the
// scan in Validate.
func requireMSSQLEncryption(cfg *msdsn.Config) error {
	if _, named := cfg.Parameters[msdsn.Encrypt]; named {
		if !mssqlRecordsTLS(*cfg) {
			return models.ErrMSSQLTLSContradiction
		}
		return nil
	}
	cfg.Encryption = msdsn.EncryptionRequired
	if _, named := cfg.Parameters[msdsn.TrustServerCertificate]; !named {
		cfg.TrustServerCertificate = false
		cfg.TLSConfig.InsecureSkipVerify = false
	}
	return nil
}

// mssqlURLFromFields renders the discrete fields as a sqlserver:// URL for
// msdsn.Parse, which fills in every driver default. tls_enabled asks for an
// encrypted, verified connection (encrypt=true); without it the driver's
// default applies: only the login is encrypted, and the server certificate
// is not verified, as for any SQL Server client.
func mssqlURLFromFields(config *models.MSSQLMonitorConfig) string {
	port := config.Port
	if port == 0 {
		port = models.MSSQLDefaultPort
	}
	u := &url.URL{
		Scheme: "sqlserver",
		Host:   net.JoinHostPort(strings.TrimSpace(config.Host), strconv.Itoa(port)),
	}
	if config.Password != "" {
		u.User = url.UserPassword(config.Username, config.Password)
	} else {
		u.User = url.User(config.Username)
	}
	query := url.Values{}
	if db := strings.TrimSpace(config.Database); db != "" {
		query.Set("database", db)
	}
	if config.TLSEnabled != nil && *config.TLSEnabled {
		query.Set("encrypt", "true")
		trust := config.TLSSkipVerify != nil && *config.TLSSkipVerify
		query.Set("TrustServerCertificate", strconv.FormatBool(trust))
	}
	u.RawQuery = query.Encode()
	return u.String()
}

// classifyMSSQLError is classifyDBError with the two SQL Server messages it
// would misfile: a failed TLS handshake ("…unknown authority" reads as
// auth) and a refused login ("Login failed for user…").
func classifyMSSQLError(err error) string {
	errStr := strings.ToLower(err.Error())
	switch {
	case isSSRFBlocked(err):
		return "ssrf_blocked"
	case strings.Contains(errStr, "tls handshake"):
		return "tls"
	case strings.Contains(errStr, "login failed"), strings.Contains(errStr, "login error"):
		return "auth"
	default:
		return classifyDBError(err)
	}
}

// mssqlValueString stringifies a scanned column value: the driver returns
// typed values, with decimals and money as []byte text.
func mssqlValueString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(t)
	case time.Time:
		return t.Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(t)
	}
}
