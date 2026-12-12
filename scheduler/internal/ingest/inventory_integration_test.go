//go:build !unit

package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	promtestutil "github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/yassinebenameur/probara/shared/certinventory"
	"github.com/yassinebenameur/probara/shared/models"
	"github.com/yassinebenameur/probara/shared/testutil"
)

const inventoryCertMetrics = `{"http":{"tls":{"subject":"CN=svc","issuer":"CN=CA","serial_number":"5","fingerprint_sha256":"abcd","not_after":"2027-01-01T00:00:00Z"}}}`

// A monitor result's certificate reaches the inventory; a platform row (an
// expired job, which observed nothing) and a redelivered duplicate do not
// reach it at all.
func TestIngestRecordsCertificateInventory(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	defer cleanup()
	tenantID := testutil.InsertTenant(ctx, t, dbClient, "ingest-inventory")
	monitorID := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "API")

	i := newTestIngest(t, dbClient, nil)
	var calls int
	i.observeInventory = func(ctx context.Context, db certinventory.DB, obs certinventory.Observation) error {
		calls++
		return certinventory.Observe(ctx, db, obs)
	}

	platform := monitorMessage(tenantID, monitorID, string(models.ResultStatusError))
	platform.ResultSource = string(models.ResultSourcePlatform)
	platform.MetricsData = json.RawMessage(inventoryCertMetrics)
	if err := i.handleMessage(ctx, testMessage(mustMarshal(t, platform))); err != nil {
		t.Fatalf("handleMessage(platform): %v", err)
	}
	if calls != 0 {
		t.Fatalf("a platform result reached the inventory (%d calls)", calls)
	}

	m := monitorMessage(tenantID, monitorID, "success")
	m.MetricsData = json.RawMessage(inventoryCertMetrics)
	for range 2 { // the second delivery is a duplicate
		if err := i.handleMessage(ctx, testMessage(mustMarshal(t, m))); err != nil {
			t.Fatalf("handleMessage: %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("inventory calls = %d, want 1 (the duplicate is skipped)", calls)
	}
	var fingerprint string
	if err := dbClient.QueryRowContext(ctx, `SELECT fingerprint FROM monitor_certificates WHERE monitor_id = $1`, monitorID).Scan(&fingerprint); err != nil {
		t.Fatalf("inventory row: %v", err)
	}
	if fingerprint != "abcd" {
		t.Fatalf("fingerprint = %q", fingerprint)
	}
}

// An inventory write error is logged and counted; the result is persisted,
// the state advances and the message is acked as if nothing happened.
func TestIngestInventoryFailureDoesNotFailIngestion(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	defer cleanup()
	tenantID := testutil.InsertTenant(ctx, t, dbClient, "ingest-inventory-failure")
	monitorID := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "API")

	i := newTestIngest(t, dbClient, nil)
	i.observeInventory = func(context.Context, certinventory.DB, certinventory.Observation) error {
		return errors.New("inventory unavailable")
	}
	m := monitorMessage(tenantID, monitorID, "success")
	m.MetricsData = json.RawMessage(inventoryCertMetrics)
	if err := i.handleMessage(ctx, testMessage(mustMarshal(t, m))); err != nil {
		t.Fatalf("handleMessage = %v, want nil (an inventory failure must not NAK the result)", err)
	}
	var results int
	var state string
	if err := dbClient.QueryRowContext(ctx, `SELECT COUNT(*), (SELECT current_state FROM monitors WHERE id = $1)
		FROM check_results WHERE monitor_id = $1`, monitorID).Scan(&results, &state); err != nil {
		t.Fatal(err)
	}
	if results != 1 || state != "up" {
		t.Fatalf("results = %d, state = %s; want the result persisted and applied", results, state)
	}
	if got := promtestutil.ToFloat64(i.inventoryErrors); got != 1 {
		t.Fatalf("result_inventory_errors_total = %v, want 1", got)
	}
}

// The ingest passes the result's status: a later successful result without a
// certificate (TLS turned off) takes the certificate out of use, a failed
// one does not.
func TestIngestPlaintextSuccessClearsInventoryLocation(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	defer cleanup()
	tenantID := testutil.InsertTenant(ctx, t, dbClient, "ingest-inventory-clear")
	monitorID := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "API")
	i := newTestIngest(t, dbClient, nil)

	send := func(status, metrics string) {
		t.Helper()
		m := monitorMessage(tenantID, monitorID, status)
		if metrics != "" {
			m.MetricsData = json.RawMessage(metrics)
		}
		if err := i.handleMessage(ctx, testMessage(mustMarshal(t, m))); err != nil {
			t.Fatalf("handleMessage(%s): %v", status, err)
		}
	}
	pointers := func() int {
		t.Helper()
		var n int
		if err := dbClient.QueryRowContext(ctx, `SELECT cardinality(current_locations) FROM monitor_certificates WHERE monitor_id = $1`, monitorID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	send("success", inventoryCertMetrics)
	send("failure", "")
	if pointers() != 1 {
		t.Fatal("a failed result cleared the certificate's location")
	}
	send("success", `{"http":{"status_code":200}}`)
	if pointers() != 0 {
		t.Fatal("a successful result without a certificate left it in use")
	}
}
