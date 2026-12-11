-- Certificate and domain inventory, written only by the scheduler's result
-- ingest through shared/certinventory (never by the API) from what checks
-- already record in check_results.metrics_data: the certificate snapshot
-- shared/tlscert locates (MetricsPaths) and the domain check's registration
-- snapshot (shared/domainexpiry). Both go with their monitor and workspace.

-- One row per certificate a monitor has seen. The identity is the leaf's
-- SHA-256 fingerprint; a snapshot from a worker that predates fingerprints is
-- keyed 'issuer-serial:' || sha256(issuer || LF || serial) and flagged
-- fingerprint_derived (certinventory.DerivedFingerprint is the Go twin, and a
-- fingerprinted sighting of the same certificate later replaces the row).
-- current_locations lists the locations whose latest sighting is this
-- certificate (the default fleet as the nil UUID): a row with one is in use,
-- the rest is the monitor's change history, capped by the writer.
CREATE TABLE monitor_certificates (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    monitor_id UUID NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL,
    fingerprint_derived BOOLEAN NOT NULL DEFAULT FALSE,
    subject TEXT NOT NULL DEFAULT '',
    issuer TEXT NOT NULL DEFAULT '',
    serial_number TEXT NOT NULL DEFAULT '',
    dns_names TEXT[] NOT NULL DEFAULT '{}',
    not_before TIMESTAMPTZ,
    not_after TIMESTAMPTZ,
    -- The earliest expiry across the presented chain (tlscert.Expiry); NULL
    -- for snapshots recorded before chain capture, which fall back to
    -- not_after.
    chain_not_after TIMESTAMPTZ,
    chain_expiring_subject TEXT NOT NULL DEFAULT '',
    server_name TEXT NOT NULL DEFAULT '',
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Refreshed at most every few minutes (certinventory.RefreshInterval).
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_location_id UUID REFERENCES locations(id) ON DELETE SET NULL,
    current_locations UUID[] NOT NULL DEFAULT '{}',
    CONSTRAINT monitor_certificates_identity UNIQUE (monitor_id, fingerprint)
);

CREATE INDEX idx_monitor_certificates_tenant ON monitor_certificates (tenant_id);

-- One row per domain monitor: its latest registration snapshot.
-- previous_expires_at and expiry_changed_at are set when a known expiry
-- changes to another known expiry (a renewal, or a registry correction).
CREATE TABLE monitor_domain_registrations (
    monitor_id UUID PRIMARY KEY REFERENCES monitors(id) ON DELETE CASCADE,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    domain TEXT NOT NULL DEFAULT '',
    registrar TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ,
    registered_at TIMESTAMPTZ,
    -- TRUE: a registry holds the name; FALSE: it reported the name as not
    -- registered; NULL: no registry answered.
    registered BOOLEAN,
    statuses TEXT[] NOT NULL DEFAULT '{}',
    source TEXT NOT NULL DEFAULT '',
    unknown_reason TEXT NOT NULL DEFAULT '',
    previous_expires_at TIMESTAMPTZ,
    expiry_changed_at TIMESTAMPTZ,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_monitor_domain_registrations_tenant ON monitor_domain_registrations (tenant_id);

-- DDL only, never a backfill: golang-migrate runs this file as one
-- transaction, and CREATE TABLE ... REFERENCES monitors holds a
-- ShareRowExclusive lock on monitors until it commits. Any DML here would
-- hold that lock while taking FOR KEY SHARE on monitor rows, which deadlocks
-- with the ingest (FOR UPDATE on a monitor row, then UPDATE monitors).
-- Certificates appear as each monitor next runs; domain registrations are
-- backfilled by 000126, in a transaction of its own that takes row locks only.
-- TestCertificateInventoryMigrationHasNoDML pins this.
