// Package certinventory owns the certificate and domain inventory: one place
// listing every TLS certificate and domain registration a workspace's
// monitors already observe, with expiry and the history of certificate
// changes. Nothing is probed for it: it is built from what checks record.
//
// The two tables (monitor_certificates, monitor_domain_registrations,
// migration 000125) are written only here, by Observe, which the scheduler's
// result ingest calls after it persisted a monitor result. Which results
// carry a certificate is shared/tlscert's to say (Extract over MetricsPaths),
// so a TLS-capable type that appends its path there is covered with no
// change here; the domain snapshot is shared/domainexpiry's.
//
// A certificate's identity is the leaf's SHA-256 fingerprint. A snapshot from
// a worker that predates fingerprints is keyed by DerivedFingerprint (issuer
// and serial) and flagged; a fingerprinted sighting of the same certificate
// later takes that row over instead of reading as a change.
//
// The chain behind a leaf is not part of the identity, and locations can be
// served different chains for the same leaf. The stored chain is the one
// last_seen_location_id reported: a chain-only difference from that location
// is written at once, as is; one from another location waits for the row's
// refresh (RefreshInterval) and then keeps the earlier expiry while the
// stored chain is current (its location still sees the row and the row is
// within the in-use window), else takes the new chain. So two locations that
// disagree settle on the earlier expiry instead of rewriting the row on every
// result (keepStoredChainSQL).
//
// Each location's latest sighting is tracked in current_locations (the
// default fleet as DefaultFleet), because locations can legitimately see
// different certificates (a CDN, a regional endpoint). A location leaves a
// row when it sees another certificate, or when a successful result from it
// carries none (TLS turned off) or the monitor's type records none
// (tlscert.Types); a result from a location the monitor no longer runs at
// never adds one. Reads count a row as in use only while it is fresh
// (InUseWindow, or InUseIntervals of the monitor's interval when longer) and
// only for the locations the monitor runs at now (AssignedLocationsSQL); the
// rest of a monitor's rows are its change history, capped at HistoryCap.
//
// Cost per persisted monitor result (the ingest calls Observe for each, with
// metrics_data's top level parsed once):
//   - no certificate: one UPDATE that clears this location's pointer, which
//     matches no row unless the location had one;
//   - a certificate already recorded for this location within
//     RefreshInterval with the same chain: one read-only SELECT (two for a
//     worker that predates fingerprints, which first resolves the identity);
//   - otherwise (first sighting, stale, new location, changed chain): that
//     SELECT, the upsert and the pointer move, plus the derived-identity merge
//     and the history cap when a row was inserted: three to five statements;
//   - a domain snapshot: one upsert. Domain checks run at most hourly, so it
//     keeps its throttle in the upsert's WHERE.
//
// The statements are not one transaction: a failure between them heals at
// the location's next refresh. The ingest never lets an Observe error fail or
// retry a result.
package certinventory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/yassinebenameur/probara/shared/domainexpiry"
	"github.com/yassinebenameur/probara/shared/monitorstate"
	"github.com/yassinebenameur/probara/shared/tlscert"
)

const (
	// RefreshInterval is how stale last_seen_at may get before a repeat
	// sighting from a location already pointing at the row rewrites it.
	RefreshInterval = 5 * time.Minute
	// InUseWindow is how recent a certificate's last sighting must be for it
	// to count as in use, the alerter's tls_expiry freshness bound; a monitor
	// whose interval is longer gets InUseIntervals of its interval instead.
	InUseWindow    = 24 * time.Hour
	InUseIntervals = 3
	// HistoryCap is how many certificates a monitor keeps: the ones in use
	// plus the most recently seen earlier ones. A certificate still in use
	// is never dropped.
	HistoryCap = 20
	// derivedPrefix marks an identity built from issuer and serial; a real
	// fingerprint is bare hex, so the two can never collide.
	derivedPrefix = "issuer-serial:"
)

// DefaultFleet is the current_locations key of results that carry no
// location (the platform's own workers).
var DefaultFleet = uuid.Nil

// DB is what the inventory needs: *sql.DB and *db.Client satisfy it.
type DB interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// Observation is one persisted monitor result, as the ingest saw it.
type Observation struct {
	TenantID    uuid.UUID
	MonitorID   uuid.UUID
	LocationID  *uuid.UUID // nil: the default fleet
	Status      string     // the result's status (success, failure, …)
	MetricsData json.RawMessage
}

