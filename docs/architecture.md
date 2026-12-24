# Architecture

Probara is a Go monorepo with independently deployed API, scheduler, worker,
alerter, and public status-page services. PostgreSQL is the source of truth;
NATS JetStream transports durable work, while core NATS distributes live
updates. The authenticated Next.js application (`web/`) and static product
website (`website/`) are separate applications.

## Service responsibilities

| Component | Responsibilities | Data access |
|---|---|---|
| `api/` | Tenant-scoped monitor CRUD, sessions/OIDC/RBAC, API keys, imports, incidents, maintenance, SLA definitions and reports (live, issued, PDF/CSV) and their scheduled emails (background report runner), notification configuration, templates, locations, push and OTLP ingestion, Kubernetes discovery inventory and coverage; the MCP endpoint and its OAuth authorization server (tools re-dispatched through the REST router) | PostgreSQL and NATS |
| `scheduler/` | Claim due monitors, publish check jobs, detect missing passive reports, schedule mesh probes, maintain rollups, retention, and soft-delete purging (deleted monitors and deleted workspaces); roll repeating maintenance occurrences forward to their horizon | PostgreSQL and NATS |
| `scheduler/internal/ingest/` | Persist results idempotently; advance location/quorum and monitor state; update timelines, metrics, and dirty rollup buckets; record certificates and domain registrations in the inventory (`shared/certinventory`, best effort); publish live changes | Runs in the scheduler process; PostgreSQL and NATS |
| `worker/` | Execute registered checkers and publish results; private workers report liveness and answer mesh probes | Check execution requires NATS, not PostgreSQL. Optional notification and AI consumers, and the AI triage relay, also use PostgreSQL (platform workers only) |
| `alerter/` | Derive group health; evaluate availability, latency anomalies, host metrics, TLS expiry, domain expiry, mesh, and offline-location alerts; apply routing, escalation, maintenance, and dependency suppression | PostgreSQL, NATS, and synchronous notification providers when configured |
| `status-page/` | Render public pages, incidents, uptime, templates and live updates; manage browser push subscriptions and delivery; enforce page visibility (password and kiosk-token hashes are written by the API, read here); forward email subscription requests to the API, which stores subscribers | PostgreSQL reads and subscription/delivery writes; NATS; the API's public subscriber routes |
| `ai-service/` | Local CPU inference (Python, FastAPI) for incident analysis, automatic alert triage and dependency suggestions: authenticated `/v1/decisions` returning probabilities over the closed choices in `shared/ai/catalogue.json`; bundled fine-tuned Laya head, offline | None: no PostgreSQL, NATS or egress. Called only by the API and the database-connected worker |
| `cmd/discovery-collector` | Namespaced read-only Kubernetes inventory collection; complete snapshot uploads | Kubernetes API reads; HTTPS to Probara only |
| `web/` | Authenticated operator UI and `/api` proxy, including cookies and SSE streams; the MCP OAuth consent screen and the root `/.well-known/` discovery proxy | Go API |
| `website/` | Statically exported public product website and documentation | No application database |

Worker checkers include HTTP, ping, DNS, TCP, UDP (request/reply), NTP (an
in-house SNTP client), gRPC, SIP (OPTIONS/REGISTER
probes and INVITE test calls, the one side-effecting checker), synthetic
API/browser, Redis, PostgreSQL, MongoDB, RabbitMQ, MySQL, WebSocket, and mail
server (SMTP, IMAP, POP3: greeting, STARTTLS or TLS, optional login, never a
message) checks, and domain registration lookups (RDAP with a WHOIS fallback, `shared/domainexpiry`,
whose server list ships embedded so private locations need no route to IANA).
A test call with `call.media` also sends UDP RTP and RTCP during its hold to
the address the far end's SDP answer chose, vetted by
`netguard.Policy.AllowsServerChosen`; its measurement rides inside the
result's `metrics_data`, so no message, ingest or schema contract changes. `agent`,
`push`, and `group` monitors are passive and are not dispatched as worker checks.

Host monitoring uses **probara-collector**, an OpenTelemetry Collector
distribution defined by the OCB manifest in `collector/`. Collectors send OTLP
metrics to the API at `/api/v1/otlp/v1/metrics`; there is no custom host-agent
implementation in this repository. The retired custom-agent push,
`POST /api/v1/agent/metrics`, stays routed only as a `410 Gone` tombstone that
names the OTLP endpoint; it reads no body and writes nothing.

