package worker

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"

	"github.com/yassinebenameur/probara/shared/models"
)

// MongoDBChecker implements Checker for MongoDB monitors: connect,
// authenticate if configured, and run a ping against the server.
type MongoDBChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewMongoDBChecker creates a new MongoDB checker
func NewMongoDBChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *MongoDBChecker {
	return &MongoDBChecker{
		blockPrivateIPs: blockPrivateIPs,
		allowedCIDRs:    allowedCIDRs,
	}
}

// Check performs a MongoDB check
func (c *MongoDBChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.MongoDBMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		return dbErrorResult("config", fmt.Errorf("failed to unmarshal mongodb config: %w", err), nil)
	}

	timeout := time.Duration(timeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	opts, err := buildMongoDBOptions(&config)
	if err != nil {
		return dbErrorResult("config", err, nil)
	}

	// The driver never exposes its connections, so the server certificate is
	// captured on the TLS config it clones per connection (tls_capture.go).
	// A replica set opens one per member: the seed host's is the one kept.
	var capture tlsCapture
	capture.hook(opts.TLSConfig)
	seedHost := config.Host
	if len(opts.Hosts) > 0 {
		seedHost = hostOnly(opts.Hosts[0])
	}

	opts.SetConnectTimeout(timeout)
	opts.SetServerSelectionTimeout(timeout)
	opts.SetTimeout(timeout)
	opts.SetRetryReads(false)
	opts.SetDialer(newDialGuard(c.blockPrivateIPs, c.allowedCIDRs, timeout))

	startTime := time.Now()
	client, err := mongo.Connect(opts)
	if err != nil {
		latencyMs := time.Since(startTime).Milliseconds()
		return dbErrorResult(classifyDBError(err), err, &latencyMs)
	}
	defer func() {
		disconnectCtx, disconnectCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer disconnectCancel()
		_ = client.Disconnect(disconnectCtx)
	}()

	err = client.Ping(ctx, readpref.Primary())
	if err != nil {
		latencyMs := time.Since(startTime).Milliseconds()
		return dbErrorResult(classifyDBError(err), err, &latencyMs)
	}

	// Best-effort enrichment for the detail panel: hello (role, set name) and
	// buildInfo (version) are cheap and need no special privileges; users
	// restricted from them still get a working ping monitor.
	metrics := &mongoMetrics{}
	metrics.TLS = capture.info(seedHost)
	var hello struct {
		IsWritablePrimary bool   `bson:"isWritablePrimary"`
		SetName           string `bson:"setName"`
	}
	if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err == nil {
		metrics.ReplicaSet = hello.SetName
		if hello.SetName != "" || config.ReplicaSet != "" {
			if hello.IsWritablePrimary {
				metrics.Role = "primary"
			} else {
				metrics.Role = "secondary"
			}
		}
	}
	var buildInfo struct {
		Version string `bson:"version"`
	}
	if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "buildInfo", Value: 1}}).Decode(&buildInfo); err == nil {
		metrics.ServerVersion = buildInfo.Version
	}
	// Latency is the connect+ping round trip, captured before any cluster
	// command runs — enabling cluster checks must not trip latency thresholds.
	latencyMs := time.Since(startTime).Milliseconds()

	// Optional cluster checks (clusterMonitor role). A failed command becomes
	// an `unavailable` annotation, never a DOWN — unless a configured hard
	// assertion depends on it (mongoFinishResult fails closed then).
	if config.CollectConnections || config.CollectCache || config.CollectMemory || config.CollectNetwork || config.CollectCPU {
		var status mongoServerStatusDoc
		if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "serverStatus", Value: 1}}).Decode(&status); err != nil {
			metrics.Unavailable = append(metrics.Unavailable, mongoCmdUnavailable("server_status", err))
		} else {
			applyMongoServerStatus(metrics, status, config)
		}
	}
	if config.CollectReplication {
		var replStatus mongoReplSetStatusDoc
		if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "replSetGetStatus", Value: 1}}).Decode(&replStatus); err != nil {
			metrics.Unavailable = append(metrics.Unavailable, mongoCmdUnavailable("repl_set_status", err))
		} else {
			metrics.Replication = buildMongoReplicationMetrics(replStatus)
		}
	}

	return mongoFinishResult(config, metrics, latencyMs)
}

// buildMongoDBOptions assembles the driver options, TLS included, from either
// a connection string or the discrete fields. TLS asked for by the fields
// (config.RequestsTLS) applies to both. A connection string the driver cannot
// parse fails at connect time, with a message that never quotes it.
func buildMongoDBOptions(config *models.MongoDBMonitorConfig) (*options.ClientOptions, error) {
	if err := config.ValidateTLS(); err != nil {
		return nil, err
	}

	opts := options.Client()
	// The name verified in connection-string mode is left to the driver: each
	// member's own host, never a leftover host field.
	serverName := ""
	if config.ConnectionString != "" {
		opts.ApplyURI(config.ConnectionString)
	} else {
		port := config.Port
		if port == 0 {
			port = 27017
		}
		opts.SetHosts([]string{net.JoinHostPort(config.Host, strconv.Itoa(port))})
		if config.ReplicaSet != "" {
			// Replica-set mode: discover the topology from the seed host and
			// assert a reachable primary (the set can serve writes).
			opts.SetReplicaSet(config.ReplicaSet)
		} else {
			// Direct connection: probe the configured host, not whatever
			// topology it advertises.
			opts.SetDirect(true)
		}
		if config.Username != "" {
			authSource := config.AuthSource
			if authSource == "" {
				authSource = "admin"
			}
			opts.SetAuth(options.Credential{
				Username:   config.Username,
				Password:   config.Password,
				AuthSource: authSource,
			})
		}
		serverName = config.Host
	}

	// An SRV or tls=true string has a TLS config already, with its own
	// tlsInsecure applied.
	if config.RequestsTLS() && opts.TLSConfig == nil {
		opts.SetTLSConfig(&tls.Config{ServerName: serverName, InsecureSkipVerify: config.ConnectionStringSkipsVerify()})
	}
	tlsCfg, err := applyDBTLSMaterial(opts.TLSConfig, config.DBTLSConfig, serverName)
	if err != nil {
		return nil, err
	}
	if tlsCfg != nil {
		opts.SetTLSConfig(tlsCfg)
	}

	if config.TLSSkipVerify != nil && *config.TLSSkipVerify && opts.TLSConfig != nil {
		opts.TLSConfig.InsecureSkipVerify = true
	}
	return opts, nil
}
