package certinventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/yassinebenameur/probara/shared/domainexpiry"
)

// Read side of the inventory, served by the API's /inventory routes
// (api/internal/handlers/inventory) to every role that can read monitors.

const (
	// DefaultPageSize and MaxPageSize bound a page; inventories are cheap
	// per row and usually read whole.
	DefaultPageSize = 50
	MaxPageSize     = 200
	// ExpiringSoonDays and ChangedRecentlyDays are the summary windows
	// (fixed, unlike the per-monitor warning thresholds).
	ExpiringSoonDays    = 30
	ChangedRecentlyDays = 7
)

// ErrNotFound is returned when a monitor is not the workspace's.
var ErrNotFound = errors.New("monitor not found")

// Querier is what the readers need.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// LocationRef names a location that sees a certificate. ID is null for the
// default fleet.
type LocationRef struct {
	ID   *uuid.UUID `json:"id"`
	Name string     `json:"name"`
}

// MonitorRef is a monitor of the workspace as the inventory shows it.
type MonitorRef struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	State   string    `json:"state"`
	Enabled bool      `json:"enabled"`
}

// PreviousCertificate is the certificate a monitor used before the current
// one replaced it.
type PreviousCertificate struct {
	Fingerprint string     `json:"fingerprint"`
	Subject     string     `json:"subject"`
	Issuer      string     `json:"issuer"`
	NotAfter    *time.Time `json:"not_after,omitempty"`
}

// CertificateUse is one monitor whose locations currently see a certificate.
type CertificateUse struct {
	Monitor MonitorRef `json:"monitor"`
	// TLSMinDaysValid is the monitor's tls_expiry threshold, when it has one.
	TLSMinDaysValid *int          `json:"tls_min_days_valid,omitempty"`
	ServerName      string        `json:"server_name,omitempty"`
	Locations       []LocationRef `json:"locations"`
	// CertificatesInUse counts the certificates the monitor's locations see
	// right now; above 1 they disagree (a CDN, a regional endpoint).
	CertificatesInUse int       `json:"certificates_in_use"`
	FirstSeenAt       time.Time `json:"first_seen_at"`
	LastSeenAt        time.Time `json:"last_seen_at"`
	// ChangedAt is when this certificate replaced Previous on the monitor;
	// absent for the monitor's first certificate.
	ChangedAt *time.Time           `json:"changed_at,omitempty"`
	Previous  *PreviousCertificate `json:"previous,omitempty"`
}

// certificateFields are the snapshot fields every certificate view carries.
type certificateFields struct {
	Fingerprint string `json:"fingerprint"`
	// FingerprintDerived: the identity is issuer + serial, from a worker
	// that predates fingerprints.
	FingerprintDerived   bool       `json:"fingerprint_derived"`
	Subject              string     `json:"subject"`
	Issuer               string     `json:"issuer"`
	SerialNumber         string     `json:"serial_number"`
	DNSNames             []string   `json:"dns_names"`
	NotBefore            *time.Time `json:"not_before,omitempty"`
	NotAfter             *time.Time `json:"not_after,omitempty"`
	ChainNotAfter        *time.Time `json:"chain_not_after,omitempty"`
	ChainExpiringSubject string     `json:"chain_expiring_subject,omitempty"`
	// ExpiresAt is the expiry that counts, the one the tls_expiry alert acts
	// on (tlscert.Expiry): the chain's earliest, else the leaf's.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// ExpiringSubject names the certificate ExpiresAt belongs to.
	ExpiringSubject string `json:"expiring_subject,omitempty"`
	// DaysUntilExpiry is whole days to ExpiresAt at read time, rounded down
	// (negative once expired), as the alerter computes it.
	DaysUntilExpiry *int `json:"days_until_expiry,omitempty"`
}