## Messaging contracts

The following are defaults; consult `shared/config/` (`config_<service>.go`) and the deployed
values for overrides.

| Purpose | Transport / stream | Subject |
|---|---|---|
| Scheduled checks | JetStream `CHECK_JOBS` | `check.jobs`, with location-specific subjects |
| Worker results | JetStream `CHECK_RESULTS` | `check.results`, with `.loc.<location-id>` variants |
| Alert events | JetStream `ALERTS` | `alerts.*` |
| Optional asynchronous notification delivery | JetStream `NOTIFICATIONS` | `alerts.dispatch.<plugin-type>` |
| Incident AI analysis (enabled by default) | JetStream `AI_RCA` | `ai.rca.jobs` |
| Automatic alert triage (worker-internal, never changes paging; 1 h max age, 30 min duplicate window, durable `ai-triage-workers`) | JetStream `AI_TRIAGE` | `ai.triage.jobs` |
| Status-page/live monitor updates | Core NATS | `statuspage.updates` |

```mermaid
flowchart LR
    API[Go API] --> DB[(PostgreSQL)]
    Scheduler[Scheduler] --> Jobs[CHECK_JOBS]
    Jobs --> Worker[Check workers]
    Worker --> Results[CHECK_RESULTS]
    Results --> Ingest[Scheduler ingest]
    Ingest --> DB
    DB --> Alerter[Alerter]
    Alerter --> Notify[Notification providers / NOTIFICATIONS]
    Ingest --> Live[Core NATS live updates]
    Live --> Status[Public status pages]
    DB --> Status
```

The scheduler claims due monitors using transactions and `FOR UPDATE SKIP
LOCKED`, allowing multiple scheduler replicas. Result ingestion deduplicates
deliveries and preserves evidence ordering; late checks remain in history
without moving the current state backwards. See [state semantics](state-semantics.md)
for transition, quorum, freshness, and availability rules.

Check jobs are at-least-once: a delivery that is NAKed or outlives the
consumer's 30s AckWait is redelivered (3 deliveries at most). The worker calls
`InProgress` every 10s while a check and its publish run (bounded at the
check's timeout plus 30s), so a long check is not redelivered to a second
worker mid-run. Checks whose checker implements `SideEffectingChecker`
(`worker/internal/worker/checker.go`) for their config are at-most-once
instead: a redelivered job is acked without running or publishing
(`probara_worker_side_effect_redelivery_skipped_total{type}`), and a failed
result publish is retried in place (1s, 2s, 4s) and then dropped
(`probara_worker_side_effect_result_abandoned_total{type}`), never NAKed. A
lost sample reads as missing evidence; a repeated side effect cannot be undone.
A side-effecting check cut short by the worker's own shutdown (an INVITE test
call during a deploy) still tears its call down, then is acked and publishes
nothing (`CheckResult.Interrupted`,
`probara_worker_side_effect_result_interrupted_total{type}`): a gap, never a
recorded failure. On the dispatch side, every scheduled job carries a `Nats-Msg-Id` per
(monitor, location, due slot) (`checkJobMsgID`, `scheduler.go`): a dispatch
retried for the same slot (a lost PubAck, or a failed reschedule that rolls the
batch back) is absorbed by the stream's 2-minute duplicate window, so
side-effecting checks are at-most-once across redelivery and dispatch retries
alike. Run-now publishes without one: it is a deliberate manual trigger.

Status page custom domains (`shared/pagedomains`) are written and verified
by the API only: its domain runner, which every replica runs, claims due
`status_page_domains` rows with `FOR UPDATE SKIP LOCKED` and a lease, checks
their TXT and CNAME records with DNS lookups only, and publishes
`status_page_domains_changed` on `statuspage.updates` when a domain starts or
stops being served. The status-page service holds the verified domains in an
in-memory table (one read query, reloaded on that event, on page updates, and
every 30 s) and rewrites a request on a verified custom domain onto its
page's slug paths before any route, so the visibility gate covers it; the
platform routes answer only on platform hosts (`STATUS_PAGE_BASE_URL`,
`STATUS_PAGE_PLATFORM_HOSTS`) and internal names, and every other host gets
not found. Correctness never depends on the event, which only shortens the
delay. A hostname is verified for one page at most; unverified claims
coexist and the first to verify supersedes the rest.

