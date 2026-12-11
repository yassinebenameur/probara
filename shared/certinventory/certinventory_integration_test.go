//go:build !unit

package certinventory

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	shareddb "github.com/yassinebenameur/probara/shared/db"
	"github.com/yassinebenameur/probara/shared/testutil"
)

type fixture struct {
	ctx    context.Context
	t      *testing.T
	db     *shareddb.Client
	tenant uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	db, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)
	return &fixture{ctx: ctx, t: t, db: db, tenant: testutil.InsertTenant(ctx, t, db, "")}
}

func (f *fixture) exec(q string, args ...interface{}) {
	f.t.Helper()
	if _, err := f.db.ExecContext(f.ctx, q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

func (f *fixture) location(name string) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	f.exec(`INSERT INTO locations (id, tenant_id, name, slug) VALUES ($1, $2, $3, $3)`, id, f.tenant, name)
	return id
}

func certJSON(fingerprint, serial, issuer string, notAfter time.Time) string {
	fp := ""
	if fingerprint != "" {
		fp = fmt.Sprintf(`,"fingerprint_sha256":%q`, fingerprint)
	}
	return fmt.Sprintf(`{"http":{"tls":{"subject":"CN=svc.example.com","issuer":%q,"serial_number":%q,"dns_names":["svc.example.com","www.example.com"],"not_before":"2026-01-01T00:00:00Z","not_after":%q,"server_name":"svc.example.com"%s}}}`,
		issuer, serial, notAfter.UTC().Format(time.RFC3339), fp)
}

func (f *fixture) observe(monitor uuid.UUID, location *uuid.UUID, metrics string) {
	f.t.Helper()
	if err := Observe(f.ctx, f.db, Observation{TenantID: f.tenant, MonitorID: monitor, LocationID: location, MetricsData: json.RawMessage(metrics)}); err != nil {
		f.t.Fatalf("Observe: %v", err)
	}
}

type certRow struct {
	fingerprint string
	derived     bool
	firstSeen   time.Time
	lastSeen    time.Time
	locations   []string
}

func (f *fixture) rows(monitor uuid.UUID) map[string]certRow {
	f.t.Helper()
	rows, err := f.db.QueryContext(f.ctx, `
		SELECT fingerprint, fingerprint_derived, first_seen_at, last_seen_at, current_locations
		FROM monitor_certificates WHERE monitor_id = $1`, monitor)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]certRow{}
	for rows.Next() {
		var r certRow
		if err := rows.Scan(&r.fingerprint, &r.derived, &r.firstSeen, &r.lastSeen, pq.Array(&r.locations)); err != nil {
			f.t.Fatal(err)
		}
		out[r.fingerprint] = r
	}
	return out
}

// backdate moves a monitor's rows into the past, as if seen long ago.
func (f *fixture) backdate(monitor uuid.UUID, by time.Duration) {
	f.exec(`UPDATE monitor_certificates SET first_seen_at = first_seen_at - make_interval(secs => $2),
		last_seen_at = last_seen_at - make_interval(secs => $2) WHERE monitor_id = $1`, monitor, by.Seconds())
}