// Certificate is one distinct certificate in use across the workspace.
type Certificate struct {
	certificateFields
	FirstSeenAt time.Time `json:"first_seen_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	// ChangedAt is the latest time this certificate replaced another on one
	// of its monitors.
	ChangedAt *time.Time       `json:"changed_at,omitempty"`
	Monitors  []CertificateUse `json:"monitors"`
	// LocationCount is the distinct locations (the default fleet counting
	// as one) that see it now.
	LocationCount int `json:"location_count"`
}

// CertificateSummary counts the workspace's certificates in use, before
// filters.
type CertificateSummary struct {
	Total               int `json:"total"`
	Expired             int `json:"expired"`
	ExpiringSoon        int `json:"expiring_soon"`
	ExpiringSoonDays    int `json:"expiring_soon_days"`
	ChangedRecently     int `json:"changed_recently"`
	ChangedRecentlyDays int `json:"changed_recently_days"`
}

// CertificateFilter narrows ListCertificates. Nil and empty fields do not
// filter.
type CertificateFilter struct {
	// ExpiringWithinDays keeps certificates with at most this many days left,
	// expired ones included.
	ExpiringWithinDays *int
	// Query matches subject, issuer, a DNS name, the fingerprint or a
	// monitor's name, case-insensitively.
	Query string
	// ChangedWithinDays keeps certificates that replaced another on one of
	// their monitors within this many days.
	ChangedWithinDays *int
	// MonitorID keeps the certificates one monitor sees; ListCertificates
	// answers ErrNotFound when it is not one of the workspace's monitors.
	MonitorID *uuid.UUID
}

// CertificatePage is one page of ListCertificates, soonest expiry first.
type CertificatePage struct {
	Items    []Certificate      `json:"items"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
	Total    int                `json:"total"`
	Summary  CertificateSummary `json:"summary"`
	// Monitor is the monitor_id filter's monitor, when one is set.
	Monitor *MonitorRef `json:"monitor,omitempty"`
}

// HistoryEntry is one certificate a monitor has seen, newest first.
type HistoryEntry struct {
	certificateFields
	ServerName  string    `json:"server_name,omitempty"`
	FirstSeenAt time.Time `json:"first_seen_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	// Current: in use, i.e. the latest sighting of a location the monitor
	// runs at, within the in-use window (InUseSinceSQL).
	Current   bool          `json:"current"`
	Locations []LocationRef `json:"locations"`
}

// CertificateHistory is a monitor's certificates, in use and earlier, up to
// HistoryCap.
type CertificateHistory struct {
	Monitor         MonitorRef     `json:"monitor"`
	TLSMinDaysValid *int           `json:"tls_min_days_valid,omitempty"`
	HistoryCap      int            `json:"history_cap"`
	Items           []HistoryEntry `json:"items"`
}

// DomainRegistration is a domain monitor's latest registration snapshot.
type DomainRegistration struct {
	Monitor MonitorRef `json:"monitor"`
	// MinDaysValid is the monitor's min_days_valid (absent: the default,
	// models.DomainDefaultMinDaysValid).
	MinDaysValid    *int       `json:"min_days_valid,omitempty"`
	Domain          string     `json:"domain"`
	Registrar       string     `json:"registrar,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	DaysUntilExpiry *int       `json:"days_until_expiry,omitempty"`
	RegisteredAt    *time.Time `json:"registered_at,omitempty"`
	// Registered: true when a registry holds the name, false when it
	// reported it as not registered, absent when none answered.
	Registered    *bool    `json:"registered,omitempty"`
	Statuses      []string `json:"statuses"`
	Source        string   `json:"source,omitempty"`
	UnknownReason string   `json:"unknown_reason,omitempty"`
	// RenewalGrace, OnHold and NoExpiryPublished are derived from the
	// statuses and the TLD as the domain check derives them.
	RenewalGrace      bool `json:"renewal_grace,omitempty"`
	OnHold            bool `json:"on_hold,omitempty"`
	NoExpiryPublished bool `json:"no_expiry_published,omitempty"`
	// PreviousExpiresAt and ExpiryChangedAt: the expiry before it last
	// changed (a renewal), and when.
	PreviousExpiresAt *time.Time `json:"previous_expires_at,omitempty"`
	ExpiryChangedAt   *time.Time `json:"expiry_changed_at,omitempty"`
	LastSeenAt        time.Time  `json:"last_seen_at"`
}