Private-location workers use location-scoped broker credentials and encrypted
monitor configurations. The platform validates location result provenance
before persistence. These workers do not receive the database connection or
the platform encryption key. They dial the broker over `tls://` on 4222 or
`wss://` on 443 (the broker's websocket listener, port 8443 behind an HTTPS
ingress or proxy); both listeners share the same auth callout. See
[worker authentication](location-worker-auth.md).

## Alert lifecycle and delivery

The alerter evaluates database state periodically. Availability outages have
one open alert per monitor and kind, enforced by a partial unique index.
Routing comes from monitor overrides or workspace defaults; maintenance,
group rollup, and dependency suppression determine which channels may fire.
Escalation delays and reminders are tracked per alert/channel.

An acknowledged or snoozed open alert is muted: it sends no reminder and no
escalation page that had not fired yet. Its resolve, the `acknowledged` event
to paging channels already paged and the `suspected_cause` follow-up still go
out. The mute is defined once in `shared/alertrouting` (`mute.go`:
`MutedPredicate`, `MuteHolds`, `DispatchResumedAtExpr`) and checked three
times: the alerter's pre-filter (`openAlertEventDue`, lifecycle, mesh and
offline-location dispatch), its claim (`deliverNotification`, under the alert row's
`FOR SHARE` lock), and the async worker (`eventSuperseded`, same lock), which
drops a page or reminder queued before the ack or snooze and hands a page's
claim back when it provably reached nobody: the worker writes a page attempt
marker into the recipient ledger before the send and clears it only when the
plugin's error proves nothing was accepted (`plugin.IsNotDelivered`). The
dispatch message id is the idempotency key plus what identifies the claimed
occurrence (`dispatchRound`: the alert's resume clock for a page, the round
for a reminder, the acknowledgement time for an ack), so a publish whose
claim rolled back is collapsed by JetStream on retry, while a re-page after
an unacknowledge or snooze end gets a new id.
Unacknowledge (`unacknowledged_at`) and the end of a snooze (`snoozed_until`,
migration 000101) restart the escalation-delay and reminder clocks.
`first_acknowledged_at` (migration 000102) keeps the first acknowledgement
for SLA time to acknowledge; `snoozed_at` / `snoozed_by_user_id` record the
running snooze for display.

Monitor-less alerts route to the tenant defaults through
`alertrouting.TenantTargetsSQL`: mesh edges, and `location_offline` (rule
S-F6 in [state semantics](state-semantics.md)), one alert per check location
that reported within 7 days and has sent no heartbeat for 180 seconds. The
alerter reads `locations.last_seen_at`, which the scheduler's heartbeat
consumer writes, so it holds the locations that went quiet together with the
installation's newest heartbeat (that path or the database is at fault, not
every site) for up to 15 minutes, and opens none after its own restart until
a heartbeat lands later than its start. From the moment a location misses its
one-minute connected window its mesh edges stay open but do not dispatch
(`SuppressedByOfflineLocationPredicate`) while its alert is about to open or
open; the location's alert is the page. The alerter exports the bounded
gauges `probara_alerter_locations{state}`,
`probara_alerter_location_offline_guard{reason}` and
`probara_alerter_location_offline_guard_limit_seconds{reason}`.