// statusSuccess is models.ResultStatusSuccess (shared/models imports nothing
// from here, but this package stays free of the wire models).
const statusSuccess = "success"

// AssignedLocationsSQL returns a uuid[] expression: the locations monitor
// monitorID (a SQL expression) runs at now, the scheduler's dispatch rule
// (monitorstate.SelectedLocationJoinSQL), or {DefaultFleet} when it has none
// and the platform fleet runs it.
func AssignedLocationsSQL(monitorID string) string {
	return fmt.Sprintf(`COALESCE(NULLIF(ARRAY(
		SELECT ml.location_id FROM monitor_locations ml
		%s
		WHERE ml.monitor_id = %s), '{}'::uuid[]), ARRAY['%s'::uuid])`, monitorstate.SelectedLocationJoinSQL, monitorID, DefaultFleet)
}

// InUseSinceSQL returns a timestamptz expression: the oldest last_seen_at
// that still counts as in use for a monitor of interval intervalSeconds (a
// SQL expression), max(InUseWindow, InUseIntervals × interval) ago.
func InUseSinceSQL(intervalSeconds string) string {
	return fmt.Sprintf(`NOW() - GREATEST(make_interval(secs => %d), make_interval(secs => %d * %s))`,
		int(InUseWindow.Seconds()), InUseIntervals, intervalSeconds)
}

// DerivedFingerprint is the identity of a certificate snapshot that carries
// no fingerprint (a worker that predates it): 'issuer-serial:' followed by
// the hex SHA-256 of issuer, LF, serial.
func DerivedFingerprint(issuer, serial string) string {
	sum := sha256.Sum256([]byte(issuer + "\n" + serial))
	return derivedPrefix + hex.EncodeToString(sum[:])
}

// Identity is a snapshot's inventory key: its fingerprint, else the derived
// key (derived true). ok is false when neither can be formed (no fingerprint
// and no serial number), and the snapshot is not inventoried.
func Identity(info *tlscert.Info) (fingerprint string, derived bool, ok bool) {
	if info == nil {
		return "", false, false
	}
	if fp := strings.ToLower(strings.TrimSpace(info.FingerprintSHA256)); fp != "" {
		return fp, false, true
	}
	if info.SerialNumber == "" {
		return "", false, false
	}
	return DerivedFingerprint(info.Issuer, info.SerialNumber), true, true
}

// Observe records what one persisted monitor result saw: its certificate
// (wherever shared/tlscert finds one) and its domain registration snapshot,
// or, without a certificate, that this location no longer sees one.
func Observe(ctx context.Context, db DB, obs Observation) error {
	var errs []error
	top := tlscert.TopLevel(obs.MetricsData)
	if cert := tlscert.ExtractTop(top); cert != nil {
		if err := observeCertificate(ctx, db, obs, cert); err != nil {
			errs = append(errs, fmt.Errorf("certificate: %w", err))
		}
	} else if err := clearLocation(ctx, db, obs); err != nil {
		errs = append(errs, fmt.Errorf("clear location: %w", err))
	}
	if reg := domainexpiry.ExtractTop(top); reg != nil {
		if err := observeDomain(ctx, db, obs, reg); err != nil {
			errs = append(errs, fmt.Errorf("domain registration: %w", err))
		}
	}
	return errors.Join(errs...)
}

func locationKey(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return DefaultFleet
	}
	return *id
}

// clean makes snapshot text storable: Postgres text refuses NUL and invalid
// UTF-8, and the strings come from the remote server's certificate or a
// registry answer.
func clean(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

func cleanAll(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		out = append(out, clean(s))
	}
	return out
}

// parseTime reads an RFC 3339 snapshot time; nil when absent or malformed.
func parseTime(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
}