// DomainPage is one page of ListDomains, soonest expiry first.
type DomainPage struct {
	Items    []DomainRegistration `json:"items"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
	Total    int                  `json:"total"`
}

// daysUntil is whole days from now to t, rounded down, as the alerter's
// tls_expiry and domain_expiry evaluations compute them.
func daysUntil(t *time.Time, now time.Time) *int {
	if t == nil {
		return nil
	}
	d := int(math.Floor(t.Sub(now).Hours() / 24))
	return &d
}

// intConfig reads an integer monitor setting stored as JSON text.
func intConfig(raw sql.NullString) *int {
	if !raw.Valid {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw.String))
	if err != nil {
		return nil
	}
	return &n
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

// withExpiry fills the expiry the inventory acts on (tlscert.Expiry's rule).
func (f *certificateFields) withExpiry(now time.Time) {
	if f.ChainNotAfter != nil {
		f.ExpiresAt, f.ExpiringSubject = f.ChainNotAfter, f.ChainExpiringSubject
	} else {
		f.ExpiresAt, f.ExpiringSubject = f.NotAfter, f.Subject
	}
	if f.ExpiringSubject == "" {
		f.ExpiringSubject = f.Subject
	}
	f.DaysUntilExpiry = daysUntil(f.ExpiresAt, now)
	if f.DNSNames == nil {
		f.DNSNames = []string{}
	}
}

// sighting is one current monitor_certificates row with its monitor.
type sighting struct {
	monitor         MonitorRef
	tlsMinDaysValid *int
	fields          certificateFields
	serverName      string
	firstSeenAt     time.Time
	lastSeenAt      time.Time
	locations       []uuid.UUID
	previous        *PreviousCertificate
}

// certificateColumns are scanCertificate's columns, read from liveCertificatesCTE's
// rows (alias c), the in-use locations last.
const certificateColumns = `c.fingerprint, c.fingerprint_derived, c.subject, c.issuer, c.serial_number, c.dns_names,
	c.not_before, c.not_after, c.chain_not_after, c.chain_expiring_subject, c.server_name,
	c.first_seen_at, c.last_seen_at, c.live_locations`

// liveCertificatesCTE defines "certs": the certificate rows of tenant $1's
// live monitors (narrowed by monitorFilter, a SQL condition on m) with their
// monitor and live_locations, the locations whose latest sighting a row is,
// among those the monitor runs at now (AssignedLocationsSQL), and none once
// the row is older than the in-use window (InUseSinceSQL). A row with live
// locations is in use; the writer clears pointers only when a location
// reports otherwise, so this is what keeps a monitor that moved locations,
// dropped TLS or stopped running from counting a certificate as in use.
func liveCertificatesCTE(monitorFilter string) string {
	return `WITH mon AS (
		SELECT m.id, m.name, m.type, m.current_state, m.enabled,
			m.config ->> 'tls_min_days_valid' AS tls_min_days_valid,
			` + InUseSinceSQL("m.interval_seconds") + ` AS in_use_since,
			` + AssignedLocationsSQL("m.id") + ` AS assigned
		FROM monitors m
		WHERE m.tenant_id = $1 AND m.deleted_at IS NULL AND ` + monitorFilter + `
		  AND EXISTS (SELECT 1 FROM monitor_certificates x WHERE x.monitor_id = m.id)
	), certs AS (
		SELECT mc.*, mon.name, mon.type, mon.current_state, mon.enabled, mon.tls_min_days_valid,
			CASE WHEN mc.last_seen_at >= mon.in_use_since
				THEN ARRAY(SELECT l FROM unnest(mc.current_locations) l WHERE l = ANY(mon.assigned))
				ELSE '{}'::uuid[] END AS live_locations
		FROM monitor_certificates mc
		JOIN mon ON mon.id = mc.monitor_id
		WHERE mc.tenant_id = $1
	)`
}

func scanCertificate(scan func(dest ...interface{}) error, f *certificateFields, serverName *string, firstSeen, lastSeen *time.Time, locations *[]uuid.UUID, extra ...interface{}) error {
	var notBefore, notAfter, chainNotAfter sql.NullTime
	var locs []string
	dest := append([]interface{}{
		&f.Fingerprint, &f.FingerprintDerived, &f.Subject, &f.Issuer, &f.SerialNumber, pq.Array(&f.DNSNames),
		&notBefore, &notAfter, &chainNotAfter, &f.ChainExpiringSubject, serverName,
		firstSeen, lastSeen, pq.Array(&locs),
	}, extra...)
	if err := scan(dest...); err != nil {
		return err
	}
	f.NotBefore, f.NotAfter, f.ChainNotAfter = timePtr(notBefore), timePtr(notAfter), timePtr(chainNotAfter)
	*locations = (*locations)[:0]
	for _, s := range locs {
		if id, err := uuid.Parse(s); err == nil {
			*locations = append(*locations, id)
		}
	}
	return nil
}

const monitorColumns = `m.id, m.name, m.type, m.current_state, m.enabled`

// ListCertificates returns the distinct certificates the workspace's
// monitors see now, with the monitors and locations that see each, soonest
// expiry first; filter narrows the items, the summary counts them all.
func ListCertificates(ctx context.Context, q Querier, tenantID uuid.UUID, filter CertificateFilter, page, pageSize int, now time.Time) (*CertificatePage, error) {
	// The monitor filter narrows the items, never the summary, so it is
	// applied after grouping (filterCertificates) like the others.
	var monitor *MonitorRef
	if filter.MonitorID != nil {
		ref, _, err := monitorRef(ctx, q, tenantID, *filter.MonitorID, "tls_min_days_valid")
		if err != nil {
			return nil, err
		}
		monitor = &ref
	}
	// One pass over the rows, in use and earlier alike; each one's previous
	// certificate is found in Go (withPrevious). Keep "certs" referenced once:
	// a second reference (a LATERAL over it) makes Postgres materialise the
	// CTE without an index and rescan it per row, quadratic in the
	// workspace's certificates.
	rows, err := q.QueryContext(ctx, liveCertificatesCTE("TRUE")+`
		SELECT `+certificateColumns+`, c.monitor_id, c.name, c.type, c.current_state, c.enabled, c.tls_min_days_valid
		FROM certs c`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list certificates: %w", err)
	}
	defer rows.Close()
	var sightings []sighting
	earlier := map[uuid.UUID][]earlierCertificate{}
	for rows.Next() {
		var s sighting
		var minDays sql.NullString
		err := scanCertificate(rows.Scan, &s.fields, &s.serverName, &s.firstSeenAt, &s.lastSeenAt, &s.locations,
			&s.monitor.ID, &s.monitor.Name, &s.monitor.Type, &s.monitor.State, &s.monitor.Enabled, &minDays)
		if err != nil {
			return nil, fmt.Errorf("scan certificate: %w", err)
		}
		if len(s.locations) == 0 {
			earlier[s.monitor.ID] = append(earlier[s.monitor.ID], earlierCertificate{
				PreviousCertificate: PreviousCertificate{
					Fingerprint: s.fields.Fingerprint, Subject: s.fields.Subject, Issuer: s.fields.Issuer,
					NotAfter: s.fields.NotAfter,
				},
				firstSeenAt: s.firstSeenAt, lastSeenAt: s.lastSeenAt,
			})
			continue
		}
		s.tlsMinDaysValid = intConfig(minDays)
		sightings = append(sightings, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list certificates: %w", err)
	}
	withPrevious(sightings, earlier)
	names, err := locationNames(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}

	all := groupCertificates(sightings, names, now)
	result := &CertificatePage{Page: page, PageSize: pageSize, Summary: summarize(all, now), Monitor: monitor}
	filtered := filterCertificates(all, filter, now)
	result.Total = len(filtered)
	result.Items = pageOf(filtered, page, pageSize)
	return result, nil
}

// earlierCertificate is one of a monitor's certificates no location uses any
// more.
type earlierCertificate struct {
	PreviousCertificate
	firstSeenAt, lastSeenAt time.Time
}

// withPrevious sets each sighting's previous certificate: the most recently
// seen of its monitor's earlier certificates first seen before it (ties: the
// lowest fingerprint). A monitor holds at most HistoryCap rows, so the scan
// per sighting is short.
func withPrevious(sightings []sighting, earlier map[uuid.UUID][]earlierCertificate) {
	for i := range sightings {
		s := &sightings[i]
		var best *earlierCertificate
		for j := range earlier[s.monitor.ID] {
			e := &earlier[s.monitor.ID][j]
			if !e.firstSeenAt.Before(s.firstSeenAt) {
				continue
			}
			if best == nil || e.lastSeenAt.After(best.lastSeenAt) ||
				(e.lastSeenAt.Equal(best.lastSeenAt) && e.Fingerprint < best.Fingerprint) {
				best = e
			}
		}
		if best != nil {
			prev := best.PreviousCertificate
			s.previous = &prev
		}
	}
}

// locationNames maps the workspace's locations, deleted ones included (a
// sighting can outlive its location), to their names.
func locationNames(ctx context.Context, q Querier, tenantID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name FROM locations WHERE tenant_id = $1`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list locations: %w", err)
	}
	defer rows.Close()
	names := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("scan location: %w", err)
		}
		names[id] = name
	}
	return names, rows.Err()
}