Relapse reopen (off unless a workspace sets `alert_reopen_cooldown_minutes`,
migration 000105; rule in `shared/alertrouting/relapse.go`): every alert
kind's opener (availability, latency, host metric, TLS and domain expiry,
mesh edge, offline location) first tries `reopenRecentAlertTx`
(`alerter/internal/alerter/relapse.go`), one guarded UPDATE that reopens the
subject's latest alert when the alerter resolved it because its condition
cleared (`auto_resolved`, set by `resolveAlert` only on the recovery paths;
never for a paused, disabled or deleted subject, a removed rule, stale
readings, or a domain alert changing form) within the cooldown:
`relapse_count` + 1, `reopened_at`, a row in `alert_relapses`, the episode's
acknowledgement, snooze and `resolve_reason` cleared (`first_acknowledged_at`
kept). It waits at most `reopenLockTimeout` (1 s) for row locks and otherwise
retries next tick; only when it finds nothing does the opener INSERT, and the
one-open-alert indexes make the pair race-safe across replicas. A reopen is
published to the alert stream as `created` with the relapse count and adds an
"Alert relapsed" entry to linked open incidents; it never touches state
intervals or downtime. Each reopen is a paging episode: `reopened_at`
restarts the delay and reminder clocks (`DispatchResumedAtExpr`), each route
records the episode of its last page (`paged_relapse`), a route last paged in
an earlier episode is due one `relapsed` claim (sent to plugins as `created`
with `relapse_notice`), and the episode is part of the recipient-ledger key,
the idempotency key and so the dispatch message id (the relapse notice's
`dispatchRound` is its own, prefixed `relapsed:`). PagerDuty and Opsgenie key
incidents per episode, so the relapse notice closes the route's previous
incident and opens a new one; what is open is the episode of the last page
actually delivered (`delivered_relapse`, written after the send), which
resolves and acknowledgements target, and a relapse notice that is dropped
or fails for good still sends that close. `resolved_at` is the database
clock on every resolve path, the clock of the reopen window. Both the alerter claim and the async worker
hold the alert row `FOR SHARE` for every event, resolves included; a
resolve still queued while the alert is open again is dropped (paging
channels excepted) and handed back to `created` when no attempt marker or
recipient says it may have reached anyone (the worker marks resolves and
relapse notices as it marks pages, under their episode's ledger key), and
once the alert has recovered again a queued resolve of any episode is
delivered.

Group state is derived from enabled, nondeleted leaf descendants in one
evaluation, including nested groups. No participating leaves means unknown.
An empty group's old availability alert is resolved; group timeline integration
remains a separate limitation documented in the state specification.

Notification claims are serialized in PostgreSQL. One-shot advisory events
(`acknowledged` to paging channels, `suspected_cause` to paged chat, email, SMS
and webhook channels) claim their own columns and never move reminder timing.
Failed recovery delivery
is retried from durable resolved-alert and channel-state records, including
after an alerter restart. Optional worker dispatch uses delayed retries and
an acknowledgement timeout longer than the delivery deadline. Delivery to
external providers is not an exactly-once transaction: a provider can accept
a message before a client timeout or process failure. Receivers should use
idempotency where supported. A channel that sends to several recipients one
by one (SMS) records each accepted recipient in
`alert_notification_recipient_deliveries` (migration 000097), outside the
claim, so a retry on any replica or worker reaches only the rest; the
dispatch envelope's `delivery_key` names the event (and reminder round) those
rows belong to.

The notification delivery history, `alert_notification_deliveries`
(migration 000107), has one writer package, `shared/notifications/deliverylog`,
and three callers: the alerter's `deliverNotification` (synchronous sends; in
the claim transaction when the claim commits, through the pool after it rolls
back), the worker's notification consumer (every attempt and every event it
drops; through the pool, except the muted drop and the relapse-superseded
resolve drop, which commit with their claim release), and the API's channel
test send. A relapse notice is recorded as event `relapsed`. Errors are sanitized and
recipients masked before they are written. The API reads it per alert and per
channel; the scheduler's retention cleanup deletes rows older than 90 days.

Pages (created and reminder notifications) on chat, email, SMS and webhook
channels carry a signed acknowledge link minted where they are sent (alerter,
worker; API test sends never). Paging channels do not. It opens the operator UI's `/alert-action` page, which calls the
API's public `/api/v1/alert-actions/acknowledge` (GET describes, POST
acknowledges through the alerts service). The token is stateless
(`shared/actionlink`, keyed from `PROBARA_SECRETS_KEY`), so the API needs no
shared state with the senders beyond that keyring.

## Storage and maintenance

Migrations live in `shared/db/migrations/`. The database stores tenants,
monitors, raw results, per-location state, state intervals, incidents, alert
delivery state, OTLP series/samples, and hourly/daily rollups.

Retention and rollup maintenance hold PostgreSQL session advisory locks on
dedicated connections, releasing the same session when a run ends. Retention
works in bounded batches; expired data remaining after a run keeps cleanup
eligible for subsequent passes. Backlog gauges expose affected tenant counts
and the oldest expired timestamp without scanning every expired row.

