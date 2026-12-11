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
// Each location's latest sighting is tracked in current_locations (the
// default fleet as DefaultFleet), because locations can legitimately see
// different certificates (a CDN, a regional endpoint). A row with a current
// location is in use; the rest of a monitor's rows are its change history,
// capped at HistoryCap.
//
// The writes stay off the ingest's critical path: a repeat sighting refreshes
// last_seen_at only once it is RefreshInterval old (decided in the UPDATE's
// WHERE, so the common case touches no row), and the follow-up statements
// (moving a location's pointer, merging, capping) run only when a row was
// inserted or refreshed. They are not one transaction: a failure between them
// heals at the location's next refresh. The ingest never lets an Observe
// error fail or retry a result.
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
	"github.com/yassinebenameur/probara/shared/tlscert"
)

const (
	// RefreshInterval is how stale last_seen_at may get before a repeat
	// sighting from a location already pointing at the row rewrites it.
	RefreshInterval = 5 * time.Minute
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
	MetricsData json.RawMessage
}

// DerivedFingerprint is the identity of a certificate snapshot that carries
// no fingerprint (a worker that predates it). Migration 000125's backfill
// builds the same key in SQL ('issuer-serial:' || sha256(issuer || LF ||
// serial)); TestDerivedFingerprintMatchesMigration pins the pair.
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
// (wherever shared/tlscert finds one) and its domain registration snapshot.
// Results without either cost nothing beyond decoding.
func Observe(ctx context.Context, db DB, obs Observation) error {
	var errs []error
	if cert := tlscert.Extract(obs.MetricsData); cert != nil {
		if err := observeCertificate(ctx, db, obs, cert); err != nil {
			errs = append(errs, fmt.Errorf("certificate: %w", err))
		}
	}
	if reg := domainexpiry.Extract(obs.MetricsData); reg != nil {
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

	var inserted bool
	err := db.QueryRowContext(ctx, `
		INSERT INTO monitor_certificates AS mc (
			tenant_id, monitor_id, fingerprint, fingerprint_derived, subject, issuer, serial_number, dns_names,
			not_before, not_after, chain_not_after, chain_expiring_subject, server_name,
			first_seen_at, last_seen_at, last_seen_location_id, current_locations
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW(), NOW(), $14, ARRAY[$15::uuid])
		ON CONFLICT (monitor_id, fingerprint) DO UPDATE SET
			last_seen_at = GREATEST(mc.last_seen_at, EXCLUDED.last_seen_at),
			last_seen_location_id = EXCLUDED.last_seen_location_id,
			current_locations = CASE WHEN $15::uuid = ANY(mc.current_locations)
				THEN mc.current_locations ELSE mc.current_locations || $15::uuid END
		WHERE mc.last_seen_at < NOW() - make_interval(secs => $16)
		   OR NOT ($15::uuid = ANY(mc.current_locations))
		RETURNING (xmax = 0)`,
		obs.TenantID, obs.MonitorID, fingerprint, derived, clean(cert.Subject), clean(cert.Issuer), clean(cert.SerialNumber), pq.Array(cleanAll(cert.DNSNames)),
		parseTime(cert.NotBefore), parseTime(cert.NotAfter), parseTime(cert.ChainNotAfter), clean(cert.ChainExpiringSubject), clean(cert.ServerName),
		obs.LocationID, loc, RefreshInterval.Seconds(),
	).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // a recent repeat sighting: nothing to do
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

	// This location's latest sighting is this certificate now.
	if _, err := db.ExecContext(ctx, `
		UPDATE monitor_certificates
		SET current_locations = array_remove(current_locations, $3::uuid)
		WHERE monitor_id = $1 AND fingerprint <> $2 AND $3::uuid = ANY(current_locations)`,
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