// locationRefs names ids; the default fleet has a null ID and no name, and
// a location of another workspace (never written, but never shown) is
// dropped.
func locationRefs(ids []uuid.UUID, names map[uuid.UUID]string) []LocationRef {
	refs := []LocationRef{}
	for _, id := range ids {
		if id == DefaultFleet {
			refs = append(refs, LocationRef{})
			continue
		}
		name, ok := names[id]
		if !ok {
			continue
		}
		id := id
		refs = append(refs, LocationRef{ID: &id, Name: name})
	}
	sort.SliceStable(refs, func(i, j int) bool {
		if (refs[i].ID == nil) != (refs[j].ID == nil) {
			return refs[i].ID == nil
		}
		return refs[i].Name < refs[j].Name
	})
	return refs
}

// groupCertificates folds current sightings into one entry per certificate,
// soonest expiry first (no expiry last), then by subject and fingerprint.
func groupCertificates(sightings []sighting, names map[uuid.UUID]string, now time.Time) []Certificate {
	inUse := map[uuid.UUID]int{}
	for _, s := range sightings {
		inUse[s.monitor.ID]++
	}
	byFingerprint := map[string]*Certificate{}
	locations := map[string]map[uuid.UUID]bool{}
	var order []string
	for _, s := range sightings {
		c, ok := byFingerprint[s.fields.Fingerprint]
		if !ok {
			c = &Certificate{certificateFields: s.fields, FirstSeenAt: s.firstSeenAt, LastSeenAt: s.lastSeenAt}
			c.withExpiry(now)
			byFingerprint[s.fields.Fingerprint] = c
			locations[s.fields.Fingerprint] = map[uuid.UUID]bool{}
			order = append(order, s.fields.Fingerprint)
		}
		if s.firstSeenAt.Before(c.FirstSeenAt) {
			c.FirstSeenAt = s.firstSeenAt
		}
		if s.lastSeenAt.After(c.LastSeenAt) {
			c.LastSeenAt = s.lastSeenAt
		}
		use := CertificateUse{
			Monitor: s.monitor, TLSMinDaysValid: s.tlsMinDaysValid, ServerName: s.serverName,
			Locations: locationRefs(s.locations, names), CertificatesInUse: inUse[s.monitor.ID],
			FirstSeenAt: s.firstSeenAt, LastSeenAt: s.lastSeenAt, Previous: s.previous,
		}
		if s.previous != nil {
			changed := s.firstSeenAt
			use.ChangedAt = &changed
			if c.ChangedAt == nil || changed.After(*c.ChangedAt) {
				c.ChangedAt = &changed
			}
		}
		for _, l := range use.Locations {
			key := DefaultFleet
			if l.ID != nil {
				key = *l.ID
			}
			locations[s.fields.Fingerprint][key] = true
		}
		c.Monitors = append(c.Monitors, use)
	}
	out := make([]Certificate, 0, len(order))
	for _, fp := range order {
		c := byFingerprint[fp]
		c.LocationCount = len(locations[fp])
		sort.SliceStable(c.Monitors, func(i, j int) bool { return c.Monitors[i].Monitor.Name < c.Monitors[j].Monitor.Name })
		out = append(out, *c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].ExpiresAt, out[j].ExpiresAt
		if (a == nil) != (b == nil) {
			return a != nil
		}
		if a != nil && !a.Equal(*b) {
			return a.Before(*b)
		}
		if out[i].Subject != out[j].Subject {
			return out[i].Subject < out[j].Subject
		}
		return out[i].Fingerprint < out[j].Fingerprint
	})
	return out
}