func observeCertificate(ctx context.Context, db DB, obs Observation, cert *tlscert.Info) error {
	fingerprint, derived, ok := Identity(cert)
	if !ok {
		return nil
	}
	loc := locationKey(obs.LocationID)
	if derived {
		// An older worker's snapshot of a certificate the monitor already
		// has under its real fingerprint (a newer worker at another
		// location) is the same certificate.
		var existing string
		err := db.QueryRowContext(ctx, `
			SELECT fingerprint FROM monitor_certificates
			WHERE monitor_id = $1 AND issuer = $2 AND serial_number = $3
			ORDER BY fingerprint_derived, last_seen_at DESC
			LIMIT 1`, obs.MonitorID, clean(cert.Issuer), clean(cert.SerialNumber)).Scan(&existing)
		switch {
		case err == nil:
			fingerprint = existing
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("resolve identity: %w", err)
		}
	}

	notAfterChain := parseTime(cert.ChainNotAfter)
	// Read-only first: a repeat sighting (the common case) must not lock,
	// write or burn a transaction id. The same query refuses a late result
	// from a location the monitor no longer runs at.
	var assigned, fresh bool
	var inUseSince time.Time
	err := db.QueryRowContext(ctx, `
		SELECT $2::uuid = ANY(`+AssignedLocationsSQL("m.id")+`),
			COALESCE(mc.last_seen_at >= NOW() - make_interval(secs => $4)
				AND $2::uuid = ANY(mc.current_locations)
				AND NOT (`+chainChangedSQL("mc", "$5", "$6")+` AND `+chainWriterSQL("mc", "$2")+`), FALSE),
			`+InUseSinceSQL("m.interval_seconds")+`
		FROM monitors m
		LEFT JOIN monitor_certificates mc ON mc.monitor_id = m.id AND mc.fingerprint = $3
		WHERE m.id = $1 AND m.deleted_at IS NULL`,
		obs.MonitorID, loc, fingerprint, RefreshInterval.Seconds(), notAfterChain, clean(cert.ChainExpiringSubject),
	).Scan(&assigned, &fresh, &inUseSince)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // the monitor is gone
	}
	if err != nil {
		return fmt.Errorf("check: %w", err)
	}
	if !assigned || fresh {
		return nil
	}

	var inserted bool
	keep := keepStoredChainSQL("$15", "$17")
	err = db.QueryRowContext(ctx, `
		INSERT INTO monitor_certificates AS mc (
			tenant_id, monitor_id, fingerprint, fingerprint_derived, subject, issuer, serial_number, dns_names,
			not_before, not_after, chain_not_after, chain_expiring_subject, server_name,
			first_seen_at, last_seen_at, last_seen_location_id, current_locations
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW(), NOW(), $14, ARRAY[$15::uuid])
		ON CONFLICT (monitor_id, fingerprint) DO UPDATE SET
			last_seen_at = GREATEST(mc.last_seen_at, EXCLUDED.last_seen_at),
			-- The location whose chain is stored (chainWriterSQL).
			last_seen_location_id = CASE WHEN `+keep+` AND mc.chain_not_after IS NOT NULL
				THEN mc.last_seen_location_id ELSE EXCLUDED.last_seen_location_id END,
			current_locations = CASE WHEN $15::uuid = ANY(mc.current_locations)
				THEN mc.current_locations ELSE mc.current_locations || $15::uuid END,
			-- The leaf is the identity; the chain behind it can change (a new
			-- intermediate), and locations can be served different chains.
			-- See keepStoredChainSQL.
			chain_not_after = CASE WHEN `+keep+`
				THEN mc.chain_not_after ELSE EXCLUDED.chain_not_after END,
			chain_expiring_subject = CASE WHEN `+keep+`
				THEN mc.chain_expiring_subject ELSE EXCLUDED.chain_expiring_subject END,
			server_name = COALESCE(NULLIF(EXCLUDED.server_name, ''), mc.server_name)
		WHERE mc.last_seen_at < NOW() - make_interval(secs => $16)
		   OR NOT ($15::uuid = ANY(mc.current_locations))
		   OR (`+chainChangedSQL("mc", "EXCLUDED.chain_not_after", "EXCLUDED.chain_expiring_subject")+`
			AND `+chainWriterSQL("mc", "$15")+`)
		RETURNING (xmax = 0)`,
		obs.TenantID, obs.MonitorID, fingerprint, derived, clean(cert.Subject), clean(cert.Issuer), clean(cert.SerialNumber), pq.Array(cleanAll(cert.DNSNames)),
		parseTime(cert.NotBefore), parseTime(cert.NotAfter), notAfterChain, clean(cert.ChainExpiringSubject), clean(cert.ServerName),
		obs.LocationID, loc, RefreshInterval.Seconds(), inUseSince,
	).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // a concurrent sighting refreshed it first
	}
	if err != nil {
		return fmt.Errorf("upsert: %w", err)
	}

	if inserted && !derived {
		// The same certificate recorded before fingerprints existed: keep its
		// first sighting and the locations that saw it, drop the old key.
		if _, err := db.ExecContext(ctx, `
			WITH old AS (
				DELETE FROM monitor_certificates
				WHERE monitor_id = $1 AND fingerprint = $3 AND fingerprint_derived
				RETURNING first_seen_at, current_locations
			)
			UPDATE monitor_certificates mc
			SET first_seen_at = LEAST(mc.first_seen_at, old.first_seen_at),
			    current_locations = ARRAY(SELECT DISTINCT l FROM unnest(mc.current_locations || old.current_locations) l)
			FROM old
			WHERE mc.monitor_id = $1 AND mc.fingerprint = $2`,
			obs.MonitorID, fingerprint, DerivedFingerprint(cert.Issuer, cert.SerialNumber)); err != nil {
			return fmt.Errorf("merge derived identity: %w", err)
		}
	}

	// This location's latest sighting is this certificate now, and locations
	// the monitor no longer runs at lose their pointers, so a pointer left by
	// a deselected location cannot come back when the monitor returns there.
	if _, err := db.ExecContext(ctx, `
		WITH a AS (SELECT `+AssignedLocationsSQL("$1::uuid")+` AS assigned)
		UPDATE monitor_certificates mc
		SET current_locations = ARRAY(
			SELECT l FROM unnest(mc.current_locations) l
			WHERE l = ANY(a.assigned) AND (l <> $3::uuid OR mc.fingerprint = $2))
		FROM a
		WHERE mc.monitor_id = $1
		  AND EXISTS (SELECT 1 FROM unnest(mc.current_locations) l
			WHERE NOT (l = ANY(a.assigned)) OR (l = $3::uuid AND mc.fingerprint <> $2))`,
		obs.MonitorID, fingerprint, loc); err != nil {
		return fmt.Errorf("move location: %w", err)
	}

	if inserted {
		if _, err := db.ExecContext(ctx, `
			DELETE FROM monitor_certificates
			WHERE monitor_id = $1 AND cardinality(current_locations) = 0
			  AND id NOT IN (
				SELECT id FROM monitor_certificates
				WHERE monitor_id = $1
				ORDER BY cardinality(current_locations) > 0 DESC, last_seen_at DESC, first_seen_at DESC
				LIMIT $2)`, obs.MonitorID, HistoryCap); err != nil {
			return fmt.Errorf("cap history: %w", err)
		}
	}
	return nil
}