func TestObserveCertificateLifecycle(t *testing.T) {
	f := newFixture(t)
	monitor := testutil.InsertHTTPMonitor(f.ctx, t, f.db, f.tenant, "shop")
	expiry := time.Now().Add(40 * 24 * time.Hour)
	fleet := DefaultFleet.String()

	// First sight: one row, current for the default fleet.
	f.observe(monitor, nil, certJSON("aaaa", "1", "CN=Test CA", expiry))
	rows := f.rows(monitor)
	first, ok := rows["aaaa"]
	if len(rows) != 1 || !ok || first.derived || len(first.locations) != 1 || first.locations[0] != fleet {
		t.Fatalf("first sight rows = %+v", rows)
	}

	// A repeat sighting inside RefreshInterval writes nothing.
	f.observe(monitor, nil, certJSON("aaaa", "1", "CN=Test CA", expiry))
	if again := f.rows(monitor)["aaaa"]; !again.lastSeen.Equal(first.lastSeen) {
		t.Fatalf("repeat sighting moved last_seen_at %s -> %s", first.lastSeen, again.lastSeen)
	}
	// Once stale, it refreshes last_seen_at and keeps first_seen_at.
	f.backdate(monitor, 10*time.Minute)
	stale := f.rows(monitor)["aaaa"]
	f.observe(monitor, nil, certJSON("aaaa", "1", "CN=Test CA", expiry))
	refreshed := f.rows(monitor)["aaaa"]
	if !refreshed.lastSeen.After(stale.lastSeen) || !refreshed.firstSeen.Equal(stale.firstSeen) {
		t.Fatalf("stale sighting: last %s -> %s, first %s -> %s", stale.lastSeen, refreshed.lastSeen, stale.firstSeen, refreshed.firstSeen)
	}

	// Rotation: the new certificate is current, the old one history.
	f.backdate(monitor, time.Hour)
	f.observe(monitor, nil, certJSON("bbbb", "2", "CN=Other CA", expiry.Add(90*24*time.Hour)))
	rows = f.rows(monitor)
	if len(rows["aaaa"].locations) != 0 || len(rows["bbbb"].locations) != 1 {
		t.Fatalf("after rotation rows = %+v", rows)
	}
	page, err := ListCertificates(f.ctx, f.db, f.tenant, CertificateFilter{}, 1, 50, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].Fingerprint != "bbbb" || page.Items[0].ChangedAt == nil {
		t.Fatalf("list after rotation = %+v", page)
	}
	use := page.Items[0].Monitors[0]
	if use.Previous == nil || use.Previous.Issuer != "CN=Test CA" || use.Previous.Fingerprint != "aaaa" || use.Monitor.Name != "shop" {
		t.Fatalf("monitor use = %+v", use)
	}
	if page.Summary.ChangedRecently != 1 || page.Summary.Total != 1 {
		t.Fatalf("summary = %+v", page.Summary)
	}
	history, err := CertificateHistoryFor(f.ctx, f.db, f.tenant, monitor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Items) != 2 || !history.Items[0].Current || history.Items[0].Fingerprint != "bbbb" || history.Items[1].Current {
		t.Fatalf("history = %+v", history.Items)
	}
}