func changedWithin(c Certificate, days int, now time.Time) bool {
	return c.ChangedAt != nil && !c.ChangedAt.Before(now.Add(-time.Duration(days)*24*time.Hour))
}

func summarize(all []Certificate, now time.Time) CertificateSummary {
	s := CertificateSummary{Total: len(all), ExpiringSoonDays: ExpiringSoonDays, ChangedRecentlyDays: ChangedRecentlyDays}
	for _, c := range all {
		switch {
		case c.DaysUntilExpiry == nil:
		case *c.DaysUntilExpiry < 0:
			s.Expired++
		case *c.DaysUntilExpiry <= ExpiringSoonDays:
			s.ExpiringSoon++
		}
		if changedWithin(c, ChangedRecentlyDays, now) {
			s.ChangedRecently++
		}
	}
	return s
}

func filterCertificates(all []Certificate, f CertificateFilter, now time.Time) []Certificate {
	query := strings.ToLower(strings.TrimSpace(f.Query))
	out := make([]Certificate, 0, len(all))
	for _, c := range all {
		if f.ExpiringWithinDays != nil && (c.DaysUntilExpiry == nil || *c.DaysUntilExpiry > *f.ExpiringWithinDays) {
			continue
		}
		if f.ChangedWithinDays != nil && !changedWithin(c, *f.ChangedWithinDays, now) {
			continue
		}
		if query != "" && !certificateMatches(c, query) {
			continue
		}
		if f.MonitorID != nil && !seenBy(c, *f.MonitorID) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func seenBy(c Certificate, monitorID uuid.UUID) bool {
	for _, use := range c.Monitors {
		if use.Monitor.ID == monitorID {
			return true
		}
	}
	return false
}

func certificateMatches(c Certificate, query string) bool {
	fields := []string{c.Subject, c.Issuer, c.Fingerprint}
	fields = append(fields, c.DNSNames...)
	for _, m := range c.Monitors {
		fields = append(fields, m.Monitor.Name)
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), query) {
			return true
		}
	}
	return false
}

