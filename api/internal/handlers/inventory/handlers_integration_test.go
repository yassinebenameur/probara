//go:build !unit

package inventory

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/yassinebenameur/probara/api/internal/middleware"
	"github.com/yassinebenameur/probara/shared/certinventory"
	ctxpkg "github.com/yassinebenameur/probara/shared/context"
	"github.com/yassinebenameur/probara/shared/logger"
	"github.com/yassinebenameur/probara/shared/testutil"
)

func certMetrics(fingerprint, subject string, notAfter time.Time) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"http":{"tls":{"subject":%q,"issuer":"CN=Test CA","serial_number":%q,"fingerprint_sha256":%q,"dns_names":["api.example.com"],"not_after":%q}}}`,
		subject, fingerprint, fingerprint, notAfter.UTC().Format(time.RFC3339)))
}

// Viewers read their own workspace's inventory, filtered and paged, and
// nothing of another workspace's.
func TestInventoryHandlers(t *testing.T) {
	ctx := context.Background()
	db, cleanup := testutil.SetupPostgresDB(ctx, t)
	defer cleanup()
	tenantA := testutil.InsertTenant(ctx, t, db, "inventory-api-a")
	tenantB := testutil.InsertTenant(ctx, t, db, "inventory-api-b")
	soon := testutil.InsertHTTPMonitor(ctx, t, db, tenantA, "billing")
	later := testutil.InsertHTTPMonitor(ctx, t, db, tenantA, "website")
	foreign := testutil.InsertHTTPMonitor(ctx, t, db, tenantB, "foreign")
	domainMonitor := uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO monitors (id, tenant_id, name, type, config, interval_seconds, timeout_seconds, consecutive_failures_threshold)
		VALUES ($1, $2, 'example.com', 'domain', '{"domain":"example.com"}'::jsonb, 3600, 30, 2)`, domainMonitor, tenantA); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	observe := func(tenant, monitor uuid.UUID, metrics json.RawMessage) {
		t.Helper()
		if err := certinventory.Observe(ctx, db, certinventory.Observation{TenantID: tenant, MonitorID: monitor, MetricsData: metrics}); err != nil {
			t.Fatal(err)
		}
	}
	observe(tenantA, soon, certMetrics("aa", "CN=billing.example.com", now.Add(5*24*time.Hour)))
	observe(tenantA, later, certMetrics("bb", "CN=www.example.com", now.Add(200*24*time.Hour)))
	observe(tenantB, foreign, certMetrics("cc", "CN=foreign.example.com", now.Add(24*time.Hour)))
	observe(tenantA, domainMonitor, json.RawMessage(`{"domain":{"domain":"example.com","expires_at":"2030-01-01T00:00:00Z","registered":true}}`))

	h := NewHandlers(db, logger.New("test", "error"))
	r := chi.NewRouter()
	r.Use(middleware.RequireWrite)
	r.Get("/inventory/certificates", h.ListCertificates)
	r.Get("/inventory/certificates/{monitor_id}/history", h.CertificateHistory)
	r.Get("/inventory/domains", h.ListDomains)
	get := func(tenant uuid.UUID, path string, into any) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rctx := ctxpkg.WithRole(ctxpkg.WithTenantID(req.Context(), tenant.String()), "viewer")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req.WithContext(rctx))
		if rec.Code == http.StatusOK && into != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
				t.Fatalf("decode %s: %v", path, err)
			}
		}
		return rec.Code
	}
	fingerprints := func(p certinventory.CertificatePage) string {
		out := ""
		for _, c := range p.Items {
			out += c.Fingerprint + ","
		}
		return out
	}

	var page certinventory.CertificatePage
	if code := get(tenantA, "/inventory/certificates", &page); code != http.StatusOK || fingerprints(page) != "aa,bb," || page.Summary.Total != 2 || page.Summary.ExpiringSoon != 1 {
		t.Fatalf("list = %d %s %+v", code, fingerprints(page), page.Summary)
	}
	if d := page.Items[0].DaysUntilExpiry; d == nil || *d != 4 {
		t.Fatalf("days_until_expiry = %v, want 4 (rounded down at read time)", d)
	}
	for path, want := range map[string]string{
		"/inventory/certificates?expiring_within_days=30": "aa,",
		"/inventory/certificates?q=WEBSITE":               "bb,",
		"/inventory/certificates?q=api.example":           "aa,bb,",
		"/inventory/certificates?changed_within_days=7":   "",
		"/inventory/certificates?page=2&page_size=1":      "bb,",
	} {
		page = certinventory.CertificatePage{}
		if code := get(tenantA, path, &page); code != http.StatusOK || fingerprints(page) != want {
			t.Errorf("%s = %d %q, want %q", path, code, fingerprints(page), want)
		}
	}
	if page := (certinventory.CertificatePage{}); get(tenantA, "/inventory/certificates?page=2&page_size=1", &page) == http.StatusOK && page.Total != 2 {
		t.Errorf("paged total = %d, want 2", page.Total)
	}
	page = certinventory.CertificatePage{}
	if code := get(tenantA, "/inventory/certificates?monitor_id="+later.String(), &page); code != http.StatusOK ||
		fingerprints(page) != "bb," || page.Monitor == nil || page.Monitor.Name != "website" || page.Summary.Total != 2 {
		t.Fatalf("monitor_id filter = %d %s %+v", code, fingerprints(page), page.Monitor)
	}
	if code := get(tenantA, "/inventory/certificates?monitor_id="+foreign.String(), nil); code != http.StatusNotFound {
		t.Fatalf("monitor_id of another workspace = %d, want 404", code)
	}
	for _, bad := range []string{"expiring_within_days=-1", "expiring_within_days=soon", "changed_within_days=99999", "monitor_id=nope"} {
		if code := get(tenantA, "/inventory/certificates?"+bad, nil); code != http.StatusBadRequest {
			t.Errorf("?%s = %d, want 400", bad, code)
		}
	}

	var history certinventory.CertificateHistory
	if code := get(tenantA, "/inventory/certificates/"+soon.String()+"/history", &history); code != http.StatusOK ||
		len(history.Items) != 1 || !history.Items[0].Current || history.Monitor.Name != "billing" {
		t.Fatalf("history = %d %+v", code, history)
	}
	if code := get(tenantA, "/inventory/certificates/"+foreign.String()+"/history", nil); code != http.StatusNotFound {
		t.Fatalf("another workspace's history = %d, want 404", code)
	}
	if code := get(tenantA, "/inventory/certificates/not-a-uuid/history", nil); code != http.StatusBadRequest {
		t.Fatalf("bad monitor id = %d, want 400", code)
	}

	var domains certinventory.DomainPage
	if code := get(tenantA, "/inventory/domains", &domains); code != http.StatusOK || domains.Total != 1 || domains.Items[0].Domain != "example.com" {
		t.Fatalf("domains = %d %+v", code, domains)
	}

	// The other workspace sees only its own certificate and no domains.
	page = certinventory.CertificatePage{}
	if code := get(tenantB, "/inventory/certificates", &page); code != http.StatusOK || fingerprints(page) != "cc," {
		t.Fatalf("tenant B list = %d %s", code, fingerprints(page))
	}
	domains = certinventory.DomainPage{}
	if code := get(tenantB, "/inventory/domains", &domains); code != http.StatusOK || domains.Total != 0 || domains.Items == nil {
		t.Fatalf("tenant B domains = %d %+v", code, domains)
	}
}
