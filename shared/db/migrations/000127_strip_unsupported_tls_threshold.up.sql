-- Strip tls_min_days_valid from monitors of the certificate-recording types
-- that have no certificate expiry alert. The API now refuses the key on them
-- (api/internal/validation, tls_expiry.go) and the alerter evaluates only
-- tlscert.ExpiryAlertTypes, but configs saved before then may still carry it;
-- every save re-validates the submitted config, so such a monitor could not
-- be edited until the key was removed.
--
-- The types are listed literally: they are tlscert.Types() minus
-- tlscert.ExpiryAlertTypes (shared/tlscert/tlscert.go) as of this migration.
-- A type added to either list later is not covered here, and does not need
-- to be: the validator has refused the key on it from the start.
--
-- Rows lock in monitor id order, the order multi-monitor API saves take.
-- Idempotent: a second run matches no row.
UPDATE monitors m
SET config = m.config - 'tls_min_days_valid'
FROM (
    SELECT id FROM monitors
    WHERE type IN ('grpc', 'websocket', 'postgres', 'mysql', 'mongodb', 'rabbitmq', 'mssql', 'redis')
      AND config ? 'tls_min_days_valid'
    ORDER BY id
    FOR UPDATE
) s
WHERE m.id = s.id;
