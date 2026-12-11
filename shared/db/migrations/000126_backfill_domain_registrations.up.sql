-- Backfill the domain inventory (monitor_domain_registrations, 000125) from
-- each domain monitor's newest registration snapshot, so the Domains tab is
-- not empty for up to a day (domain monitors run at most hourly, usually
-- daily). Certificates are not backfilled: every TLS monitor refills its own
-- at its next check.
--
-- Kept apart from 000125's DDL on purpose: this transaction takes only row
-- locks (FOR KEY SHARE on the domain monitors through the foreign key), never
-- a table lock on monitors, so it cannot deadlock with the ingest.
--
-- One LATERAL probe per domain monitor down
-- idx_check_results_monitor_id_created_at, bounded to the raw retention
-- (monitorstate.CheckResultsRawRetentionDays, 30 days); a DISTINCT ON over
-- every monitor would sort their whole history. Idempotent: a monitor whose
-- registration the ingest already wrote keeps it.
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
      AND c.created_at > NOW() - INTERVAL '30 days'
      AND c.result_source = 'monitor'
      AND jsonb_typeof(c.metrics_data -> 'domain') = 'object'
    ORDER BY c.created_at DESC
    LIMIT 1
) d
WHERE m.deleted_at IS NULL
  AND m.type = 'domain'
  AND EXISTS (SELECT 1 FROM tenants t WHERE t.id = m.tenant_id AND t.deleted_at IS NULL)
-- Rows lock in monitor id order, the order multi-monitor API saves take.
ORDER BY m.id
ON CONFLICT (monitor_id) DO NOTHING;
