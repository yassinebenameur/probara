package certinventory

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yassinebenameur/probara/shared/tlscert"
)

func TestIdentity(t *testing.T) {
	if fp, derived, ok := Identity(&tlscert.Info{FingerprintSHA256: " ABCDEF ", SerialNumber: "1"}); !ok || derived || fp != "abcdef" {
		t.Fatalf("fingerprinted = %q %v %v", fp, derived, ok)
	}
	fp, derived, ok := Identity(&tlscert.Info{Issuer: "CN=CA", SerialNumber: "42"})
	if !ok || !derived || fp != DerivedFingerprint("CN=CA", "42") || !strings.HasPrefix(fp, derivedPrefix) {
		t.Fatalf("old worker = %q %v %v", fp, derived, ok)
	}
	if DerivedFingerprint("CN=CA", "42") == DerivedFingerprint("CN=CA4", "2") {
		t.Fatal("issuer and serial must not run together")
	}
	for _, info := range []*tlscert.Info{nil, {Issuer: "CN=CA"}, {}} {
		if _, _, ok := Identity(info); ok {
			t.Fatalf("Identity(%+v) ok, want no identity", info)
		}
	}
}

func TestCleanDropsWhatPostgresRefuses(t *testing.T) {
	if got := clean("CN=a\x00b\xffc"); got != "CN=ab�c" {
		t.Fatalf("clean = %q", got)
	}
}

func at(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestGroupFilterAndSummarize(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	paris, tokyo := uuid.New(), uuid.New()
	names := map[uuid.UUID]string{paris: "paris", tokyo: "tokyo"}
	shop := MonitorRef{ID: uuid.New(), Name: "shop", Type: "http"}
	api := MonitorRef{ID: uuid.New(), Name: "api", Type: "grpc"}
	mail := MonitorRef{ID: uuid.New(), Name: "mail", Type: "tcp"}
	cert := func(fp, subject string, notAfter, chainNotAfter *time.Time, dns ...string) certificateFields {
		return certificateFields{Fingerprint: fp, Subject: subject, Issuer: "CN=Test CA", NotAfter: notAfter, ChainNotAfter: chainNotAfter, DNSNames: dns}
	}
	shared := cert("aa", "CN=shop.example.com", at("2027-06-01T00:00:00Z"), at("2026-12-11T12:00:00Z"), "shop.example.com")
	sightings := []sighting{
		// One certificate seen by two monitors, the chain expiring first.
		{monitor: shop, fields: shared, firstSeenAt: now.Add(-48 * time.Hour), lastSeenAt: now, locations: []uuid.UUID{paris, DefaultFleet},
			previous: &PreviousCertificate{Fingerprint: "old", Issuer: "CN=Old CA"}},
		{monitor: api, fields: shared, firstSeenAt: now.Add(-30 * 24 * time.Hour), lastSeenAt: now, locations: []uuid.UUID{tokyo}},
		// Expired, no change.
		{monitor: mail, fields: cert("bb", "CN=mail.example.com", at("2026-11-20T00:00:00Z"), nil), firstSeenAt: now.Add(-90 * 24 * time.Hour), lastSeenAt: now, locations: []uuid.UUID{DefaultFleet}},
		// The api monitor's other location sees another certificate.
		{monitor: api, fields: cert("cc", "CN=api.example.com", at("2027-09-01T00:00:00Z"), nil), firstSeenAt: now.Add(-24 * time.Hour), lastSeenAt: now, locations: []uuid.UUID{paris},
			previous: &PreviousCertificate{Fingerprint: "older"}},
	}
	all := groupCertificates(sightings, names, now)
	if len(all) != 3 || all[0].Fingerprint != "bb" || all[1].Fingerprint != "aa" || all[2].Fingerprint != "cc" {
		t.Fatalf("order = %v, want expired, chain-soonest, latest", fingerprints(all))
	}
	aa := all[1]
	if aa.DaysUntilExpiry == nil || *aa.DaysUntilExpiry != 10 || aa.ExpiringSubject != "CN=shop.example.com" || !aa.ExpiresAt.Equal(*aa.ChainNotAfter) {
		t.Fatalf("expiry basis = %+v", aa.certificateFields)
	}
	if aa.LocationCount != 3 || len(aa.Monitors) != 2 || aa.Monitors[0].Monitor.Name != "api" || aa.Monitors[0].CertificatesInUse != 2 {
		t.Fatalf("grouped uses = %+v", aa.Monitors)
	}
	if shopUse := aa.Monitors[1]; shopUse.Locations[0].ID != nil || shopUse.Locations[1].Name != "paris" || shopUse.ChangedAt == nil {
		t.Fatalf("shop use = %+v (default fleet first, then by name)", shopUse)
	}
	if aa.ChangedAt == nil || !aa.ChangedAt.Equal(now.Add(-48*time.Hour)) {
		t.Fatalf("certificate changed_at = %v", aa.ChangedAt)
	}
	if bb := all[0]; *bb.DaysUntilExpiry != -12 || bb.ExpiringSubject != "CN=mail.example.com" {
		t.Fatalf("expired = %+v", bb.certificateFields)
	}

	summary := summarize(all, now)
	if summary != (CertificateSummary{Total: 3, Expired: 1, ExpiringSoon: 1, ExpiringSoonDays: 30, ChangedRecently: 2, ChangedRecentlyDays: 7}) {
		t.Fatalf("summary = %+v", summary)
	}

	ten, one := 10, 1
	for name, tt := range map[string]struct {
		filter CertificateFilter
		want   string
	}{
		"expiring within 10 days keeps expired": {CertificateFilter{ExpiringWithinDays: &ten}, "bb,aa"},
		"changed within a day":                  {CertificateFilter{ChangedWithinDays: &one}, "cc"},
		"query a DNS name":                      {CertificateFilter{Query: "SHOP.example"}, "aa"},
		"query a monitor name":                  {CertificateFilter{Query: "mail"}, "bb"},
		"query the issuer":                      {CertificateFilter{Query: "test ca"}, "bb,aa,cc"},
		"query a fingerprint":                   {CertificateFilter{Query: "cc"}, "cc"},
		"no match":                              {CertificateFilter{Query: "nothing"}, ""},
	} {
		if got := strings.Join(fingerprints(filterCertificates(all, tt.filter, now)), ","); got != tt.want {
			t.Errorf("%s = %q, want %q", name, got, tt.want)
		}
	}

	if got := pageOf(all, 2, 2); len(got) != 1 || got[0].Fingerprint != "cc" {
		t.Fatalf("page 2 = %v", fingerprints(got))
	}
	if got := pageOf(all, 3, 2); len(got) != 0 || got == nil {
		t.Fatalf("past the end = %#v, want an empty list", got)
	}
}

func fingerprints(cs []Certificate) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.Fingerprint)
	}
	return out
}