Maintenance coverage is read from materialized occurrences
(`maintenance_window_occurrences`) through `shared/maintenance`, never from a
window's own times (state semantics S-M5). The API writes a window's
occurrences up to a 35-day horizon in the transaction that saves it; the
scheduler's hourly roll (`maintenance_occurrences.go`, under its own session
advisory lock, locking each window row as API edits do) keeps every
repeating window materialized that far ahead. Started occurrences are kept as
history and never rewritten.

Deleting a workspace (tenant) is a soft delete: the API stamps
`tenants.deleted_at` (superadmins only), and from that commit every service
refuses the workspace where it resolves or iterates tenants, through the one
predicate `shared/tenancy.LiveTenantSQL` (credential lookups, the status-page
read path, scheduler dispatch/watchdog/mesh/maintenance roll, the check-result
insert, every alerter evaluator and the notification claim, the worker's
channel load and AI eligibility). Its open alerts are left as they are, never
resolved or paged. The scheduler's workspace purge
(`scheduler/internal/scheduler/purger_tenants.go`, its own session advisory
lock, separate from the monitor purge and rollups) then deletes the data in
bounded batches, table by table in `workspacePurgePlan` order, and deletes the
tenant row last, only after a full pass found every table empty. Each pass
starts by blanking the secret-bearing columns (`workspaceScrubPlan`: channel
configs, monitor config secrets and push tokens, location worker
credentials, the legacy AI key), so credentials do not wait at rest behind
the history tables. The predicate names `tenants.deleted_at`, so migration
000115 must run before the binaries that use it. The API never deletes a
tenant row. Audit log entries are kept.

Analytics choose raw, rollup, or interval-based calculations according to
window coverage and the existing state semantics. Raw analytics stream
results into accumulators; exact median/P95 calculations retain latency
samples, so their memory still scales with the number of successful checks.
See [correctness notes](correctness-notes.md) for sampled/interval differences.

Interval availability has one implementation, `IntegrateTimeline` in
`shared/analytics/timeline.go`: the monitor headline and SLA reports both
reduce its per-state seconds, so a one-monitor SLA and that monitor's
headline agree. SLA reports are computed on request by the API from
`monitor_state_intervals`, maintenance occurrences and `alerts`; issuing one
freezes the report document in `sla_reports` (see
[state semantics](state-semantics.md) S-U6/S-U7).

Scheduled SLA report emails run in the **API**, which owns report issuing
and has the mailer: every replica starts the report runner
(`api/internal/services/reportschedules`, a one-minute loop, off without
SMTP, `APP_BASE_URL` or `PROBARA_SECRETS_KEY`). At each period close plus an
hour it leases a due `sla_report_schedules` row (`FOR UPDATE SKIP LOCKED`,
committed at once), issues the report with no lock held, then in one
`lock_timeout` transaction claims the period and commits one
`sla_report_deliveries` row per recipient before mailing anyone. Batches
reserve deliveries as `claimed` (handed back if the runner stops) and mark
each `sending` only right before its message leaves through `shared/mail`, so
replicas and crashes never mail a period twice to one address (an
interrupted send becomes `uncertain`, a transient failure retries with
backoff). Missed closes are caught up (the last three, oldest first). Recipients unsubscribe through a
signed `shared/actionlink` token on the public `/api/v1/report-unsubscribe`
route. The SLA service re-plans a schedule's next send when the SLA's period
or timezone changes.

