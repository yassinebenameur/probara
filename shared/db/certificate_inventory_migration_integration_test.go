//go:build !unit

package db_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/google/uuid"

	"github.com/yassinebenameur/probara/shared/certinventory"
	"github.com/yassinebenameur/probara/shared/testutil"
)

// Migration 000125 (certificate and domain inventory) walks up, down and up
// again, and its backfill takes each TLS monitor's newest certificate of the
// last 24 hours (keyed as certinventory.DerivedFingerprint, since no worker
// recorded a fingerprint before it) and each domain monitor's newest
// registration snapshot.
func TestCertificateInventoryMigrationUpDownUp(t *testing.T) {
	ctx := context.Background()
	dbc, cleanup := testutil.SetupPostgresDB(ctx, t)
	defer cleanup()

	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(file), "migrations")
	driver, err := postgres.WithInstance(dbc.DB, &postgres.Config{})
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithDatabaseInstance("file://"+dir, "postgres", driver)
	if err != nil {
		t.Fatal(err)
	}
	// Not m.Close(): the driver would close dbc.DB, which cleanup owns.
	migrateTo := func(version uint) {
		t.Helper()
		if err := m.Migrate(version); err != nil && err != migrate.ErrNoChange {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	exec := func(q string, args ...interface{}) {
		t.Helper()
		if _, err := dbc.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exists := func(q string, args ...interface{}) bool {
		t.Helper()
		var ok bool
		if err := dbc.QueryRowContext(ctx, q, args...).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	hasSchema := func() bool {
		return exists(`SELECT to_regclass('public.monitor_certificates') IS NOT NULL AND to_regclass('public.monitor_domain_registrations') IS NOT NULL`)
	}

	migrateTo(124)
	tenant := testutil.InsertTenant(ctx, t, dbc, "inventory-migration")
	location := uuid.New()
	exec(`INSERT INTO locations (id, tenant_id, name, slug) VALUES ($1, $2, 'paris', 'paris')`, location, tenant)
	httpsMonitor := testutil.InsertHTTPMonitor(ctx, t, dbc, tenant, "https")
	plainTCP, domainMonitor := uuid.New(), uuid.New()
	exec(`INSERT INTO monitors (id, tenant_id, name, type, config, interval_seconds, timeout_seconds)
		VALUES ($1, $3, 'tcp', 'tcp', '{"host":"db.example.com","port":5432}'::jsonb, 60, 30),
		       ($2, $3, 'domain', 'domain', '{"domain":"example.com"}'::jsonb, 3600, 30)`, plainTCP, domainMonitor, tenant)
	result := func(monitor uuid.UUID, loc interface{}, age, source, metrics string) {
		t.Helper()
		exec(`INSERT INTO check_results (monitor_id, tenant_id, job_id, status, result_source, location_id, metrics_data, created_at, started_at)
			VALUES ($1, $2, gen_random_uuid(), 'success', $4, $3, $5::jsonb, NOW() - $6::interval, NOW() - $6::interval)`,
			monitor, tenant, loc, source, metrics, age)
	}
	// The newest certificate wins over an older one; a platform row and a
	// row past the 24-hour bound are not read.
	result(httpsMonitor, nil, "3 hours", "monitor", `{"http":{"tls":{"subject":"CN=old","issuer":"CN=CA","serial_number":"1","not_after":"2027-01-01T00:00:00Z"}}}`)
	result(httpsMonitor, location, "1 hour", "monitor", `{"http":{"tls":{"subject":"CN=svc","issuer":"CN=CA","serial_number":"2","dns_names":["svc.example.com"],"not_after":"2027-02-01T00:00:00Z","chain_not_after":"2026-12-31T00:00:00Z","chain_expiring_subject":"CN=CA R3"}}}`)
	result(httpsMonitor, nil, "1 minute", "platform", `{"http":{"tls":{"subject":"CN=platform","issuer":"CN=CA","serial_number":"3"}}}`)
	result(plainTCP, nil, "1 hour", "monitor", `{"tcp":{"tls":{"subject":"CN=never","issuer":"CN=CA","serial_number":"9"}}}`)
	result(domainMonitor, nil, "2 days", "monitor", `{"domain":{"domain":"example.com","expires_at":"2027-01-01T00:00:00Z"}}`)
	result(domainMonitor, nil, "1 hour", "monitor", `{"domain":{"domain":"example.com","registrar":"Example Registrar","registered":true,"expires_at":"2028-01-01T00:00:00Z","statuses":["ok"],"source":"rdap"}}`)

	migrateTo(125)
	if !hasSchema() {
		t.Fatal("schema missing after up")
	}
	var fingerprint, subject string
	var derived bool
	var locations []byte
	var chainNotAfter sql.NullTime
	if err := dbc.QueryRowContext(ctx, `SELECT fingerprint, fingerprint_derived, subject, chain_not_after, current_locations::text
		FROM monitor_certificates WHERE monitor_id = $1`, httpsMonitor).Scan(&fingerprint, &derived, &subject, &chainNotAfter, &locations); err != nil {
		t.Fatalf("backfilled certificate: %v", err)
	}
	if fingerprint != certinventory.DerivedFingerprint("CN=CA", "2") || !derived || subject != "CN=svc" || !chainNotAfter.Valid ||
		string(locations) != "{"+location.String()+"}" {
		t.Fatalf("backfill = %s %v %s %v %s; want the newest certificate keyed %s at %s",
			fingerprint, derived, subject, chainNotAfter, locations, certinventory.DerivedFingerprint("CN=CA", "2"), location)
	}
	if exists(`SELECT EXISTS (SELECT 1 FROM monitor_certificates WHERE monitor_id = $1)`, plainTCP) {
		t.Fatal("a monitor that does not use TLS was backfilled")
	}
	if !exists(`SELECT registrar = 'Example Registrar' AND expires_at = '2028-01-01T00:00:00Z' AND registered AND statuses = ARRAY['ok']
		FROM monitor_domain_registrations WHERE monitor_id = $1`, domainMonitor) {
		t.Fatal("the domain monitor's newest snapshot was not backfilled")
	}
	exec(`DELETE FROM monitors WHERE id = $1`, httpsMonitor)
	if exists(`SELECT EXISTS (SELECT 1 FROM monitor_certificates)`) {
		t.Fatal("certificates outlived their monitor")
	}

	migrateTo(124)
	if exists(`SELECT to_regclass('public.monitor_certificates') IS NOT NULL OR to_regclass('public.monitor_domain_registrations') IS NOT NULL`) {
		t.Fatal("inventory tables survived the down migration")
	}
	migrateTo(125)
	if !hasSchema() {
		t.Fatal("re-upgrade did not recreate the schema")
	}
}