// A location of another workspace is never named, and the default fleet has
// no ID.
func TestLocationRefs(t *testing.T) {
	known, foreign := uuid.New(), uuid.New()
	refs := locationRefs([]uuid.UUID{foreign, known, DefaultFleet}, map[uuid.UUID]string{known: "paris"})
	if len(refs) != 2 || refs[0].ID != nil || refs[1].Name != "paris" {
		t.Fatalf("refs = %+v", refs)
	}
}

// The previous certificate is found in Go, per monitor, from the rows no
// location uses any more (ListCertificates reads the rows in one pass and
// never joins them to themselves).
func TestWithPrevious(t *testing.T) {
	mon, other := uuid.New(), uuid.New()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	old := func(fp string, first, last int) earlierCertificate {
		return earlierCertificate{PreviousCertificate: PreviousCertificate{Fingerprint: fp}, firstSeenAt: day(first), lastSeenAt: day(last)}
	}
	sightings := []sighting{
		{monitor: MonitorRef{ID: mon}, firstSeenAt: day(30)},   // replaced the most recently seen earlier one
		{monitor: MonitorRef{ID: mon}, firstSeenAt: day(5)},    // only "a" predates it
		{monitor: MonitorRef{ID: mon}, firstSeenAt: day(0)},    // the monitor's first certificate
		{monitor: MonitorRef{ID: other}, firstSeenAt: day(30)}, // another monitor's history is not its
	}
	earlier := map[uuid.UUID][]earlierCertificate{
		mon: {old("a", 1, 10), old("c", 12, 29), old("b", 11, 29), old("later", 40, 41)},
	}
	withPrevious(sightings, earlier)
	want := []string{"b", "a", "", ""} // c and b tie on last sighting: the lowest fingerprint wins
	for i, s := range sightings {
		got := ""
		if s.previous != nil {
			got = s.previous.Fingerprint
		}
		if got != want[i] {
			t.Errorf("sighting %d previous = %q, want %q", i, got, want[i])
		}
	}
}