// chainChangedSQL is true when a snapshot's chain expiry (chainNotAfter,
// chainSubject: SQL expressions) differs from row alias's. A snapshot
// without chain data (an older worker) never counts as a change.
func chainChangedSQL(alias, chainNotAfter, chainSubject string) string {
	return fmt.Sprintf(`(%[2]s::timestamptz IS NOT NULL AND (%[1]s.chain_not_after IS DISTINCT FROM %[2]s::timestamptz
		OR %[1]s.chain_expiring_subject IS DISTINCT FROM %[3]s::text))`, alias, chainNotAfter, chainSubject)
}

// chainWriterSQL is true when location loc (a uuid SQL expression, the
// default fleet as DefaultFleet) is the one whose chain row alias stores:
// last_seen_location_id, which a write moves only when it stores its own
// chain (keepStoredChainSQL).
func chainWriterSQL(alias, loc string) string {
	return fmt.Sprintf(`COALESCE(%s.last_seen_location_id, '%s'::uuid) = %s::uuid`, alias, DefaultFleet, loc)
}

// keepStoredChainSQL is true when an upsert from location loc keeps the
// row's stored chain rather than the snapshot's (EXCLUDED). Locations can be
// served different chains for one leaf (a CDN, a load balancer half-way
// through an intermediate rollout), so the stored chain must not follow
// whichever location reported last:
//   - a chain-only difference reported by the location that wrote the stored
//     chain is a change, written at once and taken as is (the WHERE, with
//     chainWriterSQL);
//   - from another location it waits for the row's normal refresh
//     (RefreshInterval), and then the earlier of the two expiries is kept
//     while the stored chain is current: its writer still points at the row
//     and the row was seen within the in-use window (inUseSince, a
//     timestamptz SQL expression). Otherwise the snapshot's chain replaces
//     it.
//
// A snapshot without chain data (an older worker) always keeps the stored
// chain.
func keepStoredChainSQL(loc, inUseSince string) string {
	return fmt.Sprintf(`(EXCLUDED.chain_not_after IS NULL OR (NOT %[1]s
		AND mc.last_seen_at >= %[2]s::timestamptz
		AND COALESCE(mc.last_seen_location_id, '%[3]s'::uuid) = ANY(mc.current_locations)
		AND mc.chain_not_after IS NOT NULL AND mc.chain_not_after <= EXCLUDED.chain_not_after))`,
		chainWriterSQL("mc", loc), inUseSince, DefaultFleet)
}

