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

// Migration 000127 strips tls_min_days_valid from the certificate-recording
// types without an expiry alert, keeps it (and every other key) elsewhere,
// and is idempotent; its down is a no-op.
func TestStripUnsupportedTLSThresholdMigration(t *testing.T) {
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

	migrateTo(126)
	tenant := testutil.InsertTenant(ctx, t, dbc, "tls-threshold-migration")
	monitor := func(typ, config string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if _, err := dbc.ExecContext(ctx, `INSERT INTO monitors (id, tenant_id, name, type, config, interval_seconds, timeout_seconds)
			VALUES ($1, $2, $3, $3, $4::jsonb, 60, 30)`, id, tenant, typ, config); err != nil {
			t.Fatalf("insert %s monitor: %v", typ, err)
		}
		return id
	}
	stripped := map[uuid.UUID]string{}
	for _, typ := range []string{"grpc", "websocket", "postgres", "mysql", "mongodb", "rabbitmq", "mssql", "redis"} {
		stripped[monitor(typ, `{"host":"db.example.com","tls_min_days_valid":14}`)] = `{"host": "db.example.com"}`
	}
	kept := map[uuid.UUID]string{}
	for _, typ := range []string{"http", "sip", "tcp", "smtp", "imap", "pop3"} {
		kept[monitor(typ, `{"host":"svc.example.com","tls_min_days_valid":14}`)] = `{"host": "svc.example.com", "tls_min_days_valid": 14}`
	}
	kept[monitor("mysql", `{"host":"db.example.com"}`)] = `{"host": "db.example.com"}`

	check := func(step string) {
		t.Helper()
		for want, set := range map[string]map[uuid.UUID]string{"stripped": stripped, "kept": kept} {
			for id, config := range set {
				var got string
				if err := dbc.QueryRowContext(ctx, `SELECT config::text FROM monitors WHERE id = $1`, id).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != config {
					t.Errorf("%s (%s): config = %s, want %s", step, want, got, config)
				}
			}
		}
	}
	migrateTo(127)
	check("up")
	migrateTo(126)
	check("down keeps the stripped configs")
	migrateTo(127)
	check("up again")
}