Status-page email subscribers are stored and mailed by the **API** too
(`api/internal/services/pagesubscribers`); the status-page service stays
read-only and only forwards a visitor's subscribe form and subscription
links (`/public/status/{slug}/subscribe` behind its visibility gate; the
`/subscription…` link routes before it, answering from the token alone so
unsubscribing survives a visibility change) to the public API routes
`/api/v1/public/status-pages/{slug}/subscribe` and
`/api/v1/public/status-page-subscriptions/{confirm,unsubscribe}`, with
nothing that identifies the visitor (it throttles per client itself). It
presents `STATUS_PAGE_INTERNAL_TOKEN`, and the API answers subscribe and
confirm for no other caller; one-click unsubscribe stays public. What
subscribers hear about comes only from the notification outbox
(`status_page_notification_outbox`, written by `api/internal/services/pagenotify`
in the same transaction as each trigger: an incident published on a page, a
public update, a resolution, a maintenance window scheduled or withdrawn).
Automatically created incidents are published with a per-page public title
(`incident_status_page_publications.public_title`), which every public
surface reads instead of the incident's own. Every API
replica runs the subscriber runner (15-second loop, woken by a subscribe):
it plans each pending outbox row once (`FOR
UPDATE SKIP LOCKED`; content rendered and one
`status_page_notification_deliveries` row per confirmed subscriber, in one
transaction) and sends deliveries round-robin across rows with the report
runner's `claimed` → `sending` → `sent`/`uncertain` states, then sends owed
confirmation mails (after notices, capped per pass, per inbox and per hour
installation-wide). The same runner
publishes outages to pages that opted into automatic publishing (through
`shared/autoincident`, the alerter's automatic-incident lookup and lock),
resolves them on recovery, and announces the start of announced one-off
maintenance; those run without mail configured. The status-page push sender
also reads the outbox's incident rows into its delivery ledger, so incident
events reach browser subscribers through the same reconcile-and-claim loop
as state transitions.

## Shared code and security boundaries

- `shared/monitorstate`, `shared/analytics`, and `shared/alertrouting` hold
  state, availability, and notification-routing contracts shared by services.
- `shared/queue` and `shared/statusupdates` separate durable work from live
  fan-out. Database persistence must not depend on a core-NATS subscriber.
- `shared/natsconn` opens every NATS connection and keeps the login in
  `NATS_URL` out of logs and errors.
- `shared/secrets`, `shared/locationauth`, and the notification plugin registry
  handle encrypted configuration and delivery integrations.
- API authorization is tenant-scoped and capability-aware. Read access does
  not grant worker credentials, push tokens, or permission to send saved
  monitor secrets to caller-selected destinations. See [auth and RBAC](auth-and-rbac.md).

## Deployment and verification

Docker Compose provides local PostgreSQL/NATS, the `local-ai` container and
optional service containers; `helm/monitoring-platform` defines Kubernetes
deployment assets. Use `make start-all-local` for local Go services, or
`make start-all` for the Docker-backed stack, with the corresponding
stop/restart commands.

Local AI is on by default in both. Compose runs `local-ai` on loopback port
8090 and wires the API and worker to it; the Make targets start it separately
so a failed image build never blocks the platform. Helm's `localAI` values
deploy one `Recreate` replica (1 CPU/2 GiB request, 4 CPU/4 GiB limit), a
ClusterIP Service and a NetworkPolicy admitting only the API and worker pods
with no egress, and render the `LOCAL_AI_*` client env into the API and
platform worker only; the alerter gets just the `LOCAL_AI_DISABLED` and
`AI_TRIAGE_ENABLED` kill switches.
`localAI.externalUrl` replaces the bundled service with an operator-run one;
`localAI.enabled=false` without it renders `LOCAL_AI_DISABLED=true`. The token
is the chart credential `local_ai_token`.

Operational endpoints `/healthz`, `/readyz`, and `/metrics` expose process
health, dependency readiness, and Prometheus metrics. Inspect scheduler
retention/rollup progress, consumer retries, worker freshness, and provider
delivery errors when diagnosing missing or delayed monitoring data.

Run `make test` and `make lint` for Go changes. Integration tests require a
working Docker provider for disposable PostgreSQL/NATS instances. For the
operator UI, run `npm test`, `npm run lint`, `npm run typecheck`, and
`npm run build` in `web/`; frontend CI runs these checks. Run the corresponding
lint/typecheck/build checks in `website/` when that application changes.

## Local AI analysis

The API builds dependency candidates from 30-day co-firing history, service
tags, groups and names; `shared/ai` applies one evidence guard
(`DependencyGuard`: timing, variant or structural basis) and sends at most 50
guard-eligible pairs to the model, never the pairs it rejects. The internal
authenticated service returns probabilities over supplied closed choices.
`shared/ai` validates identity, probability sums and that the model's answer
matches the guard, rejects graph cycles and renders measured explanations. Proposals are written only through the existing
authoritative dependency endpoint after an operator accepts them.

Incident requests reserve a pending row and publish the existing versioned
`AI_RCA` job. The platform worker gathers tenant-scoped evidence from 15 minutes
before the earliest linked alert (incident creation fallback) through 60 minutes
after it, capped at request time. Window summaries precede timeline sampling;
configured upstreams, linked dependency roots, overlapping maintenance,
allowlisted HTTP/TLS timings and fresh native host gauges contribute evidence.
Missing, expired, conflicting and truncated detail is explicit. Decisions are
batched by affected monitor and aggregated conservatively. Model output selects
hypotheses; maintained templates supply all prose and troubleshooting actions.
Unsupported evidence completes with abstention; a temporarily unavailable
service (`ai.ErrUnavailable`) is redelivered, and other service failures (or
an unavailable service on the final delivery) persist a failed run with a
retry action. PostgreSQL session locks serialize duplicate
jobs and tenant/incident/analysis IDs scope every persistence operation.
Platform result rows (S-E1) are never evidence, and linked mesh-edge alerts are
recorded as incomplete evidence rather than modeled.

Each delivery runs under one deadline (`LOCAL_AI_TIMEOUT_SECONDS` + 30s) with a
15s `InProgress` heartbeat; transient errors retry with a delay, and the final
delivery records a failure except on worker shutdown. DB-connected workers fail
pending analyses older than 20 minutes (longer than the unavailable-AI retry
window, so a job waiting out a retry delay is not failed), skipping rows locked
by an active run unless they are older than 30 minutes; this replaces the API
read-path timeout.
With no DB-connected worker running, pending analyses stay pending until one
returns. The consumer and the sweep restart with capped backoff, and the
consumer re-creates its durable if it disappears from the server. A publish
failure in the API records the run as failed immediately.

Inference runs in the installation-owned `ai-service` at `LOCAL_AI_URL`,
called with `LOCAL_AI_TOKEN` by the API (dependency suggestions, readiness)
and the database-connected platform worker (incident analysis, alert triage)
only; private-location workers, the scheduler and the alerter never call it.
It runs one batch at a time behind a bounded queue and answers 429 when
saturated, which the worker retries like any transient error. See
[local-ai.md](local-ai.md) for the artifact, build and release gate.
Installation disabling overrides preserved workspace switches; missing
workspace rows default enabled in both API and worker. Migration 000092 retains
legacy text/provider columns and labels historical analyses.

### Automatic alert triage

Triage never changes paging: it writes `alert_triage` (migration 000094) and
nothing else, and routing (`shared/alertrouting`), suppression, severity and
the created/reminder/acknowledged/resolved events never read it. The alerter
reads it in one place, the opt-in `dispatchSuspectedCauses` phase
(`ai_settings.triage_notifications_enabled`, migration 000095): one
`suspected_cause` follow-up per channel already paged and still routed, for a
ready triage naming a catalogue cause at medium or high confidence that no
operator corrected, sent through `deliverNotification` with a one-shot claim on
`alert_notification_states.suspected_cause_sent_at`. It is muted by the same
predicate as reminders (not by acknowledgement or snooze), targets only plugins advertising `CapabilityFollowUp`
(not PagerDuty or Opsgenie), runs last in the tick on its own time budget so
the recovery sweep keeps its share, and stops under `LOCAL_AI_DISABLED=true` or
`AI_TRIAGE_ENABLED=false`. The alerter reads the catalogue only and never calls
local AI. On the API side, triage is read for display (`triageview`) and by
SLA reports, which roll monitor outages up by suspected cause
(`api/internal/services/slas/causes.go`, read-only through
`triageview.EffectiveCause`: an operator label wins over the model's
hypothesis; live reports recompute it, issued reports freeze it); neither
feeds paging. The SLA
"Triage pending" bucket and the relay's claim build eligibility from the same
`shared/ai` fragments (`TriageClaimableAlertSQL`, `TriageSettingsEnabledSQL`),
and the API reads `AI_TRIAGE_ENABLED`/`LOCAL_AI_DISABLED` so nothing reads as
pending while claims are switched off. Workspaces opt in through `ai_settings.auto_triage_enabled`
with a delay, a per-monitor cooldown and an hourly cap.

The relay (`worker/internal/airca/relay.go`) is a transactional outbox in each
DB-connected platform worker. Every 15 seconds it opens one transaction, takes
a transaction-scoped advisory lock (one tick across replicas, so the caps are
exact), claims open alerts (`active` or `acknowledged`) with
`INSERT … ON CONFLICT (alert_id) DO NOTHING`, re-arms queued rows that no
delivery has started, and fails stale pending rows. It publishes `TriageJob`
to `AI_TRIAGE` only after commit, with the triage ID as `Nats-Msg-Id`. An alert
is claimed once it has been open for the workspace delay, and at least two
monitor intervals (that part capped at 1 h), when it triggered within the last
6 h. Claims stay within the workspace's hourly cap (skipped rows excluded) and
a platform bound of 200 pending rows. A republish (at most twice, 3 min apart)
lands inside the stream's 30 min duplicate window, so it restores only a
publish that never reached the stream. Rows still pending 30 min after their
first delivery, or 70 min after the claim with no delivery, become `failed`.

The triage consumer has the same hardening as the `AI_RCA` consumer (shared in
`jobrun.go`): heartbeat, one delivery deadline, per-job session lock,
`RetryAfter`, final-delivery failure, lost-race detection and restart
supervision. It skips resolved alerts, monitors still in cooldown, mesh-edge
alerts and workspaces that turned triage off. Otherwise it builds
single-monitor evidence anchored at the alert's `triggered_at`, through the
same `buildEvidence` path as incident analysis (`context.go`), and runs the
same analyzer. Every write is guarded by tenant, alert and `status='pending'`.
A worker whose local AI client config was rejected at startup (no analyzer)
claims nothing in its relay ticks; RCA jobs on it fail as not configured
correctly. A local AI that is temporarily unavailable (`ai.ErrUnavailable`:
429/502/503/504, refused or reset connections) is NAKed for up to 3
deliveries (1 then 2 min, or its `Retry-After`, capped at 2 min) by both job
consumers; still unavailable on the final delivery, or any other model
failure, records `failed`. `AI_TRIAGE_ENABLED=false` or
`LOCAL_AI_DISABLED=true` stops claims, while queued rows drain as skipped.

## Monitoring discovery

Discovery collectors list Services and Ingresses in an explicit namespace allowlist.
They read `GET /api/v1/discovery-collectors/{id}/config` (`{namespaces, pending,
revision}`) every cycle and upload bounded complete snapshots with an
integration-scoped token to `/api/v1/discovery-collectors/{id}/snapshot`.
Active namespaces (`discovery_integrations.namespaces`) must all be scanned, and
any failure in one aborts the upload; pending namespaces (added by
`PATCH /api/v1/discovery/integrations/{id}`, `pending_namespaces`) are scanned
all-or-nothing after them, and a failed one (including one that would take the
upload past its 4 MiB cap) is reported in the snapshot's `skipped`
(`{namespace: reason}`) instead. The first snapshot that scans a
pending namespace promotes it to active; skip reasons land in `pending_status`.
`home_namespace`, where the collector runs, is fixed at creation and always
active. The API serializes reconciliation and namespace edits under the
integration row lock and rejects stale revisions (409); an edit does not bump
the revision, and a snapshot that scanned a namespace removed meanwhile gets
409 with `Retry-After: 10`, which the collector honors. Coverage, approval and
linking read only services in active namespaces, so a removed namespace leaves
at once and its inventory is pruned by the normal 7-day retention. Partial
scans never mark resources missing; server receipt time determines inventory
freshness.
Snapshots that reach reconciliation (applied, or refused with 422) are limited
to one per minute per integration (429 with `Retry-After`), stored inventory to
10,000 resources per integration (422, or, when pending namespaces would cause
it, those namespaces stay pending as `inventory_limit` and the active ones
apply), and the snapshot transaction prunes
resources missing for 7 days and services left without resources (linked ones
once absent for 7 days, with their links).

The API stores discovered services/resources and explicit monitor links. Operator
approval creates a regular monitor plus its initial state interval and assignments
in one transaction; existing scheduler/workers execute checks normally. Collectors
receive neither NATS nor database credentials. Coverage uses accepted-result
freshness and shared alert-routing predicates, separately from observed health.
See [setup, scope, and verification](monitoring-discovery.md).