func TestObserveTwoLocationsSeeTwoCertificates(t *testing.T) {
	f := newFixture(t)
	monitor := testutil.InsertHTTPMonitor(f.ctx, t, f.db, f.tenant, "cdn")
	paris, tokyo := f.location("paris"), f.location("tokyo")
	expiry := time.Now().Add(60 * 24 * time.Hour)

	f.observe(monitor, &paris, certJSON("aaaa", "1", "CN=CA", expiry))
	f.observe(monitor, &tokyo, certJSON("bbbb", "2", "CN=CA", expiry.Add(time.Hour)))
	rows := f.rows(monitor)
	if len(rows["aaaa"].locations) != 1 || rows["aaaa"].locations[0] != paris.String() ||
		len(rows["bbbb"].locations) != 1 || rows["bbbb"].locations[0] != tokyo.String() {
		t.Fatalf("rows = %+v", rows)
	}
	page, err := ListCertificates(f.ctx, f.db, f.tenant, CertificateFilter{}, 1, 50, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 {
		t.Fatalf("two locations, two certificates: %+v", page.Items)
	}
	for _, c := range page.Items {
		u := c.Monitors[0]
		if c.ChangedAt != nil || u.CertificatesInUse != 2 || len(u.Locations) != 1 || c.LocationCount != 1 {
			t.Fatalf("certificate %s use = %+v", c.Fingerprint, u)
		}
	}
	if page.Items[0].Monitors[0].Locations[0].Name != "paris" {
		t.Fatalf("soonest expiry first: %+v", page.Items[0])
	}

	// Paris now sees Tokyo's certificate too: one certificate, two
	// locations; the other is history, but replaced nothing on its own.
	f.observe(monitor, &paris, certJSON("bbbb", "2", "CN=CA", expiry.Add(time.Hour)))
	rows = f.rows(monitor)
	if len(rows["aaaa"].locations) != 0 || len(rows["bbbb"].locations) != 2 {
		t.Fatalf("after convergence rows = %+v", rows)
	}
}

func TestObserveCapsHistory(t *testing.T) {
	f := newFixture(t)
	monitor := testutil.InsertHTTPMonitor(f.ctx, t, f.db, f.tenant, "rotating")
	expiry := time.Now().Add(10 * 24 * time.Hour)
	for i := 0; i < HistoryCap+5; i++ {
		f.backdate(monitor, time.Minute)
		f.observe(monitor, nil, certJSON(fmt.Sprintf("fp%02d", i), fmt.Sprint(i), "CN=CA", expiry))
	}
	rows := f.rows(monitor)
	if len(rows) != HistoryCap {
		t.Fatalf("rows = %d, want %d", len(rows), HistoryCap)
	}
	last := fmt.Sprintf("fp%02d", HistoryCap+4)
	if len(rows[last].locations) != 1 {
		t.Fatalf("the certificate in use was dropped: %+v", rows[last])
	}
	if _, ok := rows["fp00"]; ok {
		t.Fatal("the oldest certificate survived the cap")
	}
}

// A worker that predates fingerprints is identified by issuer + serial, and
// the fingerprinted sighting of the same certificate takes the row over.
func TestObserveOldWorkerFallbackIdentity(t *testing.T) {
	f := newFixture(t)
	monitor := testutil.InsertHTTPMonitor(f.ctx, t, f.db, f.tenant, "legacy")
	paris := f.location("paris")
	expiry := time.Now().Add(30 * 24 * time.Hour)
	derived := DerivedFingerprint("CN=CA", "77")

	f.observe(monitor, &paris, certJSON("", "77", "CN=CA", expiry))
	rows := f.rows(monitor)
	if r, ok := rows[derived]; len(rows) != 1 || !ok || !r.derived {
		t.Fatalf("old worker rows = %+v", rows)
	}
	f.backdate(monitor, time.Hour)
	firstSeen := f.rows(monitor)[derived].firstSeen

	// A newer worker at the default fleet sees the same certificate.
	f.observe(monitor, nil, certJSON("cafe", "77", "CN=CA", expiry))
	rows = f.rows(monitor)
	r, ok := rows["cafe"]
	if len(rows) != 1 || !ok || r.derived || !r.firstSeen.Equal(firstSeen) || len(r.locations) != 2 {
		t.Fatalf("after the fingerprinted sighting rows = %+v (want one row, first seen %s, both locations)", rows, firstSeen)
	}
	// The old worker again: same row, no derived duplicate.
	f.observe(monitor, &paris, certJSON("", "77", "CN=CA", expiry))
	if rows = f.rows(monitor); len(rows) != 1 {
		t.Fatalf("old worker after merge rows = %+v", rows)
	}
	page, err := ListCertificates(f.ctx, f.db, f.tenant, CertificateFilter{}, 1, 50, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].ChangedAt != nil {
		t.Fatalf("the same certificate must not read as a change: %+v", page.Items)
	}
}

func TestObserveDomainRegistration(t *testing.T) {
	f := newFixture(t)
	monitor := uuid.New()
	f.exec(`INSERT INTO monitors (id, tenant_id, name, type, config, interval_seconds, timeout_seconds, consecutive_failures_threshold)
		VALUES ($1, $2, 'example.com', 'domain', '{"domain":"example.com","min_days_valid":45}'::jsonb, 3600, 30, 2)`, monitor, f.tenant)
	domain := func(expires string, reason string) string {
		exp := ""
		if expires != "" {
			exp = fmt.Sprintf(`,"expires_at":%q`, expires)
		}
		return fmt.Sprintf(`{"domain":{"domain":"example.com","registrar":"Example Registrar","registered":true,"statuses":["client transfer prohibited"],"source":"rdap","unknown_reason":%q%s}}`, reason, exp)
	}
	type reg struct {
		expires, previous, changed *time.Time
		reason                     string
	}
	read := func() reg {
		t.Helper()
		var r reg
		if err := f.db.QueryRowContext(f.ctx, `SELECT expires_at, previous_expires_at, expiry_changed_at, unknown_reason
			FROM monitor_domain_registrations WHERE monitor_id = $1`, monitor).Scan(&r.expires, &r.previous, &r.changed, &r.reason); err != nil {
			t.Fatal(err)
		}
		return r
	}

	f.observe(monitor, nil, domain("2027-03-01T00:00:00Z", ""))
	if r := read(); r.expires == nil || r.previous != nil || r.changed != nil {
		t.Fatalf("first sight = %+v", r)
	}
	// An unknown blip, then the same date: no renewal.
	f.observe(monitor, nil, domain("", "lookup throttled"))
	if r := read(); r.expires != nil || r.reason != "lookup throttled" {
		t.Fatalf("unknown = %+v", r)
	}
	f.observe(monitor, nil, domain("2027-03-01T00:00:00Z", ""))
	if r := read(); r.previous != nil || r.changed != nil {
		t.Fatalf("blip read as renewal: %+v", r)
	}
	// Renewed.
	f.observe(monitor, nil, domain("2028-03-01T00:00:00Z", ""))
	r := read()
	if r.previous == nil || !r.previous.Equal(time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)) || r.changed == nil {
		t.Fatalf("renewal = %+v", r)
	}

	page, err := ListDomains(f.ctx, f.db, f.tenant, 1, 50, time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 {
		t.Fatalf("domains = %+v", page)
	}
	d := page.Items[0]
	if d.DaysUntilExpiry == nil || *d.DaysUntilExpiry != 366 || d.MinDaysValid == nil || *d.MinDaysValid != 45 ||
		d.PreviousExpiresAt == nil || d.Registrar != "Example Registrar" || d.Monitor.Type != "domain" {
		t.Fatalf("domain entry = %+v", d)
	}
}

// Each workspace reads its own inventory, and a monitor of another
// workspace has no history here.
func TestReadsAreTenantScoped(t *testing.T) {
	f := newFixture(t)
	other := testutil.InsertTenant(f.ctx, t, f.db, "")
	mine := testutil.InsertHTTPMonitor(f.ctx, t, f.db, f.tenant, "mine")
	theirs := testutil.InsertHTTPMonitor(f.ctx, t, f.db, other, "theirs")
	expiry := time.Now().Add(30 * 24 * time.Hour)
	f.observe(mine, nil, certJSON("aaaa", "1", "CN=CA", expiry))
	if err := Observe(f.ctx, f.db, Observation{TenantID: other, MonitorID: theirs, MetricsData: json.RawMessage(certJSON("bbbb", "2", "CN=CA", expiry))}); err != nil {
		t.Fatal(err)
	}
	page, err := ListCertificates(f.ctx, f.db, f.tenant, CertificateFilter{}, 1, 50, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].Fingerprint != "aaaa" {
		t.Fatalf("tenant list = %+v", page.Items)
	}
	if _, err := CertificateHistoryFor(f.ctx, f.db, f.tenant, theirs, time.Now()); err != ErrNotFound {
		t.Fatalf("another workspace's monitor history err = %v, want ErrNotFound", err)
	}
	// A deleted monitor's rows go with it.
	f.exec(`DELETE FROM monitors WHERE id = $1`, mine)
	if rows := f.rows(mine); len(rows) != 0 {
		t.Fatalf("rows survived their monitor: %+v", rows)
	}
}