func pageOf[T any](items []T, page, pageSize int) []T {
	start := (page - 1) * pageSize
	if start < 0 || start >= len(items) {
		return []T{}
	}
	end := min(start+pageSize, len(items))
	return items[start:end]
}

// monitorRef loads one of the workspace's monitors.
func monitorRef(ctx context.Context, q Querier, tenantID, monitorID uuid.UUID, setting string) (MonitorRef, *int, error) {
	var m MonitorRef
	var raw sql.NullString
	err := q.QueryRowContext(ctx, `
		SELECT `+monitorColumns+`, m.config ->> $3
		FROM monitors m
		WHERE m.id = $1 AND m.tenant_id = $2 AND m.deleted_at IS NULL`, monitorID, tenantID, setting).
		Scan(&m.ID, &m.Name, &m.Type, &m.State, &m.Enabled, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil, ErrNotFound
	}
	if err != nil {
		return m, nil, fmt.Errorf("look up monitor: %w", err)
	}
	return m, intConfig(raw), nil
}

// CertificateHistoryFor returns a monitor's certificates, in use first,
// then by last sighting. ErrNotFound when the monitor is not tenantID's.
func CertificateHistoryFor(ctx context.Context, q Querier, tenantID, monitorID uuid.UUID, now time.Time) (*CertificateHistory, error) {
	monitor, minDays, err := monitorRef(ctx, q, tenantID, monitorID, "tls_min_days_valid")
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, liveCertificatesCTE("m.id = $2")+`
		SELECT `+certificateColumns+`
		FROM certs c
		ORDER BY cardinality(c.live_locations) > 0 DESC, c.last_seen_at DESC, c.first_seen_at DESC`, tenantID, monitorID)
	if err != nil {
		return nil, fmt.Errorf("certificate history: %w", err)
	}
	defer rows.Close()
	var entries []HistoryEntry
	var locationIDs [][]uuid.UUID
	for rows.Next() {
		var e HistoryEntry
		var locs []uuid.UUID
		if err := scanCertificate(rows.Scan, &e.certificateFields, &e.ServerName, &e.FirstSeenAt, &e.LastSeenAt, &locs); err != nil {
			return nil, fmt.Errorf("scan certificate: %w", err)
		}
		e.withExpiry(now)
		e.Current = len(locs) > 0
		entries = append(entries, e)
		locationIDs = append(locationIDs, locs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("certificate history: %w", err)
	}
	names, err := locationNames(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entries[i].Locations = locationRefs(locationIDs[i], names)
	}
	if entries == nil {
		entries = []HistoryEntry{}
	}
	return &CertificateHistory{Monitor: monitor, TLSMinDaysValid: minDays, HistoryCap: HistoryCap, Items: entries}, nil
}

