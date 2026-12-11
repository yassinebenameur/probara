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

-- Backfill, so the inventory is not empty until every monitor has run again.
-- Before this release only http, sip and tcp recorded certificates; each such
-- monitor that uses TLS contributes its newest certificate of the last 24
-- hours, found by one LATERAL probe per monitor down
-- idx_check_results_monitor_id_created_at (the alerter's tls_expiry read; a
-- DISTINCT ON over many monitors would sort their whole history). The rows
-- carry no fingerprint, so they take the derived identity.
WITH latest AS (
    SELECT m.tenant_id, m.id AS monitor_id, cr.location_id, cr.created_at, cr.cert
    FROM monitors m
    CROSS JOIN LATERAL (
        SELECT c.location_id, c.created_at,
            COALESCE(
                CASE WHEN jsonb_typeof(c.metrics_data #> '{http,tls}') = 'object' THEN c.metrics_data #> '{http,tls}' END,
                CASE WHEN jsonb_typeof(c.metrics_data #> '{sip,tls}') = 'object' THEN c.metrics_data #> '{sip,tls}' END,
                CASE WHEN jsonb_typeof(c.metrics_data #> '{tcp,tls}') = 'object' THEN c.metrics_data #> '{tcp,tls}' END
            ) AS cert
        FROM check_results c
        WHERE c.monitor_id = m.id
          AND c.result_source = 'monitor'
          AND c.created_at > NOW() - INTERVAL '24 hours'
          AND COALESCE(
                CASE WHEN jsonb_typeof(c.metrics_data #> '{http,tls}') = 'object' THEN c.metrics_data #> '{http,tls}' END,
                CASE WHEN jsonb_typeof(c.metrics_data #> '{sip,tls}') = 'object' THEN c.metrics_data #> '{sip,tls}' END,
                CASE WHEN jsonb_typeof(c.metrics_data #> '{tcp,tls}') = 'object' THEN c.metrics_data #> '{tcp,tls}' END
              ) IS NOT NULL
        ORDER BY c.created_at DESC
        LIMIT 1
    ) cr
    WHERE m.deleted_at IS NULL
      AND EXISTS (SELECT 1 FROM tenants t WHERE t.id = m.tenant_id AND t.deleted_at IS NULL)
      AND (
            (m.type = 'http' AND m.config ->> 'url' ILIKE 'https://%')
         OR (m.type = 'sip' AND m.config ->> 'transport' = 'tls')
         OR (m.type = 'tcp' AND m.config ->> 'use_tls' = 'true')
      )
), snapshot AS (
    SELECT tenant_id, monitor_id, location_id, created_at,
        COALESCE(cert ->> 'issuer', '') AS issuer,
        COALESCE(cert ->> 'serial_number', '') AS serial_number,
        COALESCE(cert ->> 'subject', '') AS subject,
        COALESCE(cert ->> 'server_name', '') AS server_name,
        COALESCE(cert ->> 'chain_expiring_subject', '') AS chain_expiring_subject,
        CASE WHEN jsonb_typeof(cert -> 'dns_names') = 'array'
             THEN ARRAY(SELECT jsonb_array_elements_text(cert -> 'dns_names')) ELSE '{}'::text[] END AS dns_names,
        CASE WHEN cert ->> 'not_before' ~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}' THEN (cert ->> 'not_before')::timestamptz END AS not_before,
        CASE WHEN cert ->> 'not_after' ~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}' THEN (cert ->> 'not_after')::timestamptz END AS not_after,
        CASE WHEN cert ->> 'chain_not_after' ~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}' THEN (cert ->> 'chain_not_after')::timestamptz END AS chain_not_after
    FROM latest
)
INSERT INTO monitor_certificates (
    tenant_id, monitor_id, fingerprint, fingerprint_derived, subject, issuer, serial_number, dns_names,
    not_before, not_after, chain_not_after, chain_expiring_subject, server_name,
    first_seen_at, last_seen_at, last_seen_location_id, current_locations
)
SELECT tenant_id, monitor_id,
    'issuer-serial:' || encode(sha256(convert_to(issuer || E'\n' || serial_number, 'UTF8')), 'hex'),
    TRUE, subject, issuer, serial_number, dns_names,
    not_before, not_after, chain_not_after, chain_expiring_subject, server_name,
    created_at, created_at, location_id,
    ARRAY[COALESCE(location_id, '00000000-0000-0000-0000-000000000000'::uuid)]
FROM snapshot
WHERE serial_number <> ''
ON CONFLICT (monitor_id, fingerprint) DO NOTHING;

-- Domain monitors run at most hourly, so their newest result with a
-- registration snapshot is near the top of the same index.
INSERT INTO monitor_domain_registrations (
    monitor_id, tenant_id, domain, registrar, expires_at, registered_at, registered,
    statuses, source, unknown_reason, last_seen_at
)
SELECT m.id, m.tenant_id,
    COALESCE(d.obj ->> 'domain', ''),
    COALESCE(d.obj ->> 'registrar', ''),
    CASE WHEN d.obj ->> 'expires_at' ~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}' THEN (d.obj ->> 'expires_at')::timestamptz END,
    CASE WHEN d.obj ->> 'registered_at' ~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}' THEN (d.obj ->> 'registered_at')::timestamptz END,
    CASE WHEN jsonb_typeof(d.obj -> 'registered') = 'boolean' THEN (d.obj ->> 'registered')::boolean END,
    CASE WHEN jsonb_typeof(d.obj -> 'statuses') = 'array'
         THEN ARRAY(SELECT jsonb_array_elements_text(d.obj -> 'statuses')) ELSE '{}'::text[] END,
    COALESCE(d.obj ->> 'source', ''),
    COALESCE(d.obj ->> 'unknown_reason', ''),
    d.created_at
FROM monitors m
CROSS JOIN LATERAL (
    SELECT c.created_at, c.metrics_data -> 'domain' AS obj
    FROM check_results c
    WHERE c.monitor_id = m.id
      AND c.result_source = 'monitor'
      AND jsonb_typeof(c.metrics_data -> 'domain') = 'object'
    ORDER BY c.created_at DESC
    LIMIT 1
) d
WHERE m.deleted_at IS NULL
  AND m.type = 'domain'
  AND EXISTS (SELECT 1 FROM tenants t WHERE t.id = m.tenant_id AND t.deleted_at IS NULL)
ON CONFLICT (monitor_id) DO NOTHING;
