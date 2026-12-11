//go:build !unit

package db_test

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/google/uuid"

	"github.com/yassinebenameur/probara/shared/testutil"
)

// Migrations 000125 (the certificate and domain inventory tables) and 000126
// (the domain backfill) walk up, down and up again. 000125 fills nothing: a
// certificate appears with its monitor's next check. 000126 takes each domain
// monitor's newest registration snapshot and keeps a row the ingest already
// wrote.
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
	httpsMonitor := testutil.InsertHTTPMonitor(ctx, t, dbc, tenant, "https")
	domainMonitor, renewedDomain, staleDomain := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO monitors (id, tenant_id, name, type, config, interval_seconds, timeout_seconds)
		VALUES ($1, $4, 'domain', 'domain', '{"domain":"example.com"}'::jsonb, 3600, 30),
		       ($2, $4, 'renewed', 'domain', '{"domain":"example.org"}'::jsonb, 3600, 30),
		       ($3, $4, 'stale', 'domain', '{"domain":"example.net"}'::jsonb, 3600, 30)`, domainMonitor, renewedDomain, staleDomain, tenant)
	result := func(monitor uuid.UUID, age, source, metrics string) {
		t.Helper()
		exec(`INSERT INTO check_results (monitor_id, tenant_id, job_id, status, result_source, metrics_data, created_at, started_at)
			VALUES ($1, $2, gen_random_uuid(), 'success', $3, $4::jsonb, NOW() - $5::interval, NOW() - $5::interval)`,
			monitor, tenant, source, metrics, age)
	}
	result(httpsMonitor, "1 hour", "monitor", `{"http":{"tls":{"subject":"CN=svc","issuer":"CN=CA","serial_number":"2","not_after":"2027-02-01T00:00:00Z"}}}`)
	// The newest monitor snapshot wins; a platform row is never read.
	result(domainMonitor, "2 days", "monitor", `{"domain":{"domain":"example.com","expires_at":"2027-01-01T00:00:00Z"}}`)
	result(domainMonitor, "1 hour", "monitor", `{"domain":{"domain":"example.com","registrar":"Example Registrar","registered":true,"expires_at":"2028-01-01T00:00:00Z","statuses":["ok"],"source":"rdap"}}`)
	result(domainMonitor, "1 minute", "platform", `{"domain":{"domain":"example.com","expires_at":"2099-01-01T00:00:00Z"}}`)
	result(renewedDomain, "1 hour", "monitor", `{"domain":{"domain":"example.org","expires_at":"2027-01-01T00:00:00Z"}}`)
	// Past the raw retention: not looked for.
	result(staleDomain, "40 days", "monitor", `{"domain":{"domain":"example.net","expires_at":"2027-01-01T00:00:00Z"}}`)

	migrateTo(125)
	if !hasSchema() {
		t.Fatal("schema missing after 125")
	}
	if exists(`SELECT EXISTS (SELECT 1 FROM monitor_certificates) OR EXISTS (SELECT 1 FROM monitor_domain_registrations)`) {
		t.Fatal("000125 wrote rows; it must stay DDL only")
	}
	// The ingest wrote this one between 125 and 126: 126 keeps it.
	exec(`INSERT INTO monitor_domain_registrations (monitor_id, tenant_id, domain, expires_at) VALUES ($1, $2, 'example.org', '2029-01-01T00:00:00Z')`, renewedDomain, tenant)

	migrateTo(126)
	if !exists(`SELECT registrar = 'Example Registrar' AND expires_at = '2028-01-01T00:00:00Z' AND registered AND statuses = ARRAY['ok']
		FROM monitor_domain_registrations WHERE monitor_id = $1`, domainMonitor) {
		t.Fatal("the domain monitor's newest snapshot was not backfilled")
	}
	if !exists(`SELECT expires_at = '2029-01-01T00:00:00Z' FROM monitor_domain_registrations WHERE monitor_id = $1`, renewedDomain) {
		t.Fatal("the backfill overwrote a registration the ingest wrote")
	}
	if exists(`SELECT EXISTS (SELECT 1 FROM monitor_domain_registrations WHERE monitor_id = $1)`, staleDomain) {
		t.Fatal("a snapshot past the raw retention was backfilled")
	}
	if exists(`SELECT EXISTS (SELECT 1 FROM monitor_certificates)`) {
		t.Fatal("certificates were backfilled")
	}
	exec(`DELETE FROM monitors WHERE id = $1`, domainMonitor)
	if exists(`SELECT EXISTS (SELECT 1 FROM monitor_domain_registrations WHERE monitor_id = $1)`, domainMonitor) {
		t.Fatal("a registration outlived its monitor")
	}

	// 126 down keeps the rows; 125 down drops the tables.
	migrateTo(125)
	if !exists(`SELECT EXISTS (SELECT 1 FROM monitor_domain_registrations WHERE monitor_id = $1)`, renewedDomain) {
		t.Fatal("126 down deleted inventory rows")
	}
	migrateTo(124)
	if exists(`SELECT to_regclass('public.monitor_certificates') IS NOT NULL OR to_regclass('public.monitor_domain_registrations') IS NOT NULL`) {
		t.Fatal("inventory tables survived the down migration")
	}
	migrateTo(126)
	if !hasSchema() || !exists(`SELECT EXISTS (SELECT 1 FROM monitor_domain_registrations WHERE monitor_id = $1)`, renewedDomain) {
		t.Fatal("re-upgrade did not recreate the schema and backfill")
	}
}