// ListDomains returns the workspace's domain registrations, soonest expiry
// first (unknown expiries last), then by domain.
func ListDomains(ctx context.Context, q Querier, tenantID uuid.UUID, page, pageSize int, now time.Time) (*DomainPage, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT `+monitorColumns+`, m.config ->> 'min_days_valid',
			r.domain, r.registrar, r.expires_at, r.registered_at, r.registered, r.statuses, r.source,
			r.unknown_reason, r.previous_expires_at, r.expiry_changed_at, r.last_seen_at
		FROM monitor_domain_registrations r
		JOIN monitors m ON m.id = r.monitor_id AND m.tenant_id = r.tenant_id AND m.deleted_at IS NULL
		WHERE r.tenant_id = $1
		ORDER BY r.expires_at ASC NULLS LAST, r.domain, m.name, m.id`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list domains: %w", err)
	}
	defer rows.Close()
	items := []DomainRegistration{}
	for rows.Next() {
		var d DomainRegistration
		var minDays sql.NullString
		var expiresAt, registeredAt, previous, changed sql.NullTime
		var registered sql.NullBool
		if err := rows.Scan(&d.Monitor.ID, &d.Monitor.Name, &d.Monitor.Type, &d.Monitor.State, &d.Monitor.Enabled, &minDays,
			&d.Domain, &d.Registrar, &expiresAt, &registeredAt, &registered, pq.Array(&d.Statuses), &d.Source,
			&d.UnknownReason, &previous, &changed, &d.LastSeenAt); err != nil {
			return nil, fmt.Errorf("scan domain: %w", err)
		}
		d.MinDaysValid = intConfig(minDays)
		d.ExpiresAt, d.RegisteredAt = timePtr(expiresAt), timePtr(registeredAt)
		d.PreviousExpiresAt, d.ExpiryChangedAt = timePtr(previous), timePtr(changed)
		if registered.Valid {
			v := registered.Bool
			d.Registered = &v
		}
		if d.Statuses == nil {
			d.Statuses = []string{}
		}
		if d.ExpiresAt != nil {
			days := domainexpiry.DaysUntil(*d.ExpiresAt, now)
			d.DaysUntilExpiry = &days
		}
		// The facts the domain check annotates, from the same rules.
		snap := domainexpiry.Info{Statuses: d.Statuses}
		d.OnHold = snap.HasStatus("clienthold", "serverhold")
		d.RenewalGrace = d.ExpiresAt != nil && !now.Before(*d.ExpiresAt) && snap.HasStatus("autorenewperiod", "renewperiod")
		d.NoExpiryPublished = d.ExpiresAt == nil && d.Registered != nil && *d.Registered &&
			domainexpiry.PublishesNoExpiry(domainexpiry.TLD(d.Domain))
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list domains: %w", err)
	}
	return &DomainPage{Items: pageOf(items, page, pageSize), Page: page, PageSize: pageSize, Total: len(items)}, nil
}