// clearLocation drops this location's pointer from the monitor's
// certificates when the result says it sees none: a successful result
// without a certificate (TLS turned off, a plaintext fallback), or any result
// of a monitor whose type records no certificate (its type changed). A
// failed result of a TLS-capable type proves nothing (the server may be
// down) and keeps the pointer.
func clearLocation(ctx context.Context, db DB, obs Observation) error {
	_, err := db.ExecContext(ctx, `
		UPDATE monitor_certificates
		SET current_locations = array_remove(current_locations, $2::uuid)
		WHERE monitor_id = $1 AND $2::uuid = ANY(current_locations)
		  AND ($3 OR NOT EXISTS (SELECT 1 FROM monitors m WHERE m.id = $1 AND m.type = ANY($4)))`,
		obs.MonitorID, locationKey(obs.LocationID), obs.Status == statusSuccess, pq.Array(tlscert.Types()))
	return err
}

func observeDomain(ctx context.Context, db DB, obs Observation, reg *domainexpiry.Info) error {
	// A renewal is a known expiry replaced by another known expiry of the
	// same name; an unknown blip in between is not one, and a monitor moved
	// to another domain starts over.
	_, err := db.ExecContext(ctx, `
		INSERT INTO monitor_domain_registrations AS r (
			monitor_id, tenant_id, domain, registrar, expires_at, registered_at, registered,
			statuses, source, unknown_reason, last_seen_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
		ON CONFLICT (monitor_id) DO UPDATE SET
			previous_expires_at = CASE
				WHEN r.domain IS DISTINCT FROM EXCLUDED.domain THEN NULL
				WHEN r.expires_at IS NOT NULL AND EXCLUDED.expires_at IS NOT NULL AND r.expires_at <> EXCLUDED.expires_at THEN r.expires_at
				ELSE r.previous_expires_at END,
			expiry_changed_at = CASE
				WHEN r.domain IS DISTINCT FROM EXCLUDED.domain THEN NULL
				WHEN r.expires_at IS NOT NULL AND EXCLUDED.expires_at IS NOT NULL AND r.expires_at <> EXCLUDED.expires_at THEN NOW()
				ELSE r.expiry_changed_at END,
			domain = EXCLUDED.domain,
			registrar = EXCLUDED.registrar,
			expires_at = EXCLUDED.expires_at,
			registered_at = EXCLUDED.registered_at,
			registered = EXCLUDED.registered,
			statuses = EXCLUDED.statuses,
			source = EXCLUDED.source,
			unknown_reason = EXCLUDED.unknown_reason,
			last_seen_at = NOW()
		WHERE r.last_seen_at < NOW() - make_interval(secs => $11)
		   OR r.domain IS DISTINCT FROM EXCLUDED.domain
		   OR r.registrar IS DISTINCT FROM EXCLUDED.registrar
		   OR r.expires_at IS DISTINCT FROM EXCLUDED.expires_at
		   OR r.registered_at IS DISTINCT FROM EXCLUDED.registered_at
		   OR r.registered IS DISTINCT FROM EXCLUDED.registered
		   OR r.statuses IS DISTINCT FROM EXCLUDED.statuses
		   OR r.source IS DISTINCT FROM EXCLUDED.source
		   OR r.unknown_reason IS DISTINCT FROM EXCLUDED.unknown_reason`,
		obs.MonitorID, obs.TenantID, clean(reg.Domain), clean(reg.Registrar), parseTime(reg.ExpiresAt), parseTime(reg.RegisteredAt), reg.Registered,
		pq.Array(cleanAll(reg.Statuses)), clean(reg.Source), clean(reg.UnknownReason), RefreshInterval.Seconds())
	if err != nil {
		return fmt.Errorf("upsert: %w", err)
	}
	return nil
}
