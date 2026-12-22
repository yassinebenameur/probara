import type { DocPage } from "../types";

export const API_PAGE: DocPage = {
  slug: "api",
  group: "Build & operate",
  title: "API reference",
  description:
    "Authenticate, select a tenant, and integrate with Probara's monitoring, alerting, incident, and administration APIs.",
  eyebrow: "Developer reference",
  readingTime: "38 min read",
  keywords: [
    "REST API",
    "API key",
    "endpoints",
    "SSE",
    "pagination",
    "OpenAPI",
  ],
  sections: [
    {
      id: "base-url",
      title: "Base URL and conventions",
      blocks: [
        {
          type: "paragraph",
          text:
            "The control-plane API is rooted at `{API_ORIGIN}/api/v1`. The API serves `/healthz`, `/readyz`, and `/metrics` on `HTTP_PORT` (8080 in the bundled deployments); its declared `METRICS_PORT` does not have a separate listener. Public rendered status pages are served by the separate [status-page service](/docs/status-pages/#public-routes).",
        },
        {
          type: "code",
          language: "bash",
          title: "Set an origin for examples",
          code:
            "export PROBARA_API_ORIGIN='https://monitoring.example.com'\n\ncurl \"$PROBARA_API_ORIGIN/healthz\"\ncurl \"$PROBARA_API_ORIGIN/readyz\"",
        },
        {
          type: "table",
          columns: ["Convention", "Behavior"],
          rows: [
            [
              "Content type",
              "Send `application/json` for JSON request bodies; import endpoints also accept supported file content",
            ],
            [
              "Identifiers",
              "Resources use UUID-shaped IDs unless the endpoint uses a public slug or capability token",
            ],
            [
              "Times",
              "Use RFC 3339 timestamps for filters and scheduled fields",
            ],
            [
              "Tenant scope",
              "Resolved from an admin membership selection or permanently from the API key",
            ],
            [
              "Deletion",
              "Many operational resources are soft-deleted first and cleaned asynchronously",
            ],
            [
              "Errors",
              "Most application handlers return JSON error information, but a few low-level validation paths can return plain HTTP error text",
            ],
          ],
        },
        {
          type: "callout",
          tone: "warning",
          title: "Do not parse one universal error body",
          text:
            "Always branch on HTTP status first, then parse JSON when the response content type is JSON. Preserve the body for diagnostics. Some domain errors include a stable code such as `dependency_cycle`; not every handler uses the same envelope.",
        },
      ],
    },
    {
      id: "authentication",
      title: "Authentication",
      blocks: [
        {
          type: "definitions",
          items: [
            {
              term: "Administrator session",
              description:
                "Login establishes an HTTP-only access cookie and a rotating refresh session. It is the credential used by the web application and can switch among allowed tenants.",
            },
            {
              term: "API key",
              description:
                "Send `Authorization: Bearer pk_<secret>`. The key has [read or write scope](/docs/administration/#api-keys) and is bound to its creation tenant.",
            },
            {
              term: "Push token",
              description:
                "Used only in `/api/v1/push/{token}`. No cookie or bearer key is required because possession of the URL token authorizes a heartbeat.",
            },
            {
              term: "Acknowledge link token",
              description:
                "Used only on `/api/v1/alert-actions/acknowledge`, sent in the `X-Action-Token` header. It comes from a notification's [acknowledge link](/docs/alerting/#acknowledge-links) and authorizes acknowledging that one alert for 72 hours.",
            },
            {
              term: "Report unsubscribe token",
              description:
                "Used only on `/api/v1/report-unsubscribe`, in the `X-Action-Token` header or, for a mail client's one-click unsubscribe POST, the `token` query parameter. It comes from an [emailed SLA report](/docs/slas/#schedules) and authorizes removing that one recipient from that one schedule for a year.",
            },
            {
              term: "Subscription token",
              description:
                "Used only on `/api/v1/public/status-page-subscriptions/confirm` and `…/unsubscribe`, in the `X-Action-Token` header, a JSON body `{\"token\"}` or, for a mail client's one-click unsubscribe POST, the `token` query parameter. It comes from a [status-page subscriber email](/docs/status-pages/#email-subscribers): a confirmation token confirms that one address for 48 hours, an unsubscribe token removes it for a year.",
            },
            {
              term: "MCP access token",
              description:
                "`Bearer pbm_at_…`, issued to an AI agent by the [MCP sign-in](/docs/mcp/#authentication). Valid only on `/api/v1/mcp`: every tool call there runs as one of the routes below with the same checks. A direct REST call with it returns 401.",
            },
          ],
        },
        {
          type: "code",
          language: "bash",
          title: "API-key request",
          code:
            "curl \\\n  -H 'Authorization: Bearer pk_<secret>' \\\n  -H 'Accept: application/json' \\\n  \"$PROBARA_API_ORIGIN/api/v1/monitors?page=1&page_size=20\"",
        },
        {
          type: "table",
          columns: ["Public authentication route", "Purpose"],
          rows: [
            ["`POST /api/v1/auth/login`", "Local username/password login; every refusal (unknown user, wrong password, [locked account](/docs/security/#sign-in-lockout-sessions)) is the same `401`"],
            ["`POST /api/v1/auth/refresh`", "Rotate the refresh token inside its session; a token rotated less than 60 seconds ago gets an access token only (no new refresh cookie), and one presented after that signs the session out"],
            ["`POST /api/v1/auth/logout`", "Sign the current session out (its refresh and access tokens) and clear cookies"],
            ["`GET /api/v1/auth/me`", "Read the current session user when present (`401` once the session is signed out)"],
            ["`GET /api/v1/auth/oidc/status`", "Report OIDC availability"],
            ["`GET /api/v1/auth/oidc/start`", "Begin authorization-code + PKCE login"],
            ["`GET /api/v1/auth/oidc/callback`", "Complete the provider callback"],
            ["`POST /api/v1/auth/login/mfa`", "Second step of a [two-factor](/docs/security/#account-links-two-factor) sign-in: the `mfa_token` the password step answered with (5 minutes, single use; no cookie before this) and a `code` from the authenticator app or a recovery code. A wrong code and a locked account get the same `401`; an unusable challenge is `401 mfa_challenge_invalid`"],
            ["`GET /api/v1/auth/capabilities`", "Whether this installation emails account links (`email_delivery`)"],
            ["`POST /api/v1/auth/password/forgot`", "Request a reset link by `login` (username or email address); always the same `202`, whatever the account"],
            ["`POST /api/v1/auth/password/reset`", "Set the password through a reset link (token in the `X-Action-Token` header, `password` in the body); signs the account out of every browser and revokes its MCP connections (workspace API keys stay)"],
            ["`GET /api/v1/auth/invite`", "The username an invite link (`X-Action-Token`) sets up, without using it"],
            ["`POST /api/v1/auth/invite/accept`", "Set the first password through an invite link (`X-Action-Token`)"],
            ["`POST /api/v1/auth/email/confirm`", "Complete an email change through the link sent to the new address (`X-Action-Token`)"],
            [
              "`GET /api/v1/users/bootstrap/status`",
              "Check whether first-user bootstrap remains available",
            ],
            [
              "`POST /api/v1/users/bootstrap/first`",
              "Create the one-time first superadministrator; send `setup_code` when the status reports `setup_code_required`",
            ],
          ],
        },
      ],
    },
    {
      id: "tenant-and-permissions",
      title: "Tenant selection and permissions",
      blocks: [
        {
          type: "paragraph",
          text:
            "For an administrator cookie, send `X-Tenant-ID: <tenant-id>` to select an allowed membership. A supported `tenant_id` query fallback can select context where middleware permits it. API keys ignore caller-selected tenant values and remain pinned to one tenant. A malformed `X-Tenant-ID` or `tenant_id` is rejected with HTTP 400 (`bad_request`) before the route runs. Tenant-scoped routes apply the same rule to the tenant context they are handed: `400 validation_error` when it is not a UUID, `401 unauthorized` when there is none. A session or MCP token that selects a workspace it cannot open gets `404` with the error code `workspace_not_found`: a [deleted](/docs/administration/#workspaces) or unknown workspace (superadmins too) and, for a member, one they do not belong to; the answer is the same in every case. A deleted workspace's API keys get `401`. Do not send `X-Tenant-ID` on the platform-scoped `/tenants` routes. With a session cookie, a write (any method but GET, HEAD or OPTIONS) sent by a browser from another origin than the operator UI, the API itself or an `API_ALLOWED_ORIGINS` entry is refused with `403 cross_origin_refused`, and one whose body is not JSON with `415 unsupported_media_type`; a client that sends no `Origin`, `Sec-Fetch-Site` or `Referer` (such as `curl` with a cookie jar) is not checked ([details](/docs/security/#passwords-api-keys-sessions)).",
        },
        {
          type: "code",
          language: "bash",
          title: "Administrator-session tenant header",
          code:
            "curl \\\n  --cookie cookie-jar.txt \\\n  -H 'X-Tenant-ID: <tenant-id>' \\\n  \"$PROBARA_API_ORIGIN/api/v1/auth-context\"",
        },
        {
          type: "table",
          columns: ["Principal", "Reads", "Mutations"],
          rows: [
            [
              "[Tenant viewer](/docs/administration/#roles) / read API key",
              "Tenant data",
              "Only approved compute-only POST diagnostics",
            ],
            [
              "Tenant editor / write API key",
              "Tenant data",
              "Normal operational writes; not tenant-admin-only governance",
            ],
            [
              "Tenant admin",
              "Tenant data and audit",
              "All tenant writes, API-key management, and tenant settings",
            ],
            [
              "Platform superadmin",
              "Any selected tenant plus platform users",
              "Platform user administration and tenant operations",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Compute-only POST exceptions include `/monitors/test`, `/monitors/import/preview`, `/monitors/apply/plan`, `/monitors/dependency-suggestions`, `/mesh/probe`, and `/ai-settings/test`. They do not persist monitor/result/graph state. Channel test sends a real outbound notification and therefore is not read-only. The [AI label routes](#ai-labels) persist operator verdicts, so they are writes: viewers and read keys get HTTP 403.",
        },
      ],
    },
    {
      id: "pagination",
      title: "Pagination and common filters",
      blocks: [
        {
          type: "paragraph",
          text:
            "Collection APIs generally accept 1-based `page` and `page_size`. The default page size is 20 and the maximum 100; locations, the audit log and the certificate and domain inventory default to 50 and allow up to 200, and dashboard recent-item limits are capped at 50. A `page_size` above the maximum is clamped to the maximum (the response's `page_size` shows the size used); a missing, non-numeric or non-positive `page` or `page_size` takes the default. Use returned total/page metadata where provided rather than inferring completion from a short page.",
        },
        {
          type: "table",
          columns: ["Resource", "Important filters"],
          rows: [
            [
              "Monitors",
              "`tag` (repeatable where supported), `enabled`, `page`, `page_size` (default 20, max 100); newest first by creation time, ties broken by id, so pages never overlap",
            ],
            [
              "Monitor results",
              "`limit`, optional RFC 3339 `since`",
            ],
            [
              "Batch monitor results",
              "`ids` (comma-separated or repeated, up to 100), `limit` per monitor (default 20, max 100)",
            ],
            [
              "Monitor analytics",
              "`range`: `1h`, `6h`, `24h`, `7d`, `30d`, `90d`, `365d`",
            ],
            [
              "Alerts",
              "`status`, `monitor_id`, `since`, `q`, `suppressed`, `sort`, `dir`, `page`, `page_size` (max 100)",
            ],
            ["Maintenance", "`status`, `monitor_id`, `page`, `page_size`"],
            ["Mesh history", "`source`, `target`, and `hours`"],
            [
              "Certificate inventory",
              "`expiring_within_days` and `changed_within_days` (whole days, 0 to 3650; anything else is a 400), `q`, `monitor_id` (one monitor's certificates; 404 for a monitor of another workspace), `page`, `page_size` (default 50, max 200); soonest expiry first",
            ],
            [
              "Dashboard",
              "`range`, repeatable `tag`, and bounded recent-item limits",
            ],
            [
              "Audit log",
              "`action`, `outcome`, `actor_id`, RFC 3339 `from` / `to`, pagination",
            ],
          ],
        },
        {
          type: "callout",
          tone: "warning",
          title: "Validate timestamps client-side",
          text:
            "Some optional filters are ignored when they cannot be parsed rather than failing the whole request. Emit canonical RFC 3339 timestamps and log the exact query used for reproducible automation.",
        },
      ],
    },
    {
      id: "monitor-endpoints",
      title: "Monitor endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Purpose"],
          rows: [
            ["`POST /api/v1/monitors`", "Create a monitor"],
            ["`GET /api/v1/monitors`", "List tenant monitors"],
            [
              "`POST /api/v1/monitors/test`",
              "Execute a supplied config without persistence or alerting",
            ],
            ["`GET /api/v1/monitors/{id}`", "Get full monitor detail"],
            ["`PATCH /api/v1/monitors/{id}`", "Update monitor fields/config"],
            ["`DELETE /api/v1/monitors/{id}`", "Soft-delete a monitor"],
            [
              "`POST /api/v1/monitors/{id}/run`",
              "Queue a persisted on-demand check (refused with 400 for `group`, `push` and `agent` monitors, which never run a check of their own)",
            ],
            [
              "`GET /api/v1/monitors/{id}/results`",
              "List raw check results",
            ],
            [
              "`GET /api/v1/monitors/results/batch?ids=...&limit=20`",
              "The newest results for up to 100 monitors in one request, plus each group's direct member ids (see below)",
            ],
            [
              "`GET /api/v1/monitors/{id}/metrics-snapshots?range=24h`",
              "Per-check `metrics_data` over a range, newest snapshot per bucket (≤720), clamped to 30-day raw retention",
            ],
            [
              "`GET /api/v1/monitors/{id}/analytics`",
              "Get summary, series, latency, downtime, and coverage",
            ],
            [
              "`DELETE /api/v1/monitors/{id}/history`",
              "Delete the monitor's stored result history",
            ],
            [
              "`GET /api/v1/monitors/{id}/artifacts/screenshot?path=...`",
              "Retrieve an authorized [synthetic-browser](/docs/monitors/#synthetic-browser) screenshot path",
            ],
            [
              "`POST /api/v1/monitors/{id}/snooze`",
              "Create a one-monitor snooze by duration or end time",
            ],
            [
              "`GET /api/v1/monitors/{id}/versions`",
              "List the monitor's [configuration versions](/docs/monitors/#config-history), newest first (paginated)",
            ],
            [
              "`GET /api/v1/monitors/{id}/versions/{version}`",
              "One version with its masked snapshot",
            ],
            [
              "`GET /api/v1/monitors/{id}/versions/{version}/diff?against=`",
              "Field changes from `against` (a version number, `current` for the live monitor, or by default the previous version) to this version",
            ],
            [
              "`POST /api/v1/monitors/{id}/versions/{version}/restore`",
              "Re-apply a version through the update path, keeping current secrets",
            ],
          ],
        },
        {
          type: "code",
          language: "json",
          title: "Create an HTTP monitor",
          code:
            '{\n  "name": "Public API",\n  "type": "http",\n  "config": {\n    "url": "https://api.example.com/health",\n    "method": "GET",\n    "expected_status_classes": ["2xx"],\n    "json_assertions": [\n      {"path": "status", "op": "equals", "value": "ok"}\n    ],\n    "max_latency_ms": 1500\n  },\n  "interval_seconds": 60,\n  "timeout_seconds": 15,\n  "enabled": true,\n  "tags": ["api", "production"],\n  "consecutive_failures_threshold": 2,\n  "notification_mode": "default",\n  "location_ids": [],\n  "location_quorum": 1\n}',
        },
        {
          type: "paragraph",
          text:
            "`GET /monitors/results/batch` answers `{\"limit\", \"results\": {monitor_id: [...]}, \"members\": {group_id: [member_id, ...]}}`. Each `results` list is what `GET /monitors/{id}/results?limit=N` returns for that monitor: a group's list merges its nested members' newest results under a derived group-status row, and `members` lists a group's direct members (by name). Ids that are not live monitors of the workspace are left out rather than failing the request; more than 100 ids, a malformed id, or a `limit` outside 1-100 is a 400. Raw results are kept 30 days, so a monitor that has not run for longer than that comes back with an empty list (here and on the per-monitor endpoint alike). Viewers and read-scope keys may call it.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Test and run have different side effects",
          text:
            "`POST /monitors/test` is allowed for viewers/read keys because it is compute-only. `POST /monitors/{id}/run` publishes a normal job, stores the result, changes state, and can trigger alerts, so it requires write permission. For a SIP test-call monitor (`method: invite`) both place a real call, so both, like creating or changing one, need a signed-in tenant admin or superadmin; every API key gets HTTP 403.",
        },
        {
          type: "paragraph",
          text:
            "Configuration history: a list item carries `version`, `source` (`ui`, `api`, `mcp`, `import`, `discovery`, `restore`; `baseline` for the configuration before a monitor's first recorded save; `system` for a change made by deleting a location, channel or member monitor), `actor_type` (`user`, `api_key`, `system`), `actor_label` (the name at the time), `restored_from` on a restore, `changed_fields` (snapshot paths such as `config.url`) and `changed_secret_fields` (secret field names, never values); the list also returns `history_starts_at`, `truncated` and `retention_limit` (100). A diff change is `{path, before, after}`; a secret field is flagged `secret: true` and only ever reads `***` (set) or is absent, so a replaced secret reads `***` on both sides. Restore answers `{monitor, restored_from, version, dropped_references, secrets_to_reenter}`: `version` is absent when the monitor already matched, `dropped_references` names channels, locations, dependencies and members that no longer exist (`member:<id>`) or would now close a cycle (`dependency_cycle:<id>`, `member_cycle:<id>`), and `secrets_to_reenter` names secrets the version had that the monitor no longer holds. A restore is all or nothing; one that cannot be valid without such a secret, or conflicts with a secret held now, is a 400 naming what to do, with nothing changed. Reads need monitor read access; restore needs write access, follows the SIP test-call rule and is audited as `monitor.restore`. A version that does not exist, or was pruned, is a 404.",
        },
      ],
    },
    {
      id: "monitor-relationships",
      title: "Monitor relationships, bulk, and portability",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Purpose"],
          rows: [
            [
              "`GET /api/v1/monitors/{id}/members`",
              "List group members",
            ],
            [
              "`POST /api/v1/monitors/{id}/members`",
              "Add monitors to a group",
            ],
            [
              "`DELETE /api/v1/monitors/{id}/members`",
              "Remove supplied monitors from a group",
            ],
            [
              "`GET /api/v1/monitors/{id}/dependencies`",
              "List upstream dependencies",
            ],
            [
              "`POST /api/v1/monitors/{id}/dependencies`",
              "Create an upstream edge",
            ],
            [
              "`DELETE /api/v1/monitors/{id}/dependencies/{dependsOnId}`",
              "Remove an upstream edge",
            ],
            [
              "`GET /api/v1/monitors/{id}/dependents`",
              "List downstream dependents",
            ],
            [
              "`GET /api/v1/monitors/dependency-graph`",
              "Get all participating nodes and directed edges, with each node's paused and maintenance state, tags, dependency suppression setting, open availability alert (status, whether it is silenced and why, its root cause) and `impacted_count`, plus the workspace's `dependency_suppression` policy; see [the graph response](/docs/dependencies/#validation)",
            ],
            [
              "`POST /api/v1/monitors/dependency-suggestions`",
              "Compute advisory AI suggestions without saving edges. 503 `not_configured` when local AI is off; 503 `unavailable` with `Retry-After` while the service is busy or restarting",
            ],
            [
              "`POST /api/v1/monitors/dependency-suggestions/label`",
              "Write; record an operator verdict on a suggestion as an [AI label](#ai-labels)",
            ],
            [
              "`POST /api/v1/monitors/bulk/alerting`",
              "Update the failure threshold, recovery threshold and notification routing for selected monitors. Refused whole (400, nothing written) when a selected monitor's type does not accept the value, such as a failure threshold below 2 on a domain monitor",
            ],
            [
              "`POST /api/v1/monitors/bulk/delete`",
              "Soft-delete selected monitors",
            ],
            [
              "`GET /api/v1/monitors/export`",
              "Export a versioned YAML configuration bundle, secrets and URL credentials masked: version 2 with each monitor's key when any has one, else version 1; `keyed=true` exports only the monitors with a key, the file [config as code](/docs/monitors/#config-as-code) applies",
            ],
            [
              "`POST /api/v1/monitors/apply/plan`",
              "Read; what applying a monitors file (`{document, prune, prune_scope, force, fingerprint}`) would create, update, leave unchanged or delete, with validation errors, probable key renames, the monitors a prune would change, and a fingerprint; writes nothing",
            ],
            [
              "`POST /api/v1/monitors/apply`",
              "Write; apply a monitors file to the workspace's keyed monitors, all or nothing: 422 `invalid_document`, 409 `plan_changed`, `prune_refused`, `probable_rename` or `apply_conflict` (saved meanwhile; retry), each with the plan and nothing written",
            ],
            [
              "`POST /api/v1/monitors/import/preview`",
              "Parse, map, and validate without creating resources",
            ],
            [
              "`POST /api/v1/monitors/import`",
              "Execute import and return per-row outcomes",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Dependency creation rejects self-reference and transitive cycles with HTTP 409; a `PATCH /monitors/{id}` whose `depends_on_ids` would form one is refused as a whole, with nothing in it applied. A create or update and its member and dependency changes are saved in one transaction. `POST /monitors/bulk/alerting` checks every monitor and channel first, then applies the edit in batches of 100 monitors, each one transaction; an error after earlier batches committed says how many monitors were already updated; the edit is idempotent, so retrying the request is safe. A save that loses a database lock conflict twice answers 503 `conflict` with nothing saved; retry it. Export/import is not a universal secret-preserving round trip: masked fields and newer monitor types require explicit preview and remediation. Import preview reports a `schema` for recognized sources (`portable_monitor_export`, `uptime_kuma_export`), per-row `warnings`, and `skipped_rows` naming source records it declined to translate. `POST /monitors` and `PATCH /monitors/{id}` accept a `key` (`\"\"` removes it on `PATCH`); a key another monitor of the workspace has answers 409 `key_taken`. The [config as code](/docs/monitors/#config-as-code) section covers the apply endpoints, the file format and a `curl` workflow.",
        },
      ],
    },
    {
      id: "locations-and-mesh",
      title: "Locations, mesh, and maintenance",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Purpose"],
          rows: [
            ["`POST /api/v1/locations`", "Create a private location and credential"],
            ["`GET /api/v1/locations`", "List tenant locations"],
            ["`GET /api/v1/locations/{id}`", "Get location detail"],
            ["`PATCH /api/v1/locations/{id}`", "Update location metadata/state"],
            ["`DELETE /api/v1/locations/{id}`", "Delete and detach a location"],
            [
              "`GET /api/v1/locations/{id}/deploy`",
              "Generate credential-scoped [deployment information](/docs/locations/#create-and-deploy)",
            ],
            ["`GET /api/v1/mesh`", "Read current directional mesh topology/state"],
            [
              "`GET /api/v1/mesh/history`",
              "Read filtered edge history",
            ],
            [
              "`POST /api/v1/mesh/probe`",
              "Run a compute-only immediate directional diagnostic",
            ],
            [
              "`POST /api/v1/maintenance-windows`",
              "Create scheduled maintenance",
            ],
            [
              "`GET /api/v1/maintenance-windows`",
              "List/filter maintenance",
            ],
            [
              "`GET /api/v1/maintenance-windows/{id}`",
              "Get a maintenance window",
            ],
            [
              "`PATCH /api/v1/maintenance-windows/{id}`",
              "Update a maintenance window",
            ],
            [
              "`DELETE /api/v1/maintenance-windows/{id}`",
              "Delete a maintenance window: coverage ends now, future occurrences go, covered time stays in history",
            ],
            [
              "`POST /api/v1/maintenance-windows/preview`",
              "Next occurrences of a weekly `recurrence` (`count`, default 5, max 20); saves nothing, allowed for read-only access",
            ],
            [
              "`GET /api/v1/maintenance-windows/{id}/occurrences`",
              "A window's occurrences: `status=upcoming` (default, soonest first) or `past` (most recent first), paged",
            ],
            [
              "`POST /api/v1/maintenance-windows/{id}/end-occurrence`",
              "End the occurrence in progress now; a repeating window keeps its schedule",
            ],
            [
              "`POST /api/v1/maintenance-windows/{id}/skip-next`",
              "Skip a repeating window's next occurrence",
            ],
          ],
        },
        {
          type: "code",
          language: "json",
          title: "Create maintenance",
          code:
            '{\n  "title": "Database upgrade",\n  "description": "Planned primary database maintenance",\n  "starts_at": "2026-08-01T22:00:00Z",\n  "ends_at": "2026-08-01T23:30:00Z",\n  "monitor_ids": ["<monitor-id>"]\n}',
        },
        {
          type: "code",
          language: "json",
          title: "Create repeating maintenance",
          code:
            '{\n  "title": "Nightly database backup",\n  "monitor_ids": ["<monitor-id>"],\n  "recurrence": {\n    "frequency": "weekly",\n    "weekdays": [2, 4],\n    "start_time": "02:00",\n    "duration_minutes": 90,\n    "timezone": "Europe/Paris",\n    "until": "2027-06-30"\n  }\n}',
        },
        {
          type: "paragraph",
          text:
            "A repeating window takes no `starts_at`/`ends_at`. On `PATCH`, a sent `recurrence` replaces the whole rule, and `{\"frequency\": \"none\"}` with both times makes the window a one-off again. Schedule and monitor changes apply from the moment they are saved; occurrences that already started are never rewritten. A one-off's `starts_at`/`ends_at` in responses are the span it actually covers, which after an edit can differ from the times sent. See [maintenance windows](/docs/alerting/#maintenance) for the timezone and daylight-saving rules.",
        },
      ],
    },
    {
      id: "slas",
      title: "SLA endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Endpoint", "Purpose"],
          rows: [
            ["`GET /api/v1/slas`", "List SLAs with the running period's status; `monitor_id` keeps SLAs covering that monitor"],
            ["`POST /api/v1/slas`", "Create an SLA"],
            ["`GET /api/v1/slas/{id}`", "Get an SLA"],
            ["`PATCH /api/v1/slas/{id}`", "Partially update an SLA; `monitor_ids` replaces the explicit monitor set"],
            ["`DELETE /api/v1/slas/{id}`", "Delete an SLA and its issued reports"],
            [
              "`GET /api/v1/slas/{id}/report`",
              "Live report for `period` (`2026-09`, `2026-Q3`, `2026-W39`), `from`/`to` local dates, or the running period; `format=json|csv|pdf` returns a download",
            ],
            ["`GET /api/v1/slas/{id}/reports`", "List issued (frozen) reports"],
            [
              "`POST /api/v1/slas/{id}/reports`",
              "Issue a closed period's report (`{\"period\": \"2026-09\"}`, default the last closed period); `409` when already issued",
            ],
            ["`GET /api/v1/sla-reports/{id}`", "An issued report as frozen; `format=json|csv|pdf` returns a download"],
            [
              "`GET /api/v1/sla-report-schedules/{sla_id}`",
              "The SLA's emailed report schedule: `schedule` (null when it has none; recipients, `unsubscribed`, `include_csv`, `next_run_at`, `last_period_key`, `last_error` and per-recipient `deliveries` of the last period) with `mail_ready` and `mail_problems`",
            ],
            [
              "`PUT /api/v1/sla-report-schedules/{sla_id}`",
              "Write; create or replace it: `enabled` (default true; refused with 400 while `mail_ready` is false), `recipients` (1-50 plain addresses), `include_csv`, `resubscribe` (unsubscribed recipients to send to again). Audited as `sla-report-schedule.update`",
            ],
            ["`DELETE /api/v1/sla-report-schedules/{sla_id}`", "Write; delete the schedule, its recipients' unsubscribes and the links it mailed"],
            [
              "`GET /api/v1/report-unsubscribe`",
              "Public; token in `X-Action-Token`. Describes the link: `state` `subscribed` or `unsubscribed` (200) with `sla_name`, `expired` (410) or `invalid` (404) with nothing else. With the token as a `token` query parameter instead it redirects (303) to the confirm page",
            ],
            [
              "`POST /api/v1/report-unsubscribe`",
              "Public; token in `X-Action-Token` or the `token` query parameter (RFC 8058 one-click, any body). Unsubscribes that recipient: `unsubscribed` (200, also when already), `expired` (410), `invalid` (404). Audited as `sla-report-schedule.unsubscribe`",
            ],
          ],
        },
        {
          type: "code",
          language: "json",
          title: "Create an SLA",
          code:
            '{\n  "name": "Checkout platform",\n  "target_pct": 99.9,\n  "aggregation": "serial",\n  "period": "monthly",\n  "timezone": "Europe/Paris",\n  "degraded_counts_as_down": false,\n  "tags": ["checkout"],\n  "monitor_ids": ["<monitor-id>"]\n}',
        },
        {
          type: "paragraph",
          text: "Report semantics, composite rules and limits are covered in [SLA reporting](/docs/slas/).",
        },
      ],
    },
    {
      id: "dashboard",
      title: "Dashboard endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Response focus"],
          rows: [
            [
              "`GET /api/v1/dashboard/overview`",
              "Stats, trend, activity, platform health, problems, recent failures/alerts, tags",
            ],
            [
              "`GET /api/v1/dashboard/summary`",
              "Curated tag-group service summary and ungrouped monitors",
            ],
            [
              "`GET /api/v1/dashboard/problem-monitors`",
              "Monitors needing attention",
            ],
            [
              "`GET /api/v1/dashboard/recent-failures`",
              "Bounded recent failing results",
            ],
            [
              "`GET /api/v1/dashboard/recent-alerts`",
              "Bounded recent alert records",
            ],
            [
              "`GET /api/v1/dashboard/group-sparkline`",
              "Deferred time series for one dashboard group",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Overview ranges are `1h`, `24h`, `7d`, `30d`, `90d`, and `365d`, defaulting to `24h`. Dashboard group rows are tag-derived presentation, not group-monitor resources. Problem monitors are ordered by current state (down, degraded, unknown, up), then failed checks, before the limit applies, so a monitor that is down now is never cut. A group's `attention_count` counts members down or degraded now; failures earlier in the range show only in its uptime.",
        },
      ],
    },
    {
      id: "inventory",
      title: "Certificate and domain inventory endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Response focus"],
          rows: [
            [
              "`GET /api/v1/inventory/certificates`",
              "The certificates the workspace's monitors see now, one entry per certificate, soonest expiry first: fields, `fingerprint` (`fingerprint_derived` when it is issuer + serial), the chain's `expires_at` and `days_until_expiry`, the monitors and `locations` that see it with each monitor's `tls_min_days_valid`, `changed_at` and `previous`; `summary` counts the whole inventory before filters",
            ],
            [
              "`GET /api/v1/inventory/certificates/{monitor_id}/history`",
              "Every certificate one monitor has kept (`history_cap`), in use first; 404 for a monitor of another workspace",
            ],
            [
              "`GET /api/v1/inventory/domains`",
              "Each domain monitor's last recorded registration, soonest expiry first: registrar, `expires_at`, `days_until_expiry` at read time, `min_days_valid`, statuses, `unknown_reason`, and `previous_expires_at`/`expiry_changed_at` after a renewal",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "All three are reads, open to every role, scoped to the request's workspace; what they return and when rows appear is described under [Certificate and domain inventory](/docs/monitors/#inventory).",
        },
      ],
    },
    {
      id: "alerts",
      title: "Alert and notification endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Purpose"],
          rows: [
            [
              "`GET /api/v1/alerts`",
              "Paginated/filterable alert list (`status`, `monitor_id`, `since` — alerts open at any point after it, so still-open alerts always match — `suppressed=true|false`, and `q`, a case-insensitive search of the subject: the monitor name, either location of a mesh alert or the location of an offline-location alert, or an exact alert ID, up to 200 characters), ordered by `sort` (`triggered_at`, the default; `status`, ranked active, acknowledged, resolved; `monitor`, the subject name, case-insensitive; `duration`, counting open alerts to now) and `dir` (`asc`/`desc`; defaults to `desc` for `triggered_at` and `duration`, so newest and longest first, and `asc` otherwise: lifecycle rank for `status`, A-Z for `monitor`). Under a single `status` filter a `status` sort is the default newest-first order. Ties read newest first, then by ID, so pages never overlap; any other value is HTTP 400. Items carry `suppression_reason` and `impacted_count` when [dependency suppression](/docs/alerting/#dependencies) applies (`suppression_reason` is `location_offline` for a mesh alert held while one of its locations is silent), and `triage` when the alert has an [automatic triage](/docs/alerting/#ai-triage)",
            ],
            ["`GET /api/v1/alerts/recent`", "Recent alerts with bounded limit"],
            [
              "`GET /api/v1/alerts/stream`",
              "Authenticated server-sent event stream",
            ],
            ["`GET /api/v1/alerts/{id}`", "Alert detail; a labelable `triage` also carries `label_context`, and a [relapsed](/docs/alerting/#relapses) alert its `relapses` history (`number`, `recovered_at`, `reopened_at`). Every alert read reports `relapse_count` and, once it relapsed, `reopened_at`"],
            [
              "`POST /api/v1/alerts/{id}/acknowledge`",
              "Mark an open condition acknowledged; from then on it sends no reminders or further escalation ([acknowledging](/docs/alerting/#model))",
            ],
            [
              "`GET /api/v1/alert-actions/acknowledge`",
              "Public; token in `X-Action-Token`. Describes the alert a notification's [acknowledge link](/docs/alerting/#acknowledge-links) names and never changes it: `state` `pending`, `already` or `resolved` (HTTP 200) with `alert` (`subject`, `label`, `status`, `triggered_at`, `acknowledged_at`, and `open_path`, the alert's relative Alerts-page link) and `expires_at`, `expired` (410) or `invalid` (404) with nothing else",
            ],
            [
              "`POST /api/v1/alert-actions/acknowledge`",
              "Public; token in `X-Action-Token`. Acknowledges that alert: `acknowledged` or, for an alert already acknowledged, `already` (both 200), `resolved` (409), `expired` (410), `invalid` (404). Only a POST that acknowledges (or fails with a server error) is audited, as `alert.acknowledge`",
            ],
            [
              "`POST /api/v1/alerts/{id}/resolve`",
              "Manually close an alert lifecycle; a manually resolved alert never reopens as a [relapse](/docs/alerting/#relapses)",
            ],
            [
              "`POST /api/v1/alerts/bulk/acknowledge`",
              "Write; acknowledge many alerts, body `{\"ids\": [...]}` (1-500). Never all-or-nothing: HTTP 200 with `items` (the alerts acknowledged, in their new state) and `failed` (`{id, reason}`, reason `not_found` (missing, another tenant's, or its monitor was deleted), `already_acknowledged` or `already_resolved`). Each requested alert gets its own `alert.acknowledge` audit event, as the single endpoint records it, with `details.bulk`",
            ],
            [
              "`POST /api/v1/alerts/bulk/resolve`",
              "Write; resolve many open alerts, same body and response shape (reason `not_found` or `already_resolved`), one `alert.resolve` audit event per alert",
            ],
            [
              "`POST /api/v1/alerts/{id}/unacknowledge`",
              "Write; return an acknowledged alert to `active`, resuming its notifications counted from now (HTTP 404 if it is not acknowledged)",
            ],
            [
              "`POST /api/v1/alerts/{id}/snooze`",
              "Write; mute an open alert's reminders and unpaged escalation routes, body `{\"duration_minutes\": N}` or `{\"until\": \"<RFC 3339>\"}` (exactly one, 1 minute to 7 days ahead, else HTTP 400); replaces a running snooze",
            ],
            [
              "`POST /api/v1/alerts/{id}/unsnooze`",
              "Write; end a running snooze now (HTTP 404 if the alert is not snoozed)",
            ],
            [
              "`POST /api/v1/alerts/bulk/unacknowledge`, `/bulk/snooze`, `/bulk/unsnooze`",
              "Write; the same for many alerts, body `{\"ids\": [...]}` (plus the snooze fields for `/bulk/snooze`), response shaped like bulk acknowledge with reasons `not_found`, `already_resolved`, `not_acknowledged` (unacknowledge) or `not_snoozed` (unsnooze); one `alert.unacknowledge`, `alert.snooze` or `alert.unsnooze` audit event per alert",
            ],
            [
              "`POST /api/v1/alerts/{id}/triage/label`",
              "Write; confirm or correct a ready triage as an [AI label](#ai-labels)",
            ],
            [
              "`GET /api/v1/alerts/{id}/deliveries`",
              "The alert's [notification delivery history](/docs/alerting/#delivery-history) across its channels, oldest first; `page`, `page_size` (default 50, max 200)",
            ],
            [
              "`GET /api/v1/alert-channels`",
              "List configured channels",
            ],
            [
              "`POST /api/v1/alert-channels`",
              "Create a plugin-backed channel",
            ],
            [
              "`GET /api/v1/alert-channels/{id}`",
              "Read channel with protected config masked",
            ],
            [
              "`PATCH /api/v1/alert-channels/{id}`",
              "Update config or active state",
            ],
            [
              "`DELETE /api/v1/alert-channels/{id}`",
              "Delete a channel",
            ],
            [
              "`POST /api/v1/alert-channels/{id}/test`",
              "Send a real test notification; recorded in the channel's delivery history as a test",
            ],
            [
              "`GET /api/v1/alert-channels/{id}/deliveries`",
              "The channel's delivery history, test sends included, newest first; `outcome` (comma-separated: `delivered`, `failed`, `permanent_failure`, `dropped`), `page`, `page_size` (default 50, max 200)",
            ],
            [
              "`GET /api/v1/alert-channel-plugins`",
              "List channel plugin form manifests",
            ],
            [
              "`GET /api/v1/alert-channel-plugins/{type}`",
              "Get one plugin manifest",
            ],
            [
              "`GET /api/v1/notification-settings`",
              "Read tenant defaults, reminders, anomaly and auto-incident settings, and the relapse reopen cooldown (`alert_reopen_cooldown_minutes`)",
            ],
            [
              "`PUT /api/v1/notification-settings`",
              "Replace tenant notification settings; fields left out keep their value. `alert_reopen_cooldown_minutes` outside 0-1,440 is refused with 400",
            ],
          ],
        },
        {
          type: "callout",
          tone: "warning",
          title: "Alert policies are gone",
          text:
            "All `/api/v1/alert-policies` methods return HTTP `410 Gone`. The policy-count compatibility endpoints (`/alerts/counts/by-policy`, `/alerts/counts/monitors-by-policy`) are removed and return `404`, and monitor, alert and incident responses no longer carry alert-policy fields. See [retired alert policies](/docs/alerting/#retired-policies).",
        },
        {
          type: "paragraph",
          text:
            "Alert reads (list, detail, recent alerts, and the acknowledge and resolve responses) and the `alerts[]` of `GET /incidents/{id}` include a read-only `triage` object when the alert has a triage row. The object is omitted when there is no row, and stream events never carry it. Fields that do not apply are `null`: `id`, `status` (`pending`, `ready`, `failed`, `skipped`), `hypothesis` (catalogue key) and `title`, `confidence` (`low`, `medium`, `high`) and `summary` when ready, `skip_reason` (`resolved`, `cooldown`, `not_modeled`, `disabled`) when skipped, `error_message` (a fixed string) when failed, `created_at` (claim time), `completed_at`, `labelled`, and `labelable` (ready and at least one decision was sent to the model). Only `GET /alerts/{id}` adds `label_context`, in the same shape as an incident analysis's, when the triage is labelable.",
        },
        {
          type: "paragraph",
          text:
            "Delivery history rows carry `id`, `alert_id` (`null` for a test send), `channel_id`, `channel_name`, `channel_type`, `event_type`, `recipient` (masked, per recipient on SMS, else `null`), `attempt`, `path` (`sync`: the alerter, or the API for a test; `async`: a delivery worker), `test`, `outcome` (`delivered`, `failed`, `permanent_failure`, `dropped`), `reason` (`resolved`, `unacknowledged`, `muted`, `muted_requeued`, `channel_inactive`, `channel_changed`, `egress_blocked`, `invalid_config`, `plugin_missing`, `retries_exhausted`, `reopened`, `earlier_episode`, or `null`; treat unknown values as text), `error` (sanitized), `provider_status`, `duration_ms`, `alert_kind`, `monitor_name`, `source_location_name` and `target_location_name` (an offline-location or mesh-edge alert's subject) and `created_at`; a page has `items`, `page`, `page_size` and `total`. An alert or channel of another workspace is a `404`. Channel reads (list, detail and the update response) add `last_delivered_at`, `last_failed_at` and `failing`: a failure in the last 24 hours with no success since, test sends included.",
        },
      ],
    },
    {
      id: "incidents",
      title: "Incident endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Purpose"],
          rows: [
            ["`GET /api/v1/incidents`", "List incidents (paginated; `total` counts all, `open_total` counts unresolved)"],
            ["`POST /api/v1/incidents`", "Create an incident"],
            ["`GET /api/v1/incidents/{id}`", "Get full incident context"],
            ["`PATCH /api/v1/incidents/{id}`", "Update metadata"],
            [
              "`POST /api/v1/incidents/{id}/state`",
              "Transition lifecycle state",
            ],
            [
              "`POST /api/v1/incidents/{id}/timeline`",
              "Add an internal note, public update, or supported timeline event",
            ],
            [
              "`POST /api/v1/incidents/{id}/alerts`",
              "Attach an alert",
            ],
            [
              "`DELETE /api/v1/incidents/{id}/alerts/{alertId}`",
              "Detach an alert",
            ],
            [
              "`POST /api/v1/incidents/{id}/monitors`",
              "Attach a monitor",
            ],
            [
              "`DELETE /api/v1/incidents/{id}/monitors/{monitorId}`",
              "Detach a monitor",
            ],
            [
              "`PUT /api/v1/incidents/{id}/status-pages/{statusPageId}`",
              "Publish incident to one status page",
            ],
            [
              "`DELETE /api/v1/incidents/{id}/status-pages/{statusPageId}`",
              "Unpublish from one status page",
            ],
            [
              "`POST /api/v1/incidents/{id}/ai-analysis`",
              "Queue asynchronous local AI analysis; a queueing failure records the run as failed",
            ],
            [
              "`GET /api/v1/incidents/{id}/ai-analysis`",
              "Read pending, ready, or failed analysis state",
            ],
            [
              "`POST /api/v1/incidents/{id}/ai-analysis/label`",
              "Write; confirm or correct a ready analysis as an [AI label](#ai-labels)",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "A ready analysis that can be labelled also carries `label_context` on the analysis GET and on `GET /incidents/{id}`: `catalogue_version`, the incident-level `predicted` key, the selectable `choices` (`key`, `title`), one entry per monitor decision (`id`, `monitor_id`, `monitor_name`, which is null once the monitor is purged, and `predicted`), and the current `label` or null. It is omitted for pending, failed and legacy analyses, analyses that sent no decisions, and analyses completed before labels existed. The analysis GET and `GET /incidents/{id}` also add `monitor_names`, a map from each monitor ID cited in `metadata` (evidence references and incomplete-evidence notes) to the monitor's current name; purged monitors are absent, and the map is omitted when nothing resolves.",
        },
      ],
    },
    {
      id: "ai-labels",
      title: "AI label endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Who and purpose"],
          rows: [
            [
              "`POST /api/v1/incidents/{id}/ai-analysis/label`",
              "Editor, admin, superadmin or write key; label an incident analysis",
            ],
            [
              "`POST /api/v1/alerts/{id}/triage/label`",
              "Editor, admin, superadmin or write key; label an alert's automatic triage",
            ],
            [
              "`POST /api/v1/monitors/dependency-suggestions/label`",
              "Editor, admin, superadmin or write key; label a dependency suggestion",
            ],
            [
              "`POST /api/v1/ai-labels/export`",
              "Tenant admin or superadmin session only (no API key); download training rows",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Bodies are strict JSON up to 64 KiB, and unknown fields are rejected with `validation_error`, so evidence can never be supplied: the server copies it from the stored decision snapshot or recomputes it. Labelling never calls the model and works with local AI disabled. A label is one row per analysis, triage or unordered monitor pair; sending again replaces the verdict and answers (latest wins). Every label route returns the label: `subject_type`, `subject_id` (analyses and triages only), `verdict`, `incident_label` (for a triage, its alert-level cause), `answers` keyed by opaque decision ID (`label`, plus `source`: `operator`, `confirmed` or `propagated`), `catalogue_version`, `model_version`, `labeled_by` (null for API keys) and `labeled_at`.",
        },
        {
          type: "code",
          language: "json",
          title: "Incident analysis label",
          code:
            '{\n  "analysis_id": "<optional; defaults to the newest ready analysis>",\n  "verdict": "corrected",\n  "incident_label": "dns_failure",\n  "answers": { "<decision id>": "insufficient_evidence" }\n}',
        },
        {
          type: "paragraph",
          text:
            "`verdict` is `confirmed` or `corrected`. Confirming keeps every decision's shown answer and accepts `incident_label` only when it equals the prediction; correcting requires an `incident_label` from the analysis's choices. Optional `answers` override single decisions. Errors: `400 validation_error` (bad verdict, a cause or override that is not a choice of that decision, unknown decision ID), `404 not_found` (incident or `analysis_id` not in this tenant), `409 analysis_not_ready` (pending, failed, or no ready analysis), `409 analysis_not_labelable` (legacy, no-decision, or pre-label analysis).",
        },
        {
          type: "code",
          language: "json",
          title: "Alert triage label",
          code:
            '{\n  "verdict": "corrected",\n  "label": "dns_failure",\n  "answers": { "<decision id>": "insufficient_evidence" }\n}',
        },
        {
          type: "paragraph",
          text:
            "The triage label works like the incident analysis label, with `label` in place of `incident_label`. Confirming accepts `label` only when it equals the triage's hypothesis, and correcting requires one of its choices. The label is stored with subject type `alert_triage`, and its evidence comes from the triage's stored decision snapshot. Errors: `400 validation_error` (bad verdict, a cause or override that is not a choice, unknown decision ID, unknown fields), `404 not_found` (alert not in this tenant), `409 triage_not_ready` (no triage, or one that is pending, failed or skipped), `409 triage_not_labelable` (the triage sent no decisions).",
        },
        {
          type: "code",
          language: "json",
          title: "Dependency suggestion label",
          code:
            '{\n  "monitor_id": "<dependent monitor>",\n  "depends_on_id": "<suggested upstream>",\n  "verdict": "rejected",\n  "corrected": "reversed"\n}',
        },
        {
          type: "paragraph",
          text:
            "`verdict` is `confirmed` or `rejected`; `corrected` is allowed only with `rejected` and is `reversed`, `shared_upstream`, `insufficient_evidence` or `no_dependency` (the default). Either orientation addresses the same pair. Errors: `400 validation_error` (identical or malformed IDs, bad verdict), `404 not_found` (a monitor is not a live monitor of this tenant), `409 pair_evidence_unavailable` (the pair is no longer a candidate: disabled, a group, outside the 250-monitor set, or no shared signal left).",
        },
        {
          type: "paragraph",
          text:
            "Export takes an optional body with `since` and `until` (RFC 3339, a half-open window on the label's last update) and `subject_types` (`incident_analysis`, `alert_triage`, `dependency_pair`); an empty body exports everything, and an inverted window or unknown type is a `validation_error`. It returns `application/x-ndjson` as `probara-ai-labels-YYYYMMDD.jsonl` with `X-Probara-Export-Rows` and `X-Probara-Export-Skipped` headers: one training row per decision, and rows whose stored evidence fails validation are skipped and counted. Triage rows share a split group with the earliest incident that links the alert, or form their own group when none does. More than 5,000 labels or 20,000 rows returns `400 export_too_large`; narrow the window. Rows contain no identifiers (see [security](/docs/security/#notifications-integrations-ai)).",
        },
      ],
    },
    {
      id: "status-page-api",
      title: "Status page endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Purpose"],
          rows: [
            ["`POST /api/v1/status-pages`", "Create a page"],
            ["`GET /api/v1/status-pages`", "List pages"],
            ["`GET /api/v1/status-pages/{id}`", "Get page configuration"],
            ["`PATCH /api/v1/status-pages/{id}`", "Update page and settings"],
            ["`DELETE /api/v1/status-pages/{id}`", "Delete a page"],
            [
              "`GET /api/v1/status-pages/{id}/template`",
              "Read published/draft/version state",
            ],
            [
              "`DELETE /api/v1/status-pages/{id}/template`",
              "Reset to the built-in template as a new version",
            ],
            [
              "`GET /api/v1/status-pages/{id}/template/default`",
              "Export a built-in template source: the default, or `?name=classic` for Classic (any other name is a `400`)",
            ],
            [
              "`GET /api/v1/status-pages/{id}/template/versions/{version}/source`",
              "Read archived version source",
            ],
            [
              "`PUT /api/v1/status-pages/{id}/template/draft`",
              "Validate and save the one draft",
            ],
            [
              "`DELETE /api/v1/status-pages/{id}/template/draft`",
              "Discard draft",
            ],
            [
              "`POST /api/v1/status-pages/{id}/template/publish`",
              "Publish draft and archive current source",
            ],
            [
              "`POST /api/v1/status-pages/{id}/template/revert`",
              "Republish archived source as a new version",
            ],
            [
              "`GET /api/v1/status-pages/{id}/access-tokens`",
              "List the page's kiosk tokens (never their values), revoked ones included",
            ],
            [
              "`POST /api/v1/status-pages/{id}/access-tokens`",
              "Create a kiosk token (`{\"label\"}`); the only response carrying the token",
            ],
            [
              "`POST /api/v1/status-pages/{id}/access-tokens/{accessTokenId}/revoke`",
              "Revoke a kiosk token (idempotent)",
            ],
            [
              "`GET /api/v1/status-pages/{id}/subscribers/summary`",
              "The page's [email subscribers](/docs/status-pages/#email-subscribers) without addresses: `counts`, the per-page `limit`, `mail_ready`, `mail_problems` and `recent` (the latest notices: `kind`, `status`, `skip_reason`, and how many deliveries were `sent`, `waiting`, `failed`, `uncertain` or `skipped`, with a `last_error`). Any member",
            ],
            [
              "`GET /api/v1/status-pages/{id}/subscribers`",
              "Write access (403 otherwise: the addresses are personal data). The subscribers, newest first (`page`, `page_size`): `email`, `state` (`pending` or `confirmed`) and dates, with the summary's counts",
            ],
            [
              "`GET /api/v1/status-pages/{id}/subscribers/export`",
              "Write access. Every subscriber as CSV (`email,state,subscribed_at,confirmed_at`). Audited as `status-page.subscribers-export`",
            ],
            [
              "`POST /api/v1/status-pages/{id}/subscribers/remove`",
              "Write; delete every subscriber (`{\"all\": true}`) or those at a domain (`{\"domain\": \"example.com\"}`); returns `{\"removed\"}`. Audited as `status-page.remove`",
            ],
            [
              "`POST /api/v1/status-pages/{id}/subscribers/{subscriberId}/remove`",
              "Write; delete one subscriber and what was still waiting to be mailed to them. Audited as `status-page.remove`",
            ],
            [
              "`POST /api/v1/public/status-pages/{slug}/subscribe`",
              "What the status-page service forwards a visitor's form to (`{\"email\"}`); answers only a request carrying `STATUS_PAGE_INTERNAL_TOKEN` in `X-Probara-Internal-Token`, `404` to anyone else. `202` `{\"state\": \"check_inbox\"}` for every address the page accepts, whatever its state; `400` for an address that is not a plain one, `404` for a page that takes no subscriptions (password and private pages included), `429` past a page limit",
            ],
            [
              "`POST /api/v1/public/status-page-subscriptions/confirm`",
              "Forwarded by the status-page service only (internal token as above); subscription token. `confirmed` (200, also when already), `expired` (410), `invalid` (404), with `page_title` and `page_slug` when valid. Audited as `status-page.subscriber-confirm`",
            ],
            [
              "`GET /api/v1/public/status-page-subscriptions/unsubscribe`",
              "Public; a browser opening the one-click URL is redirected (303) to the page's unsubscribe confirmation, token in the fragment. Never unsubscribes",
            ],
            [
              "`POST /api/v1/public/status-page-subscriptions/unsubscribe`",
              "Public; subscription token (RFC 8058 one-click, any body). Deletes the address whatever the page's visibility: `unsubscribed` (200, also when already, with `page_title`), `expired` (410), `invalid` (404). Audited as `status-page.subscriber-unsubscribe` with a hash of the address",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Create and update take `visibility` (`public`, `unlisted`, `password`, `private`) and a write-only `password`; reads return `visibility` and `has_password`. See [visibility and kiosk tokens](/docs/status-pages/#visibility). Turning `settings.enable_email_subscriptions` on is refused with `400` while subscriber mail is not configured on the API. Publishing an incident (`PUT /api/v1/incidents/{id}/status-pages/{statusPageId}`) takes an optional `public_title` (1-200 characters; empty returns to the default): what the page, its subscribers and visitor notifications see instead of the incident's own title. An automatically created incident always has one, \"Service disruption\" with the page's component names, because its own title names the monitor; publications report `public_title` and `auto_published`.",
        },
        {
          type: "table",
          columns: ["Template-library route", "Purpose"],
          rows: [
            ["`GET /api/v1/status-page-templates`", "List tenant template metadata"],
            ["`POST /api/v1/status-page-templates`", "Create a validated library entry"],
            [
              "`GET /api/v1/status-page-templates/{templateId}`",
              "Get entry metadata",
            ],
            [
              "`GET /api/v1/status-page-templates/{templateId}/source`",
              "Retrieve source",
            ],
            [
              "`PATCH /api/v1/status-page-templates/{templateId}`",
              "Rename/update source",
            ],
            [
              "`DELETE /api/v1/status-page-templates/{templateId}`",
              "Delete library entry",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "The separate status-page service exposes unauthenticated `GET /public/status/{slug}`, `/data`, and `/stream`, the [feed, `summary.json` and badges](/docs/status-pages/#feed-summary-badges), plus [draft preview](/docs/status-pages/#preview-security), and forwards the [subscribe form and subscription links](/docs/status-pages/#email-subscribers) to the public API routes above. Do not use those public routes to mutate configuration.",
        },
      ],
    },
    {
      id: "passive-api",
      title: "Agent and push endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Authorization and purpose"],
          rows: [
            [
              "`POST /api/v1/otlp/v1/metrics`",
              "Tenant write API key (Bearer) plus `X-Probara-Agent-Id`; OTLP/HTTP metric ingest for [collector agents](/docs/agents/#reporting)",
            ],
            [
              "`POST /api/v1/agent/metrics`",
              "Retired legacy-agent ingest (sunset 18 Nov 2026): an authenticated request gets `410 Gone`, a JSON `error` naming the OTLP endpoint, and a `Link: </api/v1/otlp/v1/metrics>; rel=\"successor-version\"` header. The body is not read and nothing is stored",
            ],
            [
              "`GET /api/v1/monitors/{id}/agent/install`",
              "Authenticated; generated install command/information incl. `collector_config` and `collector_version`",
            ],
            [
              "`GET /api/v1/monitors/{id}/agent/config.yaml`",
              "Authenticated; raw collector YAML for one `platform` (linux/darwin/windows)",
            ],
            [
              "`GET /api/v1/monitors/{id}/agent/install/script.sh`",
              "Authenticated Unix installer",
            ],
            [
              "`GET /api/v1/monitors/{id}/agent/install/script.ps1`",
              "Authenticated Windows installer",
            ],
            [
              "`GET /api/v1/monitors/{id}/agent/uninstall/script.sh`",
              "Authenticated Unix uninstaller",
            ],
            [
              "`GET /api/v1/monitors/{id}/agent/uninstall/script.ps1`",
              "Authenticated Windows uninstaller",
            ],
            [
              "`GET /api/v1/monitors/{id}/metrics/series`",
              "Authenticated; discover stored metric series for an agent monitor",
            ],
            [
              "`POST /api/v1/monitors/{id}/metrics/query`",
              "Authenticated (read-only despite POST, viewer-accessible); batch range queries — ≤12 queries, ≤50 series and ≤2,000 points per series per response, automatic raw-vs-rollup selection for ranges over 48 h or steps ≥1 h",
            ],
            [
              "`GET /api/v1/monitors/{id}/push/info`",
              "Authenticated generated push URL/config information",
            ],
            [
              "`GET /api/v1/push/{token}`",
              "Public capability token; success heartbeat plus query metrics",
            ],
            [
              "`POST /api/v1/push/{token}`",
              "Public capability token; status/error plus arbitrary metric values",
            ],
          ],
        },
        {
          type: "callout",
          tone: "warning",
          title: "Capability URLs are credentials",
          text:
            "The API never records them itself: its request log replaces the token segment of `/push/{token}` and of every other route whose path parameter names a token or secret with that placeholder, and its `http_requests_total` / `http_request_duration_seconds` metrics are labelled by route pattern, never by path. Redact them in your own reverse proxies, access logs and tracing. [Agent installer](/docs/agents/#install) responses can embed a tenant API key supplied for installation and must be handled as secret output.",
        },
      ],
    },
    {
      id: "discovery-api",
      title: "Discovery endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Authorization and purpose"],
          rows: [
            [
              "`GET/POST /api/v1/discovery/integrations`",
              "Authenticated; list or create a [Kubernetes discovery](/docs/discovery/) integration. Create (write access) returns the collector token once; the first namespace becomes `home_namespace`. An integration carries `namespaces` (active), `home_namespace`, `pending_namespaces` (always an array) and `pending_status` (always an object of `{reason, checked_at}` per pending namespace with a recorded skip)",
            ],
            [
              "`PATCH /api/v1/discovery/integrations/{id}`",
              "Write access; any of `name` (1–100 characters), `location_id` (an enabled location, `null` clears, absent keeps), `add_namespaces`, `remove_namespaces` (each at most 20). Added namespaces become pending; the home namespace cannot be removed; at most 20 namespaces active and pending together. Namespaces change only as this delta: an unknown field such as `namespaces` is a 400. Returns 200 with the integration (no token); an edit that changes nothing returns 200 and is not audited. See [Change namespaces](/docs/discovery/#namespaces)",
            ],
            [
              "`GET /api/v1/discovery/integrations/{id}/namespaces`",
              "Authenticated; `items`: home first, then the other active namespaces, then pending ones, each with `namespace`, `state` (`active`/`pending`), `home`, `reason` and `checked_at` (pending with a recorded skip only), `services` (stored, present or missing) and `linked_services` (linked to a monitor that is not deleted), counted whatever the state",
            ],
            [
              "`DELETE /api/v1/discovery/integrations/{id}`",
              "Write access; removes inventory and links, keeps monitors",
            ],
            [
              "`POST /api/v1/discovery/integrations/{id}/rotate-token`",
              "Write access; returns a new collector token and invalidates the old one",
            ],
            [
              "`GET /api/v1/discovery/integrations/{id}/coverage`",
              "Authenticated; `page`, `q` (service or namespace), `gaps=true`, `sort=name|gaps` apply across all services in the integration's active namespaces; `summary` is unfiltered. `summary.missing` counts `resource_missing` only, `summary.missing_grace` counts `resource_missing_grace`. `inventory_stale` is reported once at the top level and prefixed to every row's `gaps`, but the summary counts, `gaps=true` and `sort=gaps` ignore it",
            ],
            [
              "`POST /api/v1/discovery/services/{id}/approve`",
              "Write access; create and link a monitor from a suggestion. Returns `{monitor_id, created}` with 200; a repeat for an already linked suggestion returns that monitor with `created: false`, writes nothing and is not audited",
            ],
            [
              "`POST /api/v1/discovery/services/{id}/links`, `DELETE …/links/{monitorID}`",
              "Write access; explicitly link or unlink an existing monitor",
            ],
            [
              "`GET /api/v1/discovery-collectors/{id}/config`, `POST …/snapshot`",
              "Integration-scoped collector token only (Bearer); never valid on other routes. Config returns `{namespaces, pending, revision}`; a snapshot reports pending namespaces it could not scan in `skipped` (`{namespace: reason}`)",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "`POST /api/v1/discovery-collectors/{id}/snapshot` returns 204 when the snapshot is applied, 401 for a missing or malformed bearer, 404 for an unknown integration or wrong token, 400 for an invalid body (unknown JSON fields are ignored, so a newer collector still syncs; known fields are fully validated), 409 for a stale or replayed revision (no `Retry-After`), 409 with `Retry-After: 10` when it scanned a namespace that was removed meanwhile (not counted against the rate limit), 429 `rate_limited` with `Retry-After` (whole seconds) when a snapshot was applied, or refused with 422, less than 60 seconds earlier, and 422 `inventory_limit` when the integration would store more than 10,000 resources after reconciling its active namespaces (pending namespaces that would exceed it are left pending as `inventory_limit` and the snapshot is applied without them). A refused snapshot leaves the inventory, revision and last-seen time unchanged; a 422 still counts against the rate limit, since it did the reconciliation work. The token and the rate limit are checked before the body of up to 4 MiB is read.",
        },
      ],
    },
    {
      id: "admin-api",
      title: "Administration endpoints",
      blocks: [
        {
          type: "table",
          columns: ["Method and path", "Required role and purpose"],
          rows: [
            [
              "`GET /api/v1/auth-context`",
              "Authenticated; effective credential, tenant, role, and scope",
            ],
            [
              "`GET /api/v1/tenants`",
              "Admin session; list membership-filtered tenants or all for superadmin",
            ],
            [
              "`GET /api/v1/tenants/overview`",
              "Superadmin; every live [workspace](/docs/administration/#workspaces) with `member_count`, `monitor_count` and `protected` (cannot be deleted)",
            ],
            [
              "`POST /api/v1/tenants`",
              "Superadmin; create a workspace from `{\"name\"}` (1–100 characters, unique among live workspaces; `409` when taken)",
            ],
            [
              "`PATCH /api/v1/tenants/{id}`",
              "Superadmin; rename a workspace (`{\"name\"}`)",
            ],
            [
              "`DELETE /api/v1/tenants/{id}`",
              "Superadmin; delete a workspace for good. The body `{\"confirm_name\"}` must repeat its name (`400` otherwise); `409` for the default workspace, the SSO provisioning one and the last one. Answers `{id, name, deleted_at}`; the data is purged in the background",
            ],
            [
              "`GET /api/v1/tenant-settings`",
              "Authenticated; read retention and dashboard tags",
            ],
            [
              "`PATCH /api/v1/tenant-settings`",
              "Tenant admin; update retention/dashboard tags",
            ],
            [
              "`GET /api/v1/api-keys`",
              "Authenticated tenant context; list safe key metadata",
            ],
            [
              "`POST /api/v1/api-keys`",
              "Tenant admin; create and return secret once",
            ],
            [
              "`DELETE /api/v1/api-keys/{id}`",
              "Tenant admin; revoke",
            ],
            [
              "`GET /api/v1/audit-log`",
              "Tenant admin; filtered, sortable [audit records](/docs/administration/#audit)",
            ],
            [
              "`GET /api/v1/audit-log/actions`",
              "Tenant admin; distinct action catalog",
            ],
            [
              "`GET /api/v1/ai-settings`",
              "Authenticated; workspace switch, installation switch, cached local-service readiness, and the auto-triage settings (`auto_triage_enabled`, `triage_delay_seconds`, `triage_cooldown_seconds`, `triage_max_per_hour`, `triage_notifications_enabled`)",
            ],
            [
              "`PUT /api/v1/ai-settings`",
              "Authorized write; partial update of `enabled` and the five auto-triage fields (at least one; ranges in [AI settings](/docs/administration/#ai-settings)); unknown fields are rejected",
            ],
            [
              "`POST /api/v1/ai-settings/test`",
              "Fresh local-service readiness probe; refreshes this replica's readiness cache",
            ],
            [
              "`GET /api/v1/users`",
              "Superadmin; list platform users",
            ],
            [
              "`POST /api/v1/users`",
              "Superadmin; create user and memberships",
            ],
            [
              "`GET /api/v1/users/{id}`",
              "Superadmin; user detail",
            ],
            [
              "`PATCH /api/v1/users/{id}`",
              "Superadmin; update role/auth/membership fields",
            ],
            [
              "`DELETE /api/v1/users/{id}`",
              "Superadmin; delete subject to last-admin/self safeguards",
            ],
            [
              "`POST /api/v1/users/{id}/unlock`",
              "Superadmin; lift a password sign-in lockout and clear the failure count; returns `was_locked`",
            ],
            [
              "`POST /api/v1/users/{id}/invite`",
              "Superadmin; invite the user (`method` `password`: a 7-day set-your-password link for an account without one; `sso`: a note to sign in with SSO). Emailed when possible, else the response's `link` is returned once",
            ],
            [
              "`POST /api/v1/users/{id}/password-reset`",
              "Superadmin; a 1-hour reset link for a password account, emailed when possible, else returned once in `link`",
            ],
            [
              "`POST /api/v1/users/{id}/reset-2fa`",
              "Superadmin; turn the user's two-factor sign-in off (lost device); returns `was_enabled`",
            ],
            [
              "`GET /api/v1/users/{id}/sessions`",
              "Superadmin; the user's live sessions (`client`, `ip`, `auth_method`, `created_at`, `last_used_at`, `expires_at`)",
            ],
            [
              "`DELETE /api/v1/users/{id}/sessions/{sessionId}`",
              "Superadmin; sign one of the user's sessions out",
            ],
            [
              "`DELETE /api/v1/users/{id}/sessions`",
              "Superadmin; sign the user out everywhere (your own account: everywhere else); returns `revoked`",
            ],
            [
              "`GET /api/v1/account/sessions`",
              "Signed-in browser session only (no API key or MCP token); your live sessions, `current` marking this one",
            ],
            [
              "`DELETE /api/v1/account/sessions/{id}`",
              "Signed-in browser session only; sign one of your sessions out",
            ],
            [
              "`POST /api/v1/account/sessions/revoke-others`",
              "Signed-in browser session only; sign out everywhere but this session; returns `revoked`",
            ],
            [
              "`GET /api/v1/account/security`",
              "Signed-in browser session only; your sign-in method, email address and pending change, whether email is delivered, and two-factor state",
            ],
            [
              "`POST /api/v1/account/password`",
              "Signed-in browser session only; change your password (`current_password`, `new_password`); signs out your other sessions and revokes your MCP connections, returns `revoked`",
            ],
            [
              "`POST /api/v1/account/email`",
              "Signed-in browser session only; request an email change (`current_password`, `new_email`), confirmed through the new address",
            ],
            [
              "`POST /api/v1/account/two-factor/setup`, `/enable`, `/disable`, `/recovery-codes`",
              "Signed-in browser session only; enrol an authenticator (`current_password`, then a `code`), turn it off or replace the recovery codes (`current_password` and `code`). A wrong current password or code is `400`, a locked account `429`",
            ],
            [
              "`GET /api/v1/oidc-group-mappings`",
              "Superadmin; list OIDC group→role mappings, groups seen at past SSO logins, and groups-claim config facts",
            ],
            [
              "`POST /api/v1/oidc-group-mappings`",
              "Superadmin; map an IdP group to a tenant role or platform superadmin",
            ],
            [
              "`PATCH /api/v1/oidc-group-mappings/{id}`",
              "Superadmin; change a mapping's role and/or display label",
            ],
            [
              "`DELETE /api/v1/oidc-group-mappings/{id}`",
              "Superadmin; remove a mapping",
            ],
          ],
        },
      ],
    },
    {
      id: "sse",
      title: "Server-sent events",
      blocks: [
        {
          type: "paragraph",
          text:
            "`GET /api/v1/alerts/stream` is an authenticated tenant alert stream. The public status-page service exposes a different slug-scoped stream at `/public/status/{slug}/stream`. Use a native EventSource-compatible client where cookie authentication is required, or a streaming HTTP client that can attach the bearer key. Event types are `alert_created`, `alert_acknowledged`, `alert_resolved` and `alert_updated` (an unacknowledge, snooze or unsnooze); ignore types you do not handle.",
        },
        {
          type: "code",
          language: "bash",
          title: "Inspect an alert stream",
          code:
            "curl -N \\\n  -H 'Authorization: Bearer pk_<secret>' \\\n  \"$PROBARA_API_ORIGIN/api/v1/alerts/stream\"",
        },
        {
          type: "list",
          items: [
            "Reconnect with backoff after network or proxy interruption.",
            "Treat events as refresh/invalidation signals and refetch durable resource state.",
            "Keep proxy buffering disabled for the streaming route.",
            "Do not assume the stream is a replayable audit log.",
          ],
        },
      ],
    },
    {
      id: "safe-clients",
      title: "Build a safe client",
      blocks: [
        {
          type: "list",
          items: [
            "Set explicit HTTP timeouts and retry only operations whose idempotency you understand.",
            "Retry GET requests with bounded exponential backoff; do not blindly retry create, run-now, import execution, notification tests, or incident timeline writes.",
            "Use import preview before import execution and monitor test before saving complex check configuration.",
            "Respect `401`, `403`, `404`, `409`, `410`, `422`, and rate/transport failures as distinct conditions.",
            "Send `***`, or leave the field out, to keep a masked designated secret field on a monitor; send an empty string when you deliberately want to clear it. Notification channel configs differ: an empty string also keeps the stored secret, and `null` clears an optional one (a required one is then rejected by validation).",
            "Page collections and retain returned coverage metadata for analytics.",
            "Store full API keys only in a secret manager; the API returns them once.",
            "Log resource IDs and status codes without logging bearer keys, push tokens, installer output, WebSocket headers, connection strings, or webhook secrets.",
          ],
        },
        {
          type: "callout",
          tone: "info",
          title: "Use auth-context for diagnostics",
          text:
            "When a request is unexpectedly forbidden, `GET /api/v1/auth-context` shows the effective credential type, tenant, tenant role, and key scope without requiring a guess about middleware precedence.",
        },
      ],
    },
    {
      id: "openapi",
      title: "OpenAPI document",
      blocks: [
        {
          type: "paragraph",
          text:
            "`GET /api/v1/openapi.json` returns an OpenAPI 3.1 description of the REST API. It needs a credential like any other route (an API key of either scope or a signed-in session) and is not workspace-scoped; anonymous requests get 401. There is no interactive documentation UI. Send `Accept-Encoding: gzip` for a compressed copy; the answer carries an `ETag` and `Cache-Control: private, max-age=300`, so `If-None-Match` revalidates with a 304. If the document could not be generated at startup the API still runs and this route answers 503 `openapi_unavailable`.",
        },
        {
          type: "code",
          language: "bash",
          title: "Download the document",
          code:
            "curl \\\n  -H 'Authorization: Bearer pk_<secret>' \\\n  -o probara-openapi.json \\\n  \"$PROBARA_API_ORIGIN/api/v1/openapi.json\"",
        },
        {
          type: "definitions",
          items: [
            {
              term: "Generated, not written",
              description:
                "The document is built from the same catalog as the [MCP tools](/docs/mcp/#tools) and checked against the router when the API starts: every routed `/api/v1` operation is described, or listed with the reason under `x-probara-not-described` (browser sign-in, OAuth and MCP protocol routes, acknowledge and unsubscribe links, the discovery collector, retired routes). An operation's `operationId` is its MCP tool name. A copy is committed in the repository as `api/openapi.json`.",
            },
            {
              term: "What it covers",
              description:
                "Path, query and body parameters with JSON schemas; the `tenant_id` parameter on workspace-scoped operations; which operations need write access or a tenant admin, superadmin or signed-in session (those list only the session scheme); success responses reflected from the handlers' response types; and the shared 400, 401, 403 and 429 answers. Monitor `config` lists each type's secret fields under `x-probara-secret-fields`. Push heartbeats, OTLP export and the alert stream are described too.",
            },
            {
              term: "What it does not promise",
              description:
                "Response objects are open: new fields can appear in any release. Request schemas do not mark every required field; the API's validation message is authoritative. Error answers other than the shared ones are described generically, and a few low-level paths answer plain text. `info.version` is the API's build version.",
            },
          ],
        },
      ],
    },
  ],
};
