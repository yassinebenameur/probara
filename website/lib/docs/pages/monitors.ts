import type { DocPage } from "../types";

export const MONITORS_PAGE: DocPage = {
  slug: "monitors",
  group: "Use Probara",
  title: "Monitors",
  description:
    "Configure active, passive, grouped, database, broker, WebSocket, Prometheus query, and synthetic monitors.",
  eyebrow: "Product guide",
  readingTime: "35 min read",
  keywords: [
    "HTTP monitor",
    "synthetic monitoring",
    "database monitoring",
    "monitor configuration",
    "uptime",
  ],
  sections: [
    {
      id: "monitor-model",
      title: "Monitor model",
      intro:
        "A monitor combines a type-specific check configuration with scheduling, state confirmation, [notification routing](/docs/alerting/#routing), dependencies, and optional [execution locations](/docs/locations/).",
      blocks: [
        {
          type: "table",
          columns: ["Field", "Meaning", "Constraints and defaults"],
          rows: [
            ["`name`", "Tenant-visible monitor name", "Required"],
            [
              "`type`",
              "Execution or aggregation implementation",
              "Immutable in normal editing; see supported types below",
            ],
            [
              "`config`",
              "Type-specific JSON object",
              "Validated independently for every type",
            ],
            [
              "`interval_seconds`",
              "Time between scheduled runs or expected passive reports",
              "10–86,400 seconds (at least 3,600 for [domain monitors](#domain), 60 for SIP test calls)",
            ],
            [
              "`timeout_seconds`",
              "Maximum active-check duration",
              "Positive and shorter than `interval_seconds` for active types",
            ],
            [
              "`enabled`",
              "Whether the monitor is scheduled/evaluated",
              "Disabled monitors do not execute or maintain availability alerts",
            ],
            [
              "`tags`",
              "Search, dashboard-grouping, and filtering labels",
              "Stored as a tenant-scoped list",
            ],
            [
              "`consecutive_failures_threshold`",
              "Failures required before temporal state becomes down",
              "1–10",
            ],
            [
              "`recovery_threshold`",
              "Passing checks in a row a down monitor needs before it is up again — see [recovery confirmation](#scheduling-and-state)",
              "1–10, default 1 (up on the first passing check)",
            ],
            [
              "`notification_mode`",
              "Use tenant defaults or monitor-specific routes",
              "`default` or `custom`",
            ],
            [
              "`notification_channels`",
              "Custom channel assignments and escalation delay",
              "Each item has `channel_id` and non-negative `delay_seconds`",
            ],
            [
              "`alert_routing`",
              "Read-only reachability: whether this monitor's alerts notify anyone, and why not — see [notification routing](/docs/alerting/#routing)",
              "Computed per request; never accepted on write",
            ],
            [
              "`depends_on_ids`",
              "Upstream monitors used for root-cause annotation",
              "Tenant-scoped, live monitors; cycles rejected",
            ],
            [
              "`location_ids`",
              "Private worker locations selected for active execution",
              "Not supported for group, agent, or push monitors",
            ],
            [
              "`location_quorum`",
              "Down locations required for aggregate down state",
              "Clamped to 1 through the number of selected locations",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Read responses also expose identity and timestamps, `next_run_at`, the effective current state, `consecutive_successes` (passes counted so far toward confirming a recovery, non-zero only while down), maintenance status, member and dependency information, passive credentials where applicable, and per-location state on the detailed monitor view.",
        },
      ],
    },
    {
      id: "supported-types",
      title: "Supported monitor types",
      blocks: [
        {
          type: "table",
          columns: ["Type", "What it verifies", "Scheduled active check"],
          rows: [
            ["`http`", "HTTP response, content, headers, JSON, TLS, and latency", "Yes"],
            ["`ping`", "ICMP echo: packet loss and round trip", "Yes"],
            ["`dns`", "DNS resolution and optional expected answers", "Yes"],
            ["`grpc`", "Standard gRPC health service status", "Yes"],
            ["`tcp`", "TCP connection and optional TLS handshake", "Yes"],
            ["`udp`", "[UDP datagram](#network-protocols) answered with a reply that matches", "Yes"],
            ["`ntp`", "[NTP server](#network-protocols) answers synchronised, within optional offset and stratum bounds", "Yes"],
            ["`ssh`", "SSH key exchange, optional host key pin, and optional password or private-key login", "Yes"],
            ["`sip`", "SIP `OPTIONS` ping, `REGISTER` auth probe, or `INVITE` test call (PDD, answer, ACK/BYE)", "Yes"],
            ["`websocket`", "WebSocket upgrade and optional message exchange", "Yes"],
            ["`prometheus`", "PromQL instant query compared against a numeric threshold", "Yes"],
            ["`domain`", "[Domain registration expiry](#domain) through RDAP, with WHOIS as the fallback", "Yes"],
            ["`smtp`", "[Mail server](#mail) greeting, `EHLO`, `STARTTLS` or TLS, and an optional `AUTH` login; never sends mail", "Yes"],
            ["`imap`", "[Mailbox server](#mail) greeting, `CAPABILITY`, `STARTTLS` or TLS, and an optional `LOGIN`; never opens a mailbox", "Yes"],
            ["`pop3`", "[Mailbox server](#mail) greeting, `CAPA`, `STLS` or TLS, and an optional `USER`/`PASS` login; never reads a message", "Yes"],
            ["`redis`", "Redis authentication, `PING`, and optional role", "Yes"],
            ["`postgres`", "PostgreSQL connect and optional query assertion", "Yes"],
            ["`mysql`", "MySQL connect and optional query assertion", "Yes"],
            ["`mssql`", "SQL Server connect and optional query assertion", "Yes"],
            ["`mongodb`", "MongoDB connectivity, optional topology constraint, and optional clusterMonitor cluster checks", "Yes"],
            ["`rabbitmq`", "AMQP handshake, authentication, and virtual-host access", "Yes"],
            ["`synthetic_api`", "A sequence of templated HTTP API steps", "Yes"],
            ["`synthetic_browser`", "A Chromium browser journey", "Yes"],
            ["`group`", "Derived state from member monitors", "No"],
            ["`agent`", "Host metrics and freshness pushed by an [installed OpenTelemetry collector](/docs/agents/#install)", "No"],
            ["`push`", "Token-based [passive heartbeat](/docs/agents/#push-config) freshness", "No"],
          ],
        },
        {
          type: "callout",
          tone: "info",
          title: "Import accepts every type in this table",
          text:
            "All types above can be created through the normal monitor API/UI, and the raw portable import path accepts the same registry of types. Exported secrets are masked, so re-imported monitors that rely on credentials still need those values re-entered before their checks pass.",
        },
      ],
    },
    {
      id: "scheduling-and-state",
      title: "Scheduling, confirmation, and quorum",
      blocks: [
        {
          type: "paragraph",
          text:
            "An active monitor runs on its interval. Both `failure` and `error` outcomes count toward consecutive failure confirmation. Before the threshold it is `suspect`; at the threshold it becomes `down`. Any successful effective result resets the failure counter and returns a suspect monitor to `up`. A `down` monitor returns to `up` after `recovery_threshold` successful results in a row (default 1, so the first one). Until then it stays `down` and keeps any open availability alert; it never opens a new one while passing (for example after a maintenance window ends), and the monitor page shows the progress as \"Recovering · 2 of 3 passing checks\". The unconfirmed time is downtime in the monitor's availability headline, its downtime periods and [SLAs](/docs/slas/), and status pages show the monitor down until the confirmation; surfaces that count check results (status-page uptime and bars, the dashboard's 24h and 1h figures, group analytics) count those passing checks as available. A failure while recovering restarts the count, pausing drops it, and a changed threshold applies from the next result. A monitor that was down when its results stopped (it reads `unknown` meanwhile) still owes the confirmation when they resume: its first passing check counts 1, it does not return it to `up`. The same holds for a location that goes silent while down, and for a location added to a monitor that is down; while such a location counts its passes it does not vote, so it never takes down a monitor whose other locations are healthy (a location whose worker was offline comes back without flapping its monitors). While recovering, an active monitor is rechecked every 20 seconds (or its interval, if shorter), so each extra pass costs about 20 seconds of downtime. SIP test calls and domain monitors are never rechecked faster than their interval, whose floor is a rate limit (a carrier's call rate, a registry's lookup limit), so they confirm at one check per interval; push and agent monitors recover at the pace their reports arrive. A change to `recovery_threshold` is recorded in the monitor's configuration history and restores like the other settings. Confirmed transitions drive the [availability alert lifecycle](/docs/alerting/#availability).",
        },
        {
          type: "paragraph",
          text:
            "A monitor selected for multiple locations maintains independent location state. The aggregate becomes `down` when down locations reach `location_quorum`; it becomes `degraded` when at least one location is down but the quorum is not met. If no location is down but one is suspect, the aggregate is suspect. Locations that have not reported are not counted as down. Each location confirms its own recovery against `recovery_threshold` before quorum is applied, so the aggregate leaves `down` once enough locations have confirmed to fall below the quorum.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Quorum is failure quorum",
          text:
            "A quorum of 2 means two locations must be down—not that two locations must be up. Disabled or deleted locations are removed from scheduling and the stored quorum is reduced when necessary.",
        },
      ],
    },
    {
      id: "http",
      title: "HTTP monitors",
      intro:
        "HTTP monitors support transport diagnostics and layered assertions on one response.",
      blocks: [
        {
          type: "table",
          columns: ["Variable", "Purpose"],
          rows: [
            ["`url`", "Required absolute `http://` or `https://` target"],
            [
              "`method`",
              "Required: `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, or `OPTIONS`",
            ],
            ["`headers`", "Request header map, stored and returned in plain text. A credential-named header (`Authorization`, `Proxy-Authorization`, `Cookie`, `X-API-Key`, `Api-Key`, `X-Auth-Token`, or any name containing `token`, `secret`, `password`, `apikey` or `api-key`, case-insensitive) is moved to `secret_headers` on every save"],
            ["`secret_headers`", "Request headers whose values are [secrets](#secrets): encrypted at rest and returned as `***`. Any header can be placed here; a name may not appear in both maps"],
            ["`basic_auth_username` / `basic_auth_password`", "Optional HTTP basic auth, sent as `Authorization: Basic`. The password is a secret; the username may not contain `:`, and basic auth cannot be combined with an `Authorization` header"],
            ["`body`", "Optional request body"],
            [
              "`expected_status`",
              "One accepted HTTP status code between 100 and 599",
            ],
            [
              "`expected_statuses`",
              "Additional individually accepted status codes",
            ],
            [
              "`expected_status_ranges`",
              "Accepted inclusive `{min,max}` ranges between 100 and 599",
            ],
            [
              "`expected_status_classes`",
              "Accepted classes such as `2xx`, up to `5xx`",
            ],
            [
              "`expected_body_substring` / `expected_body_regex`",
              "Legacy single body checks",
            ],
            [
              "`body_assertions`",
              "`contains`, `not_contains`, `regex`, or `not_regex` checks",
            ],
            [
              "`response_header_assertions`",
              "Header name plus `exists`, equality, containment, regex, and negative variants",
            ],
            [
              "`json_assertions`",
              "GJSON path plus existence, equality, text, regex, numeric, or boolean operation",
            ],
            [
              "`display_fields`",
              "Up to 5 `{label, path}` pairs (GJSON path) whose values from the latest response are shown on the monitors list; never assertions",
            ],
            [
              "`case_insensitive`",
              "Optional case-insensitive text comparison where supported",
            ],
            [
              "`max_latency_ms`",
              "Fail the monitor when total response latency exceeds this limit",
            ],
            [
              "`follow_redirects` / `max_redirects`",
              "Redirect policy; maximum is 0–50. Request credentials (`Authorization`, `Cookie`, every secret header, every credential-named header and basic auth) only follow a hop to the configured URL's origin: the same host, and the same scheme and port or an `http` to `https` upgrade on that host (ports 80 to 443, or the same explicit port). Any other hop, including a different host or subdomain, another port, and an `https` to `http` downgrade, is followed without them and without a `Referer`; when the monitor carries credentials and that hop would re-send the request body (a 307 or 308), the redirect is refused and the check is an error starting `redirect:`",
            ],
            [
              "`tls_skip_verify`",
              "Skip server certificate verification for HTTPS; use only for controlled targets",
            ],
            [
              "`tls_min_days_valid`",
              "Open a [`tls_expiry` alert](/docs/alerting/#host-and-mesh) when the earliest-expiring certificate of the chain, the leaf or an intermediate the server presents, has fewer remaining validity days; the check itself still passes",
            ],
            [
              "`tls_server_name`",
              "Override the TLS server name (SNI and verification) for every connection, redirect hops included. When unset, each hop is verified against its own host, so a redirect to another HTTPS host works; the recorded certificate is the final hop's",
            ],
            ["`tls_ca_pem`", "Additional PEM-encoded certificate authority"],
            [
              "`collect_timing`",
              "Collect detailed DNS, connect, TLS, TTFB, and total timing values",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "When no status expectation is supplied, the accepted default is the `2xx` class. When multiple status criteria are supplied, satisfying any accepted code, range, or class is sufficient. Body, header, JSON, and latency assertions are then evaluated in addition to status. The `tls_min_days_valid` window is the exception: it never fails the check and instead raises a dedicated `tls_expiry` alert (the check still fails if the certificate cannot be inspected at all, e.g. a non-HTTPS URL with the field set).",
        },
        {
          type: "paragraph",
          text:
            "JSON assertions support `exists`, `equals`, `not_equals`, `contains`, `not_contains`, `regex`, `number_gt`, `number_gte`, `number_lt`, `number_lte`, and `bool_is`. Result metrics can include the final URL, redirect count, phase timings, TLS version and cipher, certificate validity, issuer, subject names, expiry, assertion detail, and resolved display values.",
        },
        {
          type: "paragraph",
          text:
            "Every failed or errored check that received a response stores it with the result, with no setting: the status line, the response headers and the first 8 KiB of the body, under 16 KiB in all. Redaction runs over the whole body before it is cut: the monitor's own secret headers, credential-named headers and basic auth, in every spelling the worker knows; credential-shaped body fields (JSON members, form and query parameters and `name: value` lines named like a token, secret, password, API key, session or cookie, and bearer or basic tokens); and the values of `Set-Cookie`, `Authorization`-style and session headers and of every header the monitor itself sends. Field redaction is best effort for credentials the worker does not know. A binary body, or one the server compressed when the monitor asked for it with its own `Accept-Encoding`, is described (encoding or type, and size), never stored, and text that holds NUL bytes or invalid UTF-8 is stored with replacement characters. The capture stays in the check result (kept 30 days), never in alert text. Reads of many results (the monitor's history and list, metrics snapshots, `get_monitor_results`) leave it out and mark the row with `http.failure_response_omitted`; the History tab fetches it when a failed check's Response is opened, through `GET /api/v1/monitors/{id}/results/{resultId}` (MCP `get_monitor_result`). Successful checks store nothing extra.",
        },
        {
          type: "paragraph",
          text:
            "Display fields put facts from a JSON response on the monitors list, such as a deployed `version` or `checks.db`. Configure them under Show values in monitor list, in the form's Labels & display section. They are resolved on every check, including failed ones, and shown as chips from the latest result (a chip without a label shows only the value), with the full value in the preview panel. A path that is missing or a body that is not JSON shows nothing and never fails the check. Scalars are shown as text and objects or arrays as raw JSON, cut to 64 characters. Each value is stored with its check result for the raw result retention window and is visible to anyone who can read the monitor, so do not point a display field at sensitive data.",
        },
        {
          type: "code",
          language: "json",
          title: "HTTP monitor config",
          code:
            '{\n  "url": "https://api.example.com/health",\n  "method": "GET",\n  "headers": {"Accept": "application/json"},\n  "expected_status_classes": ["2xx"],\n  "json_assertions": [\n    {"path": "status", "op": "equals", "value": "ok"},\n    {"path": "queue_depth", "op": "number_lt", "value": 100}\n  ],\n  "display_fields": [\n    {"label": "ver", "path": "version"}\n  ],\n  "max_latency_ms": 1500,\n  "follow_redirects": true,\n  "max_redirects": 5,\n  "tls_min_days_valid": 14,\n  "collect_timing": true\n}',
        },
      ],
    },
    {
      id: "network-protocols",
      title: "Ping, DNS, gRPC, TCP, UDP, NTP, SSH, and SIP",
      blocks: [
        {
          type: "definitions",
          items: [
            {
              term: "Ping",
              description:
                "Set `host` to a hostname or IP address. Each check sends `count` ICMP echoes (1–10, default 3, every existing ping monitor included) `interval_ms` apart (200–10,000, default 250) and fails when no echo is answered, when more than `max_packet_loss_pct` of them go unanswered (0 to below 100; unset fails only at 100% loss), or when the average round trip exceeds `max_rtt_ms`. Latency is the average round trip, and the result records the address pinged, echoes sent and answered, loss %, the gap used and min/avg/max round trip. A check waits up to 1 second after its last echo (half the time left, when that is less) and then stops, so an echo answered later counts as lost, a healthy default check takes about half a second and a lost echo holds a worker for about 1.5 seconds, never the whole timeout. The echoes always fit the time the timeout leaves after resolving the host: a gap is shortened to fit, and a save is refused when an explicit `interval_ms` would not fit the timeout or a default one would drop below 200 ms. The host is resolved once and vetted by the worker's [network policy](/docs/security/#ssrf-network-policy) like every dial (IPv4 preferred, else IPv6), and the echo goes to that address; a refused address is an `error`. Echoes use unprivileged ICMP sockets, never raw sockets, so on Linux the worker's group must be inside the `net.ipv4.ping_group_range` sysctl ([ping sockets](/docs/deployment/#ping-sockets)); without it every ping check is an `error` that names the sysctl. Firewalls that drop ICMP still fail the check independently of application health.",
            },
            {
              term: "DNS",
              description:
                "Set `host`, optional `record_type`, optional `expected_answers`, and optional `nameserver`. Supported record types are `A`, `AAAA`, `CNAME`, `TXT`, `MX`, and `NS`; the record type defaults to `A`. A nameserver can be a host or `host:port`, with port 53 used when omitted. It is dialed under the worker's [network policy](/docs/security/#ssrf-network-policy), so with private destinations blocked a private resolver needs its address in `HTTP_ALLOWED_CIDRS`.",
            },
            {
              term: "gRPC",
              description:
                "Set `host`, optional `port`, optional `service`, and `use_tls`. Probara calls the standard `grpc.health.v1.Health/Check` method and succeeds only for `SERVING`. The default port is 443 with TLS and 80 without it. Optional `metadata` (plain) and `secret_metadata` ([secret](#secrets) values, returned as `***`) are sent with the call; keys use letters, digits, `-`, `_` and `.`, may not start with `grpc-`, and may not appear in both maps. A credential-named key (the HTTP header rule, such as `authorization`) is moved from `metadata` to `secret_metadata` on every save.",
            },
            {
              term: "TCP",
              description:
                "Set `host` and `port`; optionally enable `use_tls` for a TLS-wrapped port (443, 993, 5671, 6697, …). A successful connection, plus a successful TLS handshake when enabled, is healthy. No application payload is exchanged. With TLS the certificate is verified against the system trust store, plus the PEM CA certificates in `tls_ca_pem` for a private CA, under the server name `tls_server_name` (default: the host); `tls_skip_verify` accepts self-signed or mismatched certificates. The certificate is recorded either way, and `tls_min_days_valid` (requires `use_tls`) opens a [`tls_expiry` alert](/docs/alerting/#host-and-mesh) like HTTPS: when the earliest-expiring certificate of the presented chain has fewer days left, while the check itself still passes.",
            },
            {
              term: "UDP",
              description:
                "Set `host`, `port`, the datagram to send and what the reply must hold. The datagram is `send`, text with backslash escapes (`\\n`, `\\r`, `\\t`, `\\0`, `\\xHH` for any byte, `\\\\` for a backslash; any other escape is refused on save), or `send_hex`, hex digits with whitespace ignored: exactly one of the two, at most 4,096 bytes. The reply must contain `expect` (a substring, same escapes) and match `expect_regex`; set at least one, and with both both must hold. `expect_regex` is Go RE2 syntax matched against the reply read as one character per byte, so `\\xHH` in the pattern is exactly the byte 0xHH, `\\xff` included (`^\\xff{4}I` matches `ff ff ff ff 49`), and a class such as `[\\x80-\\xff]` is a byte range. The pattern itself must be ASCII: write any other byte as `\\xHH`, so UTF-8 text such as `é` is `\\xc3\\xa9`; a non-ASCII character, or an escape above `\\xff` such as `\\x{263a}`, is refused on save because it could never match. A UDP port that stays silent looks the same as one nobody listens on, so a monitor without an expectation is refused. Each check sends the datagram once, without retransmitting (a lost packet fails that check, and the confirmation threshold absorbs it), and judges the first reply from the target's address: it succeeds when that reply arrives within the timeout and matches. `read_limit_bytes` (1–4,096, default 1,024) is how much of the reply is matched; a longer reply is matched on its start. Latency is the round trip from send to reply. The failure says which went wrong: `no reply: nothing received within 10s`, `no reply: port unreachable (ICMP)` when the host reports that nothing listens, or `reply did not match: no \"PONG\" in 12 bytes`. Every check that sent its datagram records `metrics_data.udp`: `response_bytes` (the whole reply's size, 0 when none came), `response_excerpt` (its first 256 bytes, escaped the way `send` is written, `…` marking a cut), `truncated` (the reply was longer than `read_limit_bytes`) and `matched`; the detail page's Server panel shows the last reply. The target is dialled under the worker's [network policy](/docs/security/#ssrf-network-policy) like TCP's. Testing a UDP config (`POST /monitors/test`, the form's Test now) needs write access, since it sends a datagram of the caller's choosing from a worker; NTP tests stay open to read-only users. Payloads and expectations are ordinary config, stored and shown in plain text: never put a credential in one.",
            },
            {
              term: "NTP",
              description:
                "Set `host`, optional `port` (default 123), optional `max_offset_ms` (1–86,400,000) and optional `max_stratum` (1–15). Each check sends one SNTP request (RFC 4330: a 48-byte NTP version 4 client-mode packet) over UDP under the worker's [network policy](/docs/security/#ssrf-network-policy), without retransmitting. The request's transmit timestamp is 64 random bits rather than the worker's clock, which is kept locally (and so never disclosed to the server), and only a server-mode reply that echoes that value as its origin timestamp counts as the answer: anything else, a stray, late or spoofed datagram, is ignored, and when no real answer follows the check fails with `no reply: no valid answer within 10s (ignored 1 datagram(s) …)`. The check fails when no answer arrives, on a kiss-of-death (stratum 0, the server turning the query away: `kiss-of-death: RATE (rate limited)`, likewise `DENY` and `RSTR`, any other code as sent), when the server reports that it is not synchronised (leap indicator 3 or stratum 16: `unsynchronised: leap indicator 3 (alarm)`), on a stratum above `max_stratum` (`stratum: 4 > 3`) and on an offset beyond `max_offset_ms` either way (`offset: -152.4ms exceeds 100ms`). The offset is ((T2 − T1) + (T3 − T4)) / 2 from the four timestamps of the exchange, the server's clock minus the worker's, so it is only as right as the worker's own clock: keep the worker hosts synchronised, and expect a few milliseconds of noise from asymmetric network paths. Latency is the round trip. A check that got an answer records `metrics_data.ntp`: `offset_ms` and `delay_ms` (the round trip minus the server's processing time), both absent when the answer was refused before its timestamps were read (a kiss-of-death or an unsynchronised server), then `stratum`, `reference_id` (the source, such as `GPS`, at stratum 1, the kiss code at stratum 0, else the upstream server's IPv4 address, or a hash of its IPv6 address, in dotted form), `leap` and `version`; the detail page's Server panel shows the offset, round trip and stratum (`—` for an offset that was not measured). A UDP or NTP check cut short by the worker shutting down is an `error` reading `check cancelled: …`, never a missing reply. A location worker older than the UDP and NTP monitor types discards their check jobs, so that location records no results for them until it is upgraded.",
            },
            {
              term: "SSH",
              description:
                "Set `host` and `port` (default 22). Every check runs the SSH key exchange and records the server's version banner, host key type and SHA-256 fingerprint (`metrics_data.ssh`; the monitor page shows them under Server). The check negotiates host keys in OpenSSH's order (ed25519, then ECDSA, then RSA) and never accepts a host certificate, so the key it records is the plain key `ssh-keygen -lf` and `known_hosts` show. `host_key_sha256` pins the key: the OpenSSH fingerprint of the key type shown under Server, as `ssh-keygen -lf` prints it, with or without the `SHA256:` prefix (saved with it). A different key fails the check with `host key changed`, naming both fingerprints, and no login is attempted. In the operator UI, \"Pin current host key\" on a saved monitor copies the fingerprint the latest check recorded and says when, from which location, and whether that check failed; it is unavailable while the host or port differ from the saved ones. It is trust on first use, so compare it with `ssh-keygen -lf` on the server when the path to it is not trusted. Without credentials the check stops after the key exchange: it never requests authentication, so the server logs no login attempt (nothing for fail2ban to count). With `username` and exactly one of `password` (the `password` method; keyboard-interactive is not tried) or `private_key` (PEM, with `private_key_passphrase` when it is encrypted; a passphrase left over beside a key that is not encrypted is ignored, and the operator UI clears it when a new key is pasted without one), the login must succeed: a refused login, or a server that does not offer that method, fails the check. No session, command, subsystem or forwarding is ever opened; the connection closes right after authentication. A username alone is not a login. The dial goes through the worker's [network policy](/docs/security/#ssrf-network-policy).",
            },
            {
              term: "SIP",
              description:
                "Set `host`, optional `port`, `transport` (`udp`, `tcp`, or `tls`), `method`, and `expected_status`. `method: options` (default) sends a SIP `OPTIONS` availability ping; `method: register` sends a query-style `REGISTER` (no Contact header) that exercises the registrar and its digest authentication without creating, refreshing, or removing bindings. Configure `username`/`password` to answer digest challenges (MD5 and SHA-256, qop=auth) on either method, and `domain` to set the address-of-record for REGISTER. Port defaults to 5060 (5061 for TLS), status to 200; `tls_skip_verify` accepts lab certificates, and `tls_server_name` overrides the name used for SNI and certificate verification (default: `host`; a hostname or IP address, a trailing dot allowed, which the API checks on save). By default (`resolution` unset or `a`) the worker dials the A/AAAA records of `host` at `port`, moving to the next address when one refuses the connection, the network policy blocks it, or, over TCP or TLS, the connection is not established within that address's share of the timeout (what is left divided by the addresses left, at least 2 s; the last address keeps all of it), as dialing the hostname always did; an address that connects but then stays silent is not given up on. `resolution: rfc3263` (the form's \"Locate server via DNS\") finds the server the way a SIP client does (RFC 3263): an IP `host` or an explicit `port` still means A/AAAA only. With `port` unset (0) and `transport` left empty, the worker first reads the domain's NAPTR records and follows the usable ones (flag `s`, an empty regexp, and service `SIP+D2U`, `SIP+D2T` or `SIPS+D2T`, which also serves the probe's `sip:` Request-URI), in order and preference, to the first SRV name that yields a usable target (a name that withdraws the service with a `.` target, fails, or has no resolvable target gives way to the next record); records with a regexp, and any other service, are ignored. NAPTR goes to `nameserver` when one is set, else to the first two nameservers in the worker's `/etc/resolv.conf`, over UDP (TCP when the answer is truncated), within 1.5 s in all; when no nameserver answers, the check records `naptr_status: unavailable` and goes on to SRV. Without a usable NAPTR record, or with `transport` set, the worker reads the domain's SRV records, `_sip._udp`, `_sip._tcp` or `_sips._tcp` for the configured `transport` or, with `transport` left empty, the first of those three that yields a usable target, in that order (a name NAPTR already led to is not asked again). When every published SRV name fails, the check is a `dns` error rather than a fallback to A/AAAA. It tries the targets in priority and weight order (at most four addresses, two per target), and falls back to A/AAAA at the default port, over UDP when no transport is set, when the domain publishes no SRV. It moves to the next address on a refused, failed or blocked connection, a TLS handshake failure (only to another target host, since every address of one host presents the same certificate), a `503`, or no response within that address's share of the timeout (what is left divided by the addresses left, at least 1.5 s). `nameserver` (rfc3263 only; `host` or `host:port`, as on DNS monitors) pins the DNS server, which the worker reaches through its network policy like any target. Under rfc3263 the `OPTIONS` Request-URI is `sip:` plus `domain` (else `host`, with `port` when one is set) rather than `host:port`, and the TLS identity stays `tls_server_name`, else `host`, never an SRV target (RFC 5922): a certificate that names only the SRV target fails verification with a hint to set `tls_server_name`. `tls_min_days_valid` works as on HTTP monitors and requires `transport: tls` explicitly: a certificate with fewer remaining validity days opens a [`tls_expiry` alert](/docs/alerting/#host-and-mesh) while the check itself still passes, the status page shows the remaining days, and only a check that gets an answer without a certificate to inspect fails with `tls: missing certificate info`. The certificate is recorded under `tls_skip_verify` too. No field may contain a carriage return, line feed or NUL, which the API refuses on save and the worker refuses before sending anything. Keys are spelled exactly as documented, here and inside `call`: the API refuses a config key in another case, such as `Method` or `Call`. A check that gets no SIP response is an `error` whose message names the cause first: `dns`, `ssrf_blocked`, `refused`, `connect`, `timeout`, `tls` for a failed TLS handshake, such as an expired, untrusted or mismatched certificate, or `loop` when the probe's own request comes back to it (an echo service or a routing loop answers, not a SIP server). Each request is an RFC 3261 client transaction: over UDP an unanswered request is retransmitted (500 ms, doubling up to 4 s, and every 4 s once a provisional response arrives) until the check timeout, which then reads `timeout: no response to OPTIONS` (or `REGISTER`); TCP and TLS never retransmit. Responses are matched to the request by `Via` branch and `CSeq` method, so a late or stray response, such as a challenge left over from an earlier attempt, is ignored rather than taken as the answer. `Via` and `Contact` carry the worker's real local address and port (`Via` adds `rport` for NAT). Every message of an attempt rides the one connection the worker dialed under its network policy, always to an IP address it resolved itself: the worker never dials an address learned from the server, and it answers requests the server sends during the check on that same connection (200 to an `OPTIONS` keepalive or `INFO`, 481 to a `BYE` or `CANCEL` it holds no dialog for, 488 to an `INVITE` or `UPDATE`, 501 to anything else), never answering its own request reflected back. Every SIP check that gets as far as resolving its host records `metrics_data.sip`, on success, failure and error alike: `method`, `transport` (absent only when DNS failed before rfc3263 chose one), `request_uri`, `call_id` (once a request was sent: search the server's logs for it), the deciding final response's `status_code` and `reason`, its `server` (the `Server` header, else `User-Agent`), `warning` (the `Warning` header) and `reason_header` (`protocol`, `cause`, `text`, preferring the Q.850 entry), `target` (the `host` of the address that decided the check, the configured host or an SRV target, the connected `address`, also after a failed TLS handshake and absent when no connection was made, `resolved_via`: `literal` for an IP, `a` for a hostname lookup, `srv` for an SRV target, `naptr` for an SRV target reached through NAPTR, and `failover` when an earlier address was given up on), `resolution` (`mode`, then under rfc3263 `naptr_status`, which is `ok`, `none`, `unavailable` or `skipped` when an IP `host`, a `port` or a `transport` rules NAPTR out, and `naptr`, the usable records with their `order`, `pref`, `service` and `replacement`; the `srv` records of the SRV name used, and `attempts`: every address tried, in order, with its `transport`, `outcome`, which is `ok`, `503` or the error class, and `ms`), `timing` (`dns_ms` for every NAPTR, SRV and A/AAAA lookup, absent for an IP `host`, then, for the deciding address, `connect_ms`, `tls_handshake_ms`, `first_response_ms` from the first request to the first response of any kind, `response_ms` from the measured request, the authenticated retry when challenged, to its final response, and `total_ms`, which equals `latency_ms`), `retransmissions` and `stray_messages` (responses that matched no request and were ignored), both summed over every address tried, and, after a digest challenge, `auth` (`challenge` 401 or 407, `algorithm`, `rounds`, and `auth_ms`, the time the challenge added). Over TLS it adds `tls`, the server certificate with the same keys as an HTTP check's (`version`, `cipher_suite`, `server_name`, `not_before`, `not_after`, `days_until_expiry`, `subject`, `issuer`, `dns_names`, …), and `assertions_failed` lists the check's own failed rules. Retrieve them with `GET /api/v1/monitors/{id}/metrics-snapshots`; the monitor's detail page shows the latest in its Server panel.",
            },
            {
              term: "SIP test call (INVITE)",
              description:
                "Set `method: invite` and a `call` object to place a real test call through `host`, which acts as the outbound proxy: every request goes there, with the monitor's transport, `resolution`, TLS settings and digest credentials, whatever the Request-URI names. `call.number` calls `sip:<number>@<domain or host>` (on a test call `domain` must be a bare hostname or IP address, without port, parameters or headers; with `;user=phone` for a telephone number, digits with an optional leading `+`; `sips:` when `transport` is `tls`); `call.target_uri` gives a full `sip:` or `sips:` Request-URI instead: its user part must be the dialled string alone, in the `number` character set with `#` written `%23` (user parameters such as `;phone-context` and a `:password` are refused, since they could change what the far end dials), `?` headers and `maddr` are refused, and a `sips:` URI requires `transport: tls`, as RFC 3261 asks TLS of every hop. `from_user` (default `username`, else `probara`), `from_display` and `from_domain` (default `domain`, else `host`) set the caller ID, `probe_header` adds `X-Probara-Probe: 1`, and `sdp_address` replaces the offer's `o=`/`c=` address for a worker behind NAT (with `call.media`, it is where the far end sends audio). `call.mode: answer` (the default) sends the INVITE with an RTP/AVP audio offer (PCMU, PCMA and telephone-event on a bound port pair, the same offer whether or not media is measured; no audio is sent unless `call.media` is set, see SIP call quality below), ACKs the 200, holds the call for `hold_ms` (0-10000) and hangs up with BYE. `mode: ring` succeeds on the first `18x` and CANCELs, so the call is never answered; a 200 that comes anyway is ACKed and BYE'd at once, still a success, with the warning `answered in ring mode — billable`. A 401 or 407 is answered once (twice when the server marks the nonce `stale`), with one credentials header per challenged realm; every retry keeps the credentials of each realm answered so far (at its next nonce count), the ACK of the 200 repeats the INVITE's credentials, and a challenged BYE is answered with the next nonce count. A challenge for a realm never answered before that arrives after the first round (a further hop, such as a proxy and then the far end each asking) fails the check as `auth: … challenged realm \"…\" after the first round; only one authentication round is supported (multi-hop authentication)`: multi-hop authentication is not supported. A `3xx` is never followed (`redirect: 302 Moved Temporarily (not followed; contact …)`), `420`/`421` reads `extension: far end requires 100rel/timer (not supported)` and `488` reads `media: offer rejected (488); trunk may require SRTP (RTP/AVP only)`. In answer mode any other final but a 2xx fails the check as `status: 486 Busy Here (Q.850 17)`; set `expected_status` (200-699, not allowed in ring mode) to require one exact final instead, such as 486 for a busy test line. No answer within the timeout minus the hold fails with `answer: no answer within …` and the INVITE is CANCELled; in ring mode a call that only gets `100` fails with `pdd: no ringing within …`; no response at all is the error `timeout: no response to INVITE`, and no CANCEL is sent until a provisional arrives (RFC 3261 §9.1). `call.warn_pdd_ms`/`call.max_pdd_ms` and, in answer mode, `call.warn_answer_ms`/`call.max_answer_ms` bound post-dial delay and answer time: a max fails the check (`pdd: 4200ms > 3000ms`), a warn keeps it a success and records `warnings` and `latency_warn_ms`. `latency_ms` is the time to the decisive response (the 200, or the final, in answer mode; the first `18x` in ring mode), and `http_status` is the final INVITE code, in ring mode the `18x` (or the 200 when answered), never the BYE's. The worker fails over to the next resolved address only when the connection cannot be established (a refused, failed or blocked connect, or a failed TLS handshake, or one not completed within that address's share of the timeout, the last address keeping all of it) or on a `503` before any provisional: once the INVITE is sent on a connection, the address is never abandoned, neither for silence nor for an error on that connection such as a UDP port unreachable, since it may already be ringing someone and a second address would place a second call. The call adds `metrics_data.sip.call`: `mode`, `trying_ms`, `pdd_ms` (from the INVITE that drew it, the authenticated one when challenged, to the first `18x`, or to the 200 when none came; `pdd_source` says which), `setup_pdd_ms` and `setup_ms` (from the first INVITE, so they include the digest round trip), `answer_ms`, `hold_ms`, `bye_ms`, `provisional` (each code with its `at_ms`), `early_media`, `answered`, `forked_answers`, `route_hops`, `require_100rel`, `answered_by` (the connected address, Contact host and Record-Route hosts), `sdp_answer` (`codec`, `payload_type`, `remote_media`, `direction`), `rtp_rx_packets` (every RTP packet received from bind to hang-up, early media included), `media` (with `call.media`, below), and `teardown` with `teardown_status`: `bye_ok`, `bye_481`, `bye_<code>`, `bye_unconfirmed`, `cancelled`, `cancel_unconfirmed`, `answered_after_cancel`, `remote_bye` (the callee hung up first), `no_provisional` or `none`. An unconfirmed teardown leaves the status as it is and adds a warning. After the result the worker keeps the call's connection open for up to 32 s to ACK and BYE an answer that arrives late or from another fork, and to send one more BYE, as a new request, to a dialog whose BYE drew no response at all (the result still reports `bye_unconfirmed`, since it is published before that second BYE), holding at most 32 such connections at once; when all are held, or when the worker shuts down, the connection closes without that BYE, so a late answer can stay up until the far end times it out (`probara_worker_sip_linger_dropped_total` counts the drops; see [Operations](/docs/operations/)). A test call needs `interval_seconds` of at least 60 and `timeout_seconds` of at most 20, with `hold_ms` plus 2 s fitting in the timeout (the worker also clamps the timeout to 20 s and the hold to 10 s); only a tenant admin or superadmin, signed in, can create, change (pausing included), run or test one (its dependencies are not part of the gate: editors can still set what it depends on), and API keys are refused whatever their scope, as is an imported row from anyone else. A monitor cannot switch between a test call and `OPTIONS`/`REGISTER`, or change type to or from one: create a new monitor. Every request rides the connection to `host`: the answer's Contact and Record-Route only fill in-dialog Request-URIs and Route headers, and the SDP answer's media address is never used for signalling (with `call.media` it is sent audio, below), so a far end that answers over UDP from another address, or sends its in-dialog requests from elsewhere, is not supported. A worker places calls, and measures their audio, only while `SIP_CALL_ENABLED` allows it (on by default on platform workers, off on private-location workers) and, when `SIP_CALL_ALLOWED_DESTINATIONS` is set, only to a matching called number; a refused call is an `error` (`sip_call: disabled on this worker`, `policy: destination not allowed by worker policy`) and sends nothing. Each redelivered check job of a test call is dropped rather than run again, so a call is placed at most once per scheduled check. A worker runs at most 16 `Test` calls at once; one more is refused with `sip_call: too many test calls running on this worker; try again` and dials nothing (scheduled checks are not counted against this bound). A worker that shuts down mid-call (a deploy) still hangs the call up, then records nothing for it: the deploy costs one sample (a gap) and never records a failure. The monitor's detail page shows the latest call in its Server panel and charts post-dial delay and answer time over the overview's selected range, one point per call, with the warn and max thresholds drawn as reference lines; once a call was challenged, a second line measures from the first INVITE, digest round trip included. A call that stopped earlier (no ringing, no answer, no response) leaves a gap, ring mode charts answer time only for calls that were answered anyway, longer ranges keep one call per time bucket, and ranges beyond the 30-day raw retention show the last 30 days.",
            },
            {
              term: "SIP call quality (RTP)",
              description:
                "Set `call.media` on an answer-mode test call to exchange real audio with the far end during the hold and measure it. `media.expect` is required: `none` measures and reports only (media never fails the check), `audio` requires the far end's audio to reach the probe, `two_way` requires that and the probe's own audio reaching the far end, proven by an echo of it or by the far end's RTCP report about it, and `echo` requires the probe's own audio to come back (an echo test line). Media needs `hold_ms` of at least 3000 (so `timeout_seconds` of at least 5), and `two_way` at least 6000 (so `timeout_seconds` of at least 8), since a far end sends its first RTCP report 1.25-3.75 s into the call and then every 2.5-7.5 s; it also needs `expected_status` unset or 2xx, and is refused in ring mode. Keys inside `media` are strict: one this release does not know, or one spelled in another case, is refused on save and by the worker (`call.media: unknown key \"dtmf\"`), as is a `media` that is not an object, so a field added later fails closed on an older worker instead of being skipped. Optional thresholds, all refused with `expect: none`: `warn_loss_pct`/`max_loss_pct` (effective loss in percent, above 0 and below 100), `warn_jitter_ms`/`max_jitter_ms` (mean jitter, 1-1000), `warn_mos`/`min_mos` (the MOS estimate, 1-4.3, the warning above the minimum since lower is worse) and `warn_rtt_ms`/`max_rtt_ms` (the echo's median round trip, else the RTCP round trip, 1-5000); each warn must be below its max. Media starts when the call enters its hold, never for a 200 that crossed a CANCEL, a ring-mode answer or an `expected_status` mismatch, and the sender stops before the BYE leaves, so no audio follows the hang-up. The first 500 ms of the hold are a warm-up; inbound statistics cover the rest up to the hang-up (a packet arriving up to 60 ms after it still counts), and in echo mode the packets the probe sent in the last 300 ms are not expected back. The probe sends G.711, the first PCMU or PCMA the answer lists, with the answer's payload number for it (RFC 3264: each side receives in its own numbering, so the probe receives in its offer's 0, 8 and 101, plus comfort noise 13), at the answer's `a=ptime` when it is 10, 20, 30, 40 or 60 ms, else 20 ms: about 50 packets a second, 80 kbit/s, on an absolute schedule from the RTP port the offer advertises (symmetric RTP), so a far end that latches finds a probe behind NAT. In echo mode the audio is a -20 dBm0 1004 Hz tone whose first 8 bytes carry a marker (`PRB1`, the packet's sequence number and part of the probe's SSRC, a faint click), so an echo service that re-originates the stream is still matched; otherwise it is digital silence. To a `sendonly` answer the probe sends nothing (RFC 3264) and only listens. The probe also speaks a thin slice of RTCP from the port above its RTP port: a sender report with a random CNAME 2.5 s into the hold, then every 5 s (RFC 3550's intervals without the randomisation), and an RTCP BYE when it stops, at most 3 packets a call, to the media destination's IP only, at the answer's `a=rtcp` port or the RTP port + 1 (vetted like the audio's; an `a=rtcp` that names another address gets no RTCP, and after a latch RTCP follows to the new port + 1). It reads the far end's sender and receiver reports, on its RTCP port or multiplexed on its RTP port, from the same addresses it accepts audio from and at most 32 per call, for a report block about the probe's own SSRC: how much of the probe's audio arrived, the far end's jitter on it, and the round trip from LSR/DLSR (RFC 3550 §6.4.1; one outside 0-5 s is discarded). The address in the answer's `c=` and `m=` lines (the 200's, or, when the 200 carries no SDP, that dialog's last `18x`, with the warning `media: answer taken from the 18x (the 200 carried no SDP)`) is vetted before a single packet is sent, by the worker's network policy and the stricter rules for server-chosen destinations in [Security](/docs/security/#ssrf-network-policy); a hostname there is never resolved. When the far end sends from another port of the address it named, the probe moves its audio there once (port latch); when the named address was refused, audio arriving from the signalling peer's IP makes that the destination (peer latch). Audio from any other IP is counted as foreign and never analysed, so a stray or spoofed stream cannot score the call. A probe behind NAT (a Kubernetes pod) offers its private address unless `sdp_address` names the public one. The call adds `metrics_data.sip.call.media`: `expect`; `status`, which is `measured`, `truncated` (less than 2 s measured), `interrupted` (a worker shutdown mid-hold), `not_held` (the call never reached its hold), `unusable_answer` or `refused` (the address was refused and nothing latched); `detail`, a reason code: `no_sdp`, `no_audio`, `profile` (not `RTP/AVP` or `RTP/AVPF`), `inactive` (port 0, `a=inactive` or `c=0.0.0.0`), `no_address`, `codec_not_offered`, `family` (not the call's IP family), `recvonly`, `sendonly`, `hostname`, `self` (the probe's own ports), `broadcast` (the broadcast or network address of one of the worker's own subnets) or the policy's `port` (below 1024), `unspecified`, `multicast`, `link_local`, `loopback`, `blocked_by_policy` and `private_behind_public`; `answer_source` (`2xx` or `18x`), `codec`, `tx_payload_type`, `ptime_ms`, `direction`, `destination` (where the audio went, absent when nothing was sent), `rtcp_destination` (where its RTCP went), `latched` (`port` or `peer`), `window_ms`, `warmup_ms`; `tx` (`packets`, `rtcp`, `skipped_slots`, `timer_p95_ms`, `sched_p99_ms`, `reliable`, and on failed writes `errors` with `error_class`: `eperm`, `unreachable`, `nobufs` or `other`); `rx` (`packets`, `invalid`, `foreign`, `overflow`, `unknown_pt`, `sources`, up to four sending addresses, `after_bye_packets`, `first_packet_ms`, and `rtcp` and `rtcp_ignored`, the far end's RTCP packets kept and ignored); `inbound`, the far end's stream as the probe received it (`ssrc`, `ssrc_changes`, `expected`, `lost`, `loss_pct`, `cumulative_lost`, `duplicates`, `reordered`, `late`, `effective_loss_pct`, `burst_r`, `jitter_ms`, `jitter_max_ms`, `jitter_last_ms`, `max_gap_ms`, `stall_ms`, `comfort_noise`, `telephone_events`, `quality`); `round_trip`, the probe's own audio echoed back (`matched_by` `ssrc` or `marker`, `expected`, `matched`, `loss_pct`, `duplicates`, `late`, `effective_loss_pct`, `burst_r`, `jitter_ms`, `rtt_ms` with `p50`, `p95` and `max`, `quality`); `outbound`, the far end's RTCP reports on the probe's stream (`reports`, `expected`, the probe's packets the loss covers, `loss_pct`, between the first and last report when both counted, else the last report's cumulative loss over the packets it covers, `unreported`, the probe's packets sent more than 1 s, plus a round trip, before the last report arrived that it still does not reach (a far end that stopped hearing the probe keeps reporting the same highest packet with nothing lost; these count as lost and in `expected`), `cumulative_lost`, `jitter_ms`, `rtt_ms`, `quality`); `model` and `assumptions`; and `two_way` (`verified`, `inbound_only`, `outbound_only` or `none`) with `two_way_evidence` (`rx`, `echo`, `rtcp`). Addresses appear only there, never in an error message or warning, which reach notifications. Loss is exact: of the sequence numbers from the first to the highest that arrived in the window, how many never did (RFC 3550 §6.4.1 and A.3; a source's first packets serve the A.1 probation and are not counted), with duplicates and reordering counted apart; `cumulative_lost` is RFC 3550's own expected-minus-arrivals figure, comparable with an SBC's RTCP. Jitter is RFC 3550 A.8 interarrival jitter on the negotiated codec, telephone events and comfort noise left out; `jitter_ms`, the mean once the estimate has settled, is the threshold input, and the echo's uses the probe's real send times. `late` counts the packets a 60 ms reference jitter buffer would discard, and `effective_loss_pct` adds them to network loss. Like a real jitter buffer, the reference re-anchors where the far end's timing jumps and stays there (a step of 1 s or more between packets, or more than 60 ms on a talkspurt's marker bit), as when an endpoint splices an announcement into the call under one SSRC; the jitter filter restarts there too. A network stall still counts as lateness, since the packets queued behind it drain back to the old timing. `quality` is an ITU-T G.107 E-model estimate at default parameters: R = 93.2 - Id - Ie,eff, with G.711's Ie of 0 and Bpl of 25.1 (G.113 Appendix I, which assumes the far end conceals lost packets: `assumptions: [\"g711_plc\"]`), BurstR from a two-state Markov fit of the loss pattern (G.107 eq. 7-29), Cole and Rosenbluth's delay impairment over a mouth-to-ear delay of the one-way network delay plus the 60 ms buffer plus one ptime, and the MOS from G.107 Annex B. The network delay is half the echo's median round trip once 10 echoes matched (`delay_source: echo`), else half the RTCP round trip (`rtcp`), else none (`unmeasured`), which makes the MOS an upper bound. The outbound basis has the far end's network loss only: its `quality` takes BurstR as 1 (`burst_r_source: assumed`) and counts no late discards (`discards: not_reported`), and RTCP describes the hop that terminates RTP, often an SBC rather than the far phone. `mos_cqe` is a MOS-CQE in ITU-T P.800.1's terms, an estimate from network figures, not a listening test such as PESQ or POLQA: a clean G.711 call scores 4.37 at 20 ms, the model's practical ceiling, hence the 4.3 bound on thresholds. The round trip's figures cover both directions at once, so they are pessimistic for either alone. A basis gets `quality` only with at least 2 s measured and 50 expected packets (for the outbound basis, a report covering at least 2 s of the probe's packets); one packet is 0.2-0.8% of such a window, so a loss threshold finer than that is noise. With `expect: none` media never changes the status and only adds warnings. Otherwise media applies after the call's own thresholds (a call that already failed keeps its message and gains media's, never turning into an error): an unusable answer fails the check (`media: far end answered without a usable audio stream (inactive)`, `media: far end answered recvonly (it sends no audio)`, or, for `two_way` and `echo`, `media: far end answered sendonly (it refuses our audio)`); a refused address with nothing latched and no audio is an `error` (`media: far end's media address refused by worker policy (private_behind_public); nothing measured`), as is a `two_way` or echo test whose audio could not leave (`media: probe audio could not be sent (eperm)` when more than half the writes failed, or `media: probe audio not sent (blocked_by_policy)`), which `audio` only warns about; a call over within 1.5 s of the answer only warns (`media: call ended after 0.6s, too short to measure`); fewer than 5 far-end packets fail `audio` and `two_way` (`media: no audio received in 4.5s`, with `; the probe offered a private address, set sdp_address if it is behind NAT` or `; check that sdp_address reaches this worker`), and fewer than 5 echoes fail `echo` (`media: no echo of the probe's audio in 4.5s`, noting when the far end sent audio of its own instead: transcoding, or not an echo line), while audio that came only from an address the answer did not name reads `media: audio arrived only from an address the far end's SDP did not name (asymmetric media); not measured`. `two_way` then needs the far end's word that the probe's audio arrived: at least 5 echoes of it, or an RTCP report block about the probe's SSRC covering at least 10 of its packets past the first; without one it fails, with `media: far end reports receiving none of the probe's audio (RTCP)` when the far end sent at least 2 reports from 1 s after the probe's first packet without ever naming it (RTCP receivers report on every source they hear), else `media: far end never confirmed the probe's audio (no echo, no RTCP report)`; `expect: none` adds the same text as a warning, and `audio` does not ask. Then, unless less than 2 s was measured (`media: only 1.2s measured; quality thresholds not applied`) or the worker was too busy to time media (its sender's lateness p95 above 5 ms, more than 5% of its send slots skipped, or the process's goroutine scheduling latency p99 above 5 ms over the call: `tx.reliable: false` and `media: worker too busy to time media (send p95 9.1ms); quality not judged`), each max or min breached on a basis fails the check and joins `assertions_failed` (`loss: 5.00% > 2% (inbound)`, `jitter: 34ms > 30ms (round trip)`, `mos: 3.41 < 3.60 (outbound, RTCP)`, `rtt: 420ms > 300ms (echo)`, or `(RTCP)` for an RTCP round trip), each warn adds a warning (`mos: 3.90 < 4.00 (warn, inbound)`) and never `latency_warn_ms`, and an RTT threshold with neither an echo nor an RTCP round trip to measure warns `rtt: not measured (no echo or RTCP)`. Warnings also report a port latch, SSRC changes, a far end that stopped sending more than 1 s before the hang-up, an inbound flood cut off at the record cap, and ignored foreign packets; when the BYE goes unconfirmed and the far end's audio keeps arriving more than 1 s after it, the teardown warning reads `teardown: BYE unconfirmed; far end still sending audio after the BYE`, since the call is probably still up and billed. A worker shutdown mid-hold keeps the call's verdict and applies no media rule. `error` and `failure` are both failing evidence: a quality failure opens an outage and counts as downtime and against [SLAs](/docs/slas/), like `max_pdd_ms`, and recovery takes a single passing check unless `recovery_threshold` asks for more, so set `max_*` well outside normal variance and use `warn_*` for the band. Each location measures its own call: poor quality at some locations reads as `degraded` through quorum. A worker that predates call quality refuses a monitor with `call.media` before it resolves or sends anything, with the error `invalid SIP config: call.media: media analysis is not available yet`: upgrade that location's worker. In the operator UI an answer-mode test call's form has a Call quality section: `Measure call quality` preselects `expect: audio` (\"Far end sends audio\"; the others are \"Measure only\", \"Two-way audio (echo or RTCP)\" and \"Echo test line\"), raises a shorter hold to 5000 ms (6000 for two-way audio) and the timeout to fit it, checks the rules above before saving, and, when the monitor runs from locations, warns that their workers must support call quality; the Test and Run now confirmations say the call sends test audio. The detail page's Server panel adds the latest call's MOS, loss and jitter for each basis it could judge (amber past the monitor's warn or failure thresholds, or, with none set, a MOS below 4.0 or loss above 1%; jitter only against the monitor's own), its round trip (the echo's median once 5 echoes matched, else RTCP's, as the RTT thresholds read it, amber past them), whether audio flowed both ways, why nothing was measured when it was not (a refused address still shows the far end's audio when enough of it arrived), figures the worker did not judge because it was too busy to time media marked `not judged` and never amber, and an upgrade hint while a location's newest check was refused by a worker that predates call quality; a Call quality card charts MOS, loss and jitter per basis over the overview's range, with the thresholds as reference lines. A call adds a point to a basis only when it measured enough to judge it and the worker was not too busy to time media, and the points are the monitor's checks from any location (the newest per time bucket on longer ranges), so a dip at one location can fall between them.",
            },
          ],
        },
        {
          type: "callout",
          tone: "info",
          title: "Protocol health is deliberately narrow",
          text:
            "A successful TCP connection does not prove an application protocol is healthy, and a matching UDP reply proves only that something at that address answered with those bytes. A gRPC monitor requires the standard health service. A SIP `INVITE` test call completes call signalling with a valid audio offer and, with `call.media`, measures G.711 audio during the hold. Media is G.711 only; there is no DTMF, no SRTP, and no echo detection that survives transcoding (an echo is recognised by the probe's SSRC or its payload marker); RTCP describes the hop that terminates RTP (often an SBC), reports only network loss and jitter (no loss pattern or late discards), and `two_way` needs a hold of at least 6 s for a report to arrive; and the MOS is an E-model estimate, not a perceptual score such as PESQ or POLQA. The offer is RTP/AVP only, so SRTP-only trunks answer 488.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "SIP test calls are real calls",
          text:
            "Every check of an `INVITE` monitor places a real call that the carrier may bill: at the 60 s floor from three locations that is 4,320 calls a day, and `Run now` (one call per selected location) and `Test` dial too. With `call.media` every call holds at least 3 s, and 6 s with `expect: two_way`: about 3 or 6 billed seconds more per check on per-second billing, and `Run now` and `Test` also send test audio. A test-call monitor keeps its interval while `suspect` (no fast recheck), so that figure is an upper bound apart from `Run now` and `Test`. Call a dedicated test number that accepts as many concurrent calls as the monitor has locations, since concurrent calls to a single-channel number answer 486. Repeated authentication failures from several locations every minute can get the probes' addresses banned by a carrier's fail2ban. There is no per-tenant call budget or run-now cooldown yet; the interval floor, the tenant-admin gate and the workers' `SIP_CALL_*` settings are the limits. In the operator UI the form's `Test call (INVITE)` method is offered to tenant admins only and shows this estimate (calls a day across the monitor's locations) next to the call settings; test-call monitors carry a `CALL` type badge instead of `SIP` in monitor lists (status pages keep `SIP` and show the monitor's SIP server, `host`, never the number it calls); `Test call` and the monitor page's `Run check` ask for confirmation before dialing; and for anyone but a tenant admin `Run check`, `Pause`/`Resume` and `Clone` are hidden and the settings are read-only.",
        },
      ],
    },
    {
      id: "mail",
      title: "SMTP, IMAP, and POP3",
      intro:
        "A mail server monitor checks that a server answers its protocol, upgrades to TLS when asked, and, with credentials, accepts a login. A check stops there: it never sends mail (no `MAIL`, `RCPT` or `DATA`), never selects or examines a mailbox, and never lists, retrieves or deletes a message, so it leaves nothing on the server.",
      blocks: [
        {
          type: "table",
          columns: ["Field", "Purpose"],
          rows: [
            ["`host`", "Required. Hostname or IP address of the server."],
            ["`port`", "Optional. Defaults by type and `security`: SMTP 25 (`none`), 587 (`starttls`), 465 (`tls`); IMAP 143, 143, 993; POP3 110, 110, 995."],
            ["`security`", "Required. `none` (cleartext throughout), `starttls` (upgrade in-band with `STARTTLS`, or `STLS` for POP3; the server must advertise it, and the check fails rather than continue in cleartext), or `tls` (TLS from the first byte)."],
            ["`tls_skip_verify`", "Accept a self-signed or mismatched certificate. Needs `starttls` or `tls`, like the next two fields."],
            ["`tls_server_name`", "The name sent as SNI and verified in the certificate; defaults to `host`."],
            ["`tls_min_days_valid`", "Open a [`tls_expiry` alert](/docs/alerting/#host-and-mesh) when the earliest-expiring certificate of the presented chain has fewer days left; the check itself still passes, as for TCP. A TLS session that yields no certificate fails the check with `tls: missing certificate info`."],
            ["`username`, `password`", "Optional login, set together. `password` is a [protected secret](#secrets). Credentials need `starttls` or `tls`: with `security: none` the API refuses them unless `allow_plaintext_auth` is also `true`."],
            ["`allow_plaintext_auth`", "Only with `security: none`: send the login in cleartext anyway. Refused with any other `security`."],
            ["`ehlo_name` (SMTP)", "The name sent in `EHLO` and `HELO`: a hostname or an address literal such as `[192.0.2.1]`. Defaults to `probara.invalid`."],
            ["`expect_banner` (SMTP)", "Text, at most 256 bytes, that the `220` greeting must contain."],
          ],
        },
        {
          type: "definitions",
          items: [
            {
              term: "SMTP",
              description:
                "The greeting must be `220`; any other code fails the check (\"server refused the session\"). The check sends `EHLO`, falling back to `HELO` when the server answers `EHLO` with a `5xx` (a `HELO` session advertises nothing, so `starttls` and a login then fail as not advertised). With `starttls` it sends `STARTTLS`, requires `220`, completes the handshake and sends `EHLO` again. With credentials it uses `AUTH PLAIN`, or `AUTH LOGIN` when `PLAIN` is not advertised, and requires `235`; `535` and other `5xx` answers read \"authentication rejected\". Then `QUIT`.",
            },
            {
              term: "IMAP",
              description:
                "The greeting must be `* OK` or `* PREAUTH`; `* BYE` and anything else fail. The check sends `CAPABILITY`, then `STARTTLS` when asked (it must be advertised, and is not possible after `PREAUTH`) followed by `CAPABILITY` again. With credentials it sends `LOGIN`, as quoted strings, or as a literal for a value outside 7-bit ASCII; a `NO` reads \"authentication rejected\". It never sends `LOGIN` while the server advertises `LOGINDISABLED` on the connection, and fails saying so. A `PREAUTH` server is already signed in, so no login is attempted and the result records `preauth`. Then `LOGOUT`.",
            },
            {
              term: "POP3",
              description:
                "The greeting must be `+OK`. The check sends `CAPA`; a server that answers `-ERR` (one from before RFC 2449) is tolerated, and with `starttls` it is then sent `STLS` anyway, its answer deciding. A server whose `CAPA` list lacks `STLS` fails as not advertised. With credentials it sends `USER` and `PASS`; a `-ERR` reads \"authentication rejected\". Then `QUIT`, which leaves the maildrop untouched.",
            },
          ],
        },
        {
          type: "paragraph",
          text:
            "Every result records `metrics_data.smtp`, `metrics_data.imap` or `metrics_data.pop3`: `host`, `port`, `security`, `banner` (the greeting, at most 256 bytes), `capabilities` (the last list the server sent, after the TLS upgrade when there was one, at most 64 entries), `tls` (the certificate, recorded under `tls_skip_verify` too, where the [`tls_expiry` alert](/docs/alerting/#host-and-mesh) and status pages read it), `tls_version`, `authenticated` (only when a login was attempted), `preauth` (IMAP), and the step timings `connect_ms`, `greeting_ms`, `tls_ms` and `auth_ms`. A failure keeps what was measured before it, so a rejected login still records the certificate. Latency runs from the connection attempt to the last step before the goodbye. The monitor page's Server panel shows the greeting, the TLS version and the certificate.",
        },
        {
          type: "list",
          items: [
            "A failure names its step: `greeting: timed out (check timeout 10s)`, `STARTTLS not advertised`, `authentication rejected: 535 5.7.8 …`. Server text in a message is stripped of control characters, cut at 200 characters, and has the password, and its base64 forms, replaced by `***`.",
            "Every read and write runs under the check's timeout. A server line longer than 8,192 bytes, or more than 64 KiB read in one check, fails the check at that step. The goodbye (`QUIT`, `LOGOUT`) waits at most 2 seconds and is skipped once the session is broken.",
            "A server that sends data after its `STARTTLS` go-ahead and before the handshake fails the check: those bytes were never protected.",
            "Dialing follows the worker's [network policy](/docs/security/#ssrf-network-policy); a refused address is an `error`, not a failure. A configuration the worker refuses (credentials over cleartext without `allow_plaintext_auth`) is an `error` too.",
          ],
        },
        {
          type: "callout",
          tone: "info",
          title: "Known limits",
          text:
            "There is no opportunistic STARTTLS: `starttls` requires the upgrade, `none` never attempts it. SMTP logs in with `PLAIN` or `LOGIN` only (no `CRAM-MD5`, `XOAUTH2` or other SASL mechanism), IMAP with `LOGIN` only (no `AUTHENTICATE`), POP3 with `USER`/`PASS` only (no `APOP`, no `AUTH`). There is no private CA field as on TCP monitors (`tls_ca_pem`): a certificate from a private CA needs `tls_skip_verify`. TLS 1.2 is the minimum version. A private-location worker that predates these types runs none of their checks (it logs `Unknown monitor type` and reports nothing, so the monitor's state from that location goes stale); upgrade location workers before assigning them.",
        },
        {
          type: "code",
          language: "json",
          code:
            '{\n  "host": "imap.example.com",\n  "security": "tls",\n  "tls_min_days_valid": 14,\n  "username": "monitor@example.com",\n  "password": "secret"\n}',
        },
      ],
    },
    {
      id: "websocket",
      title: "WebSocket monitors",
      blocks: [
        {
          type: "table",
          columns: ["Variable", "Purpose"],
          rows: [
            ["`url`", "Required `ws://` or `wss://` endpoint"],
            ["`headers`", "Optional upgrade request headers"],
            ["`tls_skip_verify`", "Disable WSS certificate verification"],
            ["`send_message`", "Optional text frame sent after the upgrade"],
            [
              "`expected_substring`",
              "Require the first received message to contain this text",
            ],
            [
              "`max_latency_ms`",
              "Fail if connection/exchange latency exceeds the maximum",
            ],
            [
              "`warn_latency_ms`",
              "Record a warning metric below the hard maximum without failing the monitor",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Without a message or expected substring, a successful WebSocket upgrade is sufficient. With an expectation, the worker reads the first response message and performs a substring check.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Header values are secret material",
          text:
            "WebSocket header values are encrypted when a secrets key is configured and returned as `***` through the API. Header names remain visible.",
        },
      ],
    },
    {
      id: "prometheus",
      title: "Prometheus query monitors",
      intro:
        "A Prometheus monitor turns any PromQL instant query into an uptime signal. The worker POSTs the query to `/api/v1/query` on the configured base URL and compares every returned float sample against a threshold.",
      blocks: [
        {
          type: "table",
          columns: ["Field", "Purpose"],
          rows: [
            ["`url`", "Required `http://` or `https://` Prometheus base URL, including any reverse-proxy prefix. Credentials, query parameters, and fragments are rejected."],
            ["`query`", "Required PromQL expression, up to 16 KiB. Syntax is validated by Prometheus when the worker runs it."],
            ["`operator`", "Required comparison: `gt`, `gte`, `lt`, `lte`, `eq`, or `ne`"],
            ["`threshold`", "Required finite number in the query's own units; zero and negative values are valid"],
            ["`no_data_status`", "Result when the query returns no samples: `failure` (default), `error`, or `success`"],
            ["`auth_type`", "`none` (default), `basic` with `username` and `password`, or `bearer` with `bearer_token`"],
          ],
        },
        {
          type: "paragraph",
          text:
            "The monitor is healthy only when **every** returned sample satisfies the comparison, so an instant vector with several series is treated as several assertions. Use PromQL aggregation such as `sum`, `max`, or `min` when one value should decide. Scalar and instant-vector float results are supported; range vectors, string results, and native histogram samples report an error.",
        },
        {
          type: "table",
          columns: ["Query", "Healthy condition"],
          rows: [
            ["`up{job=\"api\"}`", "`eq` 1"],
            ["`sum(queue_depth)`", "`lt` 1000"],
            ["`100 * sum(rate(http_requests_total{status=~\"5..\"}[5m])) / sum(rate(http_requests_total[5m]))`", "`lt` 5"],
          ],
        },
        {
          type: "list",
          items: [
            "NaN and infinite samples, including division by zero, report an error rather than a threshold verdict.",
            "Query warnings from Prometheus indicate potentially partial evaluation and report an error, never a healthy result.",
            "HTTP errors, malformed responses, redirects, and connection failures report an error. Redirects are never followed and HTTPS certificates are always verified.",
            "Responses are capped at 2 MiB; aggregate large queries rather than relying on truncation.",
            "The worker's SSRF policy and allowed CIDRs apply, including DNS resolution at connection time. Pick a private location whose worker can reach the endpoint when Prometheus is internal.",
          ],
        },
        {
          type: "paragraph",
          text:
            "Check results record the sample count, the number of samples outside the threshold, and up to twenty numeric values. Labels and raw upstream error bodies are not stored. **Test query** in the form runs the current configuration through a worker without saving; when editing, saved masked credentials are resolved for that monitor.",
        },
        {
          type: "callout",
          tone: "info",
          title: "Prefer a numeric query plus a Probara threshold",
          text:
            "A PromQL filter such as `up == 0` returns an empty vector when everything is healthy, which then falls under `no_data_status`. Querying the numeric value and expressing the threshold in Probara is easier to read and preview.",
        },
      ],
    },
    {
      id: "domain",
      title: "Domain expiry monitors",
      intro:
        "A domain monitor watches when a domain's registration expires and opens a `domain_expiry` alert before it lapses. The worker asks the registry over RDAP and falls back to WHOIS for registries without RDAP, or without an expiry date in it.",
      blocks: [
        {
          type: "table",
          columns: ["Field", "Purpose"],
          rows: [
            ["`domain`", "Required. The name to watch, without scheme, port or path. A subdomain is watched through its registered domain (`www.shop.example.co.uk` checks `example.co.uk`), found with the ICANN section of the public suffix list; a platform suffix such as `github.io` counts as the platform's own domain. Internationalized names are looked up in punycode. IP addresses, bare top-level domains or public suffixes, and names under a TLD the list does not know (`.local`, `.internal`, a made-up TLD) are refused. The list ships with each release, so a TLD delegated after it is refused until an update."],
            ["`min_days_valid`", "Warning window in days, 0 to 3650, default 30: a registration with fewer days left opens a `domain_expiry` alert. 0 alerts only once it has expired."],
          ],
        },
        {
          type: "paragraph",
          text:
            "The schedule has a floor of one hour (`interval_seconds` of at least 3600), the monitor runs from at most one location (a registry answers the same from everywhere, so more would only multiply lookups), and \"mark down after\" (`consecutive_failures_threshold`) is at least 2, so a single registry answer never marks a domain down. The API refuses anything else, on create and on every update, a type change included. The form starts at once a day with a 30 s timeout. **Test lookup** in the form asks the registry through a worker without saving; it needs write permission, since every lookup spends the registries' rate limit on the worker's shared address.",
        },
        {
          type: "table",
          columns: ["Lookup result", "Check", "Alert"],
          rows: [
            ["Expiry known, outside the window", "`success`", "Any open `domain_expiry` alert resolves"],
            ["Expiry known, inside the window", "`success` (the monitor stays up)", "`domain_expiry` with the days left, the date and the registrar"],
            ["Date passed, registry reports an auto-renew or renew grace period", "`success`", "`domain_expiry` at 0 days left, noting the grace period"],
            ["Expired, in redemption or pending delete", "`failure`", "Availability alert after two failing lookups, and `domain_expiry` reads as expired"],
            ["Not registered", "`failure`", "Availability alert after two failing lookups"],
            ["On hold (`clientHold`, `serverHold`)", "`success`", "None: the page shows the hold; the outage it causes (no DNS) is for a DNS or HTTP monitor"],
            ["Expiry cannot be determined", "`success`, with `unknown_reason`", "`domain_expiry` with no value, once it persists (below)"],
          ],
        },
        {
          type: "paragraph",
          text:
            "\"Not registered\" needs more than one answer. An RDAP `404` counts only when it is an RDAP answer (an `application/rdap+json` or JSON body), not a plain web page where an RDAP server used to be; WHOIS is then asked too, and when WHOIS holds the name, its answer wins. `not_found_confirmed` records that RDAP and WHOIS both said so. Either way, the check fails and the monitor goes down only when the next lookup says so again. A WHOIS reply that refuses the query (a rate limit, a block, \"try later\", \"query rate exceeded\") is never read as \"not registered\", even when it also says \"not found\": it is an undetermined expiry.",
        },
        {
          type: "paragraph",
          text:
            "An undetermined expiry is not an outage of the domain, so it never fails the check, and it is not left silent either. It happens when the registry publishes no expiration date, when neither RDAP nor WHOIS is known for the TLD, when a WHOIS answer cannot be parsed, or when every lookup fails or is throttled. The monitor page then shows **expiry unknown** and the reason. A recorded expiry keeps counting for 7 days, so a registry outage or a rate limit does not lose it; once no lookup in the last 7 days found a date and at least two check rounds could not determine one (the results of one round from several sources count once), the alerter opens a `domain_expiry` alert without a value (\"Domain Expiry Unknown\") that resolves when a date is read again. Some registries never publish an expiry date at all; for those (`.de` today) the form and the monitor page say that the monitor can only detect that the domain stops being registered, and no \"expiry unknown\" alert opens.",
        },
        {
          type: "list",
          items: [
            "RDAP servers come from the IANA bootstrap registry. Workers ship a snapshot of it and refresh it from `data.iana.org` once a day in the background; a worker that cannot reach IANA, such as one at a private location with restricted egress, keeps using the snapshot shipped with its release. Only `https` RDAP servers are used; a TLD whose registry lists plain `http` only falls back to WHOIS.",
            "WHOIS asks `whois.iana.org` which server holds the TLD (cached for a day, at most 2048 TLDs), asks that server, and follows one registrar referral when a thin registry's answer has no expiry date: at most three queries, all to port 43 of a hostname. Dates are read from the formats the common registries use; a day/month-ambiguous date such as `03/04/2027` is not guessed at and reads as unknown. A date without a time zone is read as UTC.",
            "Each worker throttles its own lookups per registry server: a burst of 20, then one a second. A server that answers HTTP `429` (honouring `Retry-After`) or refuses a WHOIS query is left alone for 5 minutes (between 1 minute and 1 hour). A throttled lookup is an undetermined expiry with the reason, never a failure.",
            "Lookups always refuse private, loopback, link-local and other reserved destinations, even on a worker with `HTTP_BLOCK_PRIVATE_IPS=false`: every server is chosen by the bootstrap data or by a remote referral, never by the monitor, so an answer cannot steer the worker into its own network. `HTTP_ALLOWED_CIDRS` still admits ranges you trust. RDAP redirects are followed only to `https` on a hostname and the default port, at most three hops; WHOIS referrals must name a hostname.",
            "RDAP gets at most two thirds of the timeout when WHOIS may still have to answer. Responses are capped at 1 MiB (RDAP) and 256 KiB (WHOIS).",
            "A worker at a private location needs outbound HTTPS to the registries' RDAP servers and TCP 43 to their WHOIS servers.",
          ],
        },
        {
          type: "paragraph",
          text:
            "Every lookup records `metrics_data.domain`: `domain` (the registered name looked up), `expires_at`, `days_until_expiry`, `registered_at`, `updated_at`, `registrar`, `statuses`, `registered` (`false` when a registry does not hold the name, absent when no registry answered), `not_found_confirmed`, `source` (`rdap` or `whois`), `server`, `rdap_error` (why RDAP did not answer, or what it said, when WHOIS did), `unknown_reason`, `no_expiry_published`, `renewal_grace` and `on_hold`. The monitor page's Registration panel shows the latest.",
        },
      ],
    },
    {
      id: "inventory",
      title: "Certificate and domain inventory",
      intro:
        "The **Certificates** page lists every TLS certificate and domain registration the workspace's monitors observe, soonest expiry first. It is built only from what checks already record: it never probes anything itself.",
      blocks: [
        {
          type: "table",
          columns: ["Monitors", "What reaches the inventory"],
          rows: [
            ["HTTP (`https://`), SIP with `transport: tls`, TCP with `use_tls`, SMTP, IMAP and POP3 with `security: starttls` or `tls`", "The server's certificate, from every check. These are also the types whose `tls_min_days_valid` opens a `tls_expiry` alert"],
            ["gRPC with TLS, WebSocket (`wss://`), PostgreSQL, MySQL, SQL Server, MongoDB, RabbitMQ and Redis over TLS", "The server's certificate, from every check that completed the TLS handshake. Inventory and display only: these types have no `tls_expiry` alert, and the API refuses `tls_min_days_valid` on them (a monitor saved with it before then has it removed on upgrade, by migration 000127, so it stays editable). A status page also shows its days left, as for the types above"],
            ["Domain", "The registration (**Domains** tab)"],
          ],
        },
        {
          type: "paragraph",
          text:
            "A certificate is identified by the SHA-256 fingerprint of the server's own certificate (`fingerprint_sha256`, which every recorded TLS snapshot now carries). A result from a worker that predates fingerprints is identified by issuer and serial number instead, until a newer worker sees the same certificate and the entry takes its fingerprint. Rows appear as checks run, scheduled or **Run now**; **Test configuration** results are never stored, so they never appear. After an upgrade, certificates appear as each monitor next runs; each domain monitor's newest registration is filled in at once (migration 000126), since domain checks often run only daily.",
        },
        {
          type: "paragraph",
          text:
            "Expiry and days left are the chain's earliest, as the `tls_expiry` alert reads them, and a certificate reads as a warning inside the largest `tls_min_days_valid` among the monitors that see it (30 days when none sets one). When a monitor's locations are served different chains for the same certificate, the entry keeps the earlier chain expiry: a new chain reported by the location whose chain is shown replaces it at once, and one reported by another location is compared at the next refresh (at most every 5 minutes) and kept only if it expires sooner, or if the location that reported the shown chain no longer sees this certificate. A certificate is in use while it is the latest one seen by a location the monitor runs at now (its selected, enabled locations, else the default fleet), and only while that sighting is recent: within 24 hours, or three check intervals for a monitor that runs less often than every 8 hours. A monitor whose locations see different certificates, behind a CDN or during a rollout, lists each one as \"seen by N locations\". Known limitation: a MongoDB replica set reports its first listed host's certificate, and another member's while that host is unreachable, so when the members hold different certificates the entry shows a change, then another when the host is back. A location stops counting a certificate when it sees another, when one of its checks succeeds without TLS (TLS turned off, a plaintext fallback), when the monitor changes to a type that records no certificate, or when the monitor stops running there; a failed check leaves it as it was. The history keeps every certificate either way. When a monitor's certificate replaces another, the entry shows **changed** with the previous certificate's issuer and expiry, and the detail view lists the monitor's history. Changes are shown, never alerted. Each monitor keeps its 20 most recently seen certificates, those in use always; a sighting refreshes an entry's last-seen time at most every 5 minutes.",
        },
        {
          type: "paragraph",
          text:
            "The **Domains** tab shows each domain monitor's registration as its last lookup recorded it: registrar, expiry and days left (a warning inside the monitor's `min_days_valid`), and a **renewed** marker with the previous date once a later lookup finds a later expiry. An undetermined expiry reads **expiry unknown** with the reason. Inventory rows are deleted with their monitor and their workspace. The same data is available through the [inventory API](/docs/api/#inventory) and the MCP tools `list_certificate_inventory`, `get_monitor_certificate_history` and `list_domain_inventory`.",
        },
      ],
    },
    {
      id: "data-services",
      title: "Redis, PostgreSQL, MySQL, SQL Server, MongoDB, and RabbitMQ",
      intro:
        "Data-service monitors perform a real protocol handshake. Database monitors can optionally run a read query and assert its first returned value.",
      blocks: [
        {
          type: "table",
          columns: ["Type", "Connection variables", "Additional verification"],
          rows: [
            [
              "`redis`",
              "`connection_string` (`redis://` or `rediss://`) or `host`, `port` (6379), `username`, `password`, `db` (0–15), TLS",
              "`PING` and optional `expected_role` of `master` or `replica`",
            ],
            [
              "`postgres`",
              "PostgreSQL URI/key-value DSN or `host`, `port` (5432), `database` (`postgres`), `username`, `password`, `ssl_mode`",
              "Optional `query` and first-column value assertion",
            ],
            [
              "`mysql`",
              "MySQL URI/driver DSN or `host`, `port` (3306), `database`, `username`, `password`, TLS",
              "Optional `query` and first-column value assertion",
            ],
            [
              "`mssql`",
              "`sqlserver://` URI or ADO string (`server=host,port;user id=…;password=…`), or `host`, `port` (1433), `database`, `username`, `password`, TLS",
              "Optional `query` and first-column value assertion; records the server version (`SERVERPROPERTY('ProductVersion')`)",
            ],
            [
              "`mongodb`",
              "`mongodb://` / `mongodb+srv://` URI or `host`, `port` (27017), paired username/password, `auth_source`, TLS",
              "Optional `replica_set` topology and reachable-primary requirement; optional cluster checks via `collect_replication`, `collect_connections`, `collect_cache`, `collect_memory`, `collect_network`, `collect_cpu`",
            ],
            [
              "`rabbitmq`",
              "`amqp://` / `amqps://` URI or `host`, port (5672 or 5671 with TLS), username/password, `vhost`",
              "AMQP handshake, authentication, and virtual-host access; it does not publish a message",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "PostgreSQL, MySQL and SQL Server query assertions use `query_value_op` with `equals`, `not_equals`, `contains`, or numeric comparison operations against the first column of the first returned row. A configured query must return a row.",
        },
        {
          type: "paragraph",
          text:
            "These monitors share optional `max_latency_ms` and `warn_latency_ms`. The maximum is a hard failure; the warning threshold annotates metrics without changing a successful check to failure.",
        },
        {
          type: "paragraph",
          text:
            "MongoDB monitors can additionally enable per-feature cluster checks, each an individually toggleable read-only admin command: `collect_replication` runs `replSetGetStatus` (member states, health, and replication lag), while `collect_connections`, `collect_cache`, `collect_memory`, `collect_network`, and `collect_cpu` read their sections from a single `serverStatus` call (connections, WiredTiger cache, resident/virtual memory, network I/O and opcounters, and — on Linux servers — mongod process CPU time; host-level CPU is agent-monitor territory). Both commands are covered by MongoDB's built-in `clusterMonitor` role — no `clusterAdmin`, `root`, or write privileges. When the monitoring user lacks the role, the affected data is skipped and flagged in the check's metrics (`unavailable`) without failing the check; on a standalone server the replication check reports \"not a replica set\". Replication lag supports the same warn/max split as latency: `warn_replication_lag_seconds` annotates, `max_replication_lag_seconds` fails the check and flows through normal availability alerting — and it fails closed, so if replication status becomes unreadable (role revoked, command timeout, standalone target, no primary) the check fails rather than silently passing.",
        },
        {
          type: "paragraph",
          text:
            "The monitor detail page charts the collected cluster metrics over the overview's selected range — replication lag (with the warn/max thresholds drawn as reference lines), connections, WiredTiger cache, memory, and, for the cumulative operation, network, and process-CPU counters, per-second rates derived between consecutive snapshots. Longer ranges are downsampled to at most 720 snapshots (the newest check per time bucket), so gauges become point samples while rates stay averaged across the skipped checks. The snapshots come from raw check results, so ranges beyond the 30-day raw retention show the last 30 days.",
        },
        {
          type: "callout",
          tone: "info",
          title: "Granting clusterMonitor",
          text:
            "`db.grantRolesToUser(\"monitoring\", [{ role: \"clusterMonitor\", db: \"admin\" }])` is the only grant the cluster checks need. Without it the basic connect/ping/latency monitoring keeps working unchanged.",
        },
        {
          type: "table",
          columns: ["TLS variable", "Meaning"],
          rows: [
            [
              "`tls_enabled`",
              "Require TLS with a verified certificate, in field and connection-string mode alike. PostgreSQL uses `ssl_mode` instead (`disable`, `require`, `verify-full`)",
            ],
            ["`tls_skip_verify`", "Skip server certificate verification (not for PostgreSQL, where `ssl_mode` decides)"],
            [
              "`tls_ca_pem`",
              "Trusted CA certificate(s). They replace the system trust store: only a certificate issued by one of them is accepted",
            ],
            ["`tls_client_cert_pem`", "Client certificate for mutual TLS"],
            [
              "`tls_client_key_pem`",
              "Client private key; must be paired with the client certificate. Turning TLS off in the operator UI (or PostgreSQL `ssl_mode` `disable`) submits it as `\"\"`, clearing the stored key along with the certificate",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "With a connection string the TLS fields still count: asking for TLS in a field (`tls_enabled`, `ssl_mode`, a pasted CA or client certificate) never ends in a plaintext login, and the fields never weaken what the string asks for. Where the two contradict each other, such as `sslmode=disable` next to a CA, the API refuses the monitor; one that is already stored, or whose connection string was not resubmitted, fails its checks with a `config:` error that names the conflict and never quotes the connection string. A connection string without any TLS field behaves as its driver defines. Earlier versions ignored some of these fields next to a connection string, so such a monitor can start failing with a `tls:` error until the server's TLS, the CA or the fields are corrected. With the discrete fields this concerns only a PostgreSQL client certificate that was being ignored: with `ssl_mode: disable`, or without an `ssl_mode` on a server that offers no TLS, the check used to log in over plaintext and now fails.",
        },
        {
          type: "paragraph",
          text:
            "PostgreSQL holds to the stricter of `ssl_mode` and the connection string's `sslmode`; with neither, it tries TLS without verification and falls back to plaintext (`prefer`). `require` means TLS without certificate verification. A pasted CA is always enforced: the chain and the host name are checked (`verify-full`), whatever weaker mode is set, unless the connection string says `sslmode=verify-ca`, which checks the chain but not the name. A client certificate also requires TLS. Next to a connection string the server certificate is then verified unless `require` is set; with the discrete fields an empty `ssl_mode` means `require`, so set `verify-full` or paste the CA to verify it. `ssl_mode: disable` cannot be combined with TLS certificates or with an `sslmode` of `require` or stricter, nor `sslmode=disable` with TLS certificates or an `ssl_mode` of `require` or `verify-full`.",
        },
        {
          type: "paragraph",
          text:
            "MySQL and MongoDB use TLS when the connection string turns it on (`tls=true`; for MongoDB also `ssl=true` and any `mongodb+srv://` URI), when `tls_enabled` is set, or when TLS certificates are pasted; next to a MySQL connection string `tls_skip_verify` alone also turns on TLS, unverified. The certificate is verified against the connection string's host, unless `tls_skip_verify` is set or the string itself skips verification (`tls=skip-verify` for MySQL, `tlsInsecure=true` for MongoDB). A MySQL driver DSN with `tls=preferred` accepts any certificate and falls back to plaintext on its own, but not next to `tls_enabled` or certificates. `tls=false` (or MongoDB's `ssl=false`) next to `tls_enabled` or certificates is refused.",
        },
        {
          type: "paragraph",
          text:
            "Redis monitors use TLS with a `rediss://` connection string, when `tls_enabled` is set, or when TLS material is pasted; a `redis://` URL with `tls_enabled` or TLS material is dialled over TLS exactly as `rediss://` would be. The worker dials through its network policy, completes the TLS handshake before sending anything else, `AUTH` included, and verifies the certificate against the host name you configured (the URL's host in connection-string mode, never the resolved address) and the system store, or only against `tls_ca_pem` when one is pasted (it replaces the system store), unless `tls_skip_verify` is set; the certificate is then recorded under `redis.tls`. A failed check dials once, with no retries. TLS is now enforced when enabled: earlier versions connected in plaintext despite the setting, so a monitor that had TLS enabled against a non-TLS Redis port fails until the setting or the port is corrected. A plaintext Redis never answers the TLS handshake, so such a check ends just before its timeout with `tls: handshake timed out: the server did not answer the TLS handshake; is this a plaintext Redis port?`; a refused certificate reads `tls: tls handshake: …` with the reason.",
        },
        {
          type: "paragraph",
          text:
            "RabbitMQ monitors use TLS with an `amqps://` connection string, when `tls_enabled` is set, or when TLS material is pasted; an `amqp://` URL with `tls_enabled` or TLS material is dialled as `amqps://`, keeping the URL's port (5671 when it names none) and verifying the certificate against the URL's host, and the certificate is recorded under `rabbitmq.tls`. Earlier versions dropped those options on an `amqp://` URL and logged in over plaintext, so a monitor that had TLS options set on an `amqp://` URL against a non-TLS port now fails until the options or the URL are corrected.",
        },
        {
          type: "paragraph",
          text:
            "SQL Server monitors use the TDS protocol over TCP only (no named pipes or shared memory). With TLS off they follow the driver's default: only the login packet is encrypted and the server certificate is not verified. `tls_enabled` encrypts the whole connection and verifies the certificate against the host name and the system store, or only against `tls_ca_pem` when one is pasted (it replaces the system store), unless `tls_skip_verify` (also `TrustServerCertificate=true`) is set; the certificate is then recorded under `mssql.tls`. Next to a connection string without an `encrypt` parameter `tls_enabled` means `encrypt=true`; next to one that turns encryption off (`encrypt=disable` or `encrypt=false`) it is refused. `tls_ca_pem` is accepted only where the certificate is verified: with `tls_enabled`, or a connection string with `encrypt=true` (or `strict`), and never with `TrustServerCertificate=true` or `tls_skip_verify`. SQL Server logins take no client certificate, so `tls_client_cert_pem` and `tls_client_key_pem` are refused, as are the `certificate` and `serverCertificate` connection-string parameters, which name files on the worker — paste the CA into `tls_ca_pem` instead. A monitor only logs in, so `change password`, `protocol=admin` and an `admin:` server (the dedicated admin connection) are refused too. These parameters are refused in every spelling the driver accepts (any case, spaces, the URI, ADO and `odbc:` forms), a URI must start with `sqlserver://` in lower case (the driver reads any other spelling as an ADO string), and a connection string the driver cannot parse fails with a fixed message that never quotes it. A named instance (`host\\instance`) needs a connection string; resolving it queries the SQL Server Browser on UDP 1434 through the same network policy. Logins are SQL Server authentication; Windows (NTLM) logins written as `DOMAIN\\user` in a connection string are passed to the driver but not tested here.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Use read-only query credentials",
          text:
            "Optional queries are sent as configured. Give Probara a minimally privileged, read-only database account and use bounded diagnostic queries. The check timeout is not a substitute for database-side query limits.",
        },
      ],
    },
    {
      id: "synthetic-api",
      title: "Synthetic API journeys",
      intro:
        "A synthetic API monitor runs 1–20 ordered HTTP steps with variables, assertions, and extraction from earlier responses.",
      blocks: [
        {
          type: "table",
          columns: ["Level", "Variables"],
          rows: [
            [
              "Journey",
              "`base_url`, `failure_mode`, `variables`, `secret_variables`, and ordered `steps`",
            ],
            [
              "Step",
              "Unique `id`, optional `name`, `request`, `assert`, and `extract` definitions",
            ],
            [
              "Request",
              "`method`, `url`, headers, body, 1–300 second timeout, redirect policy, maximum 0–50 redirects",
            ],
            [
              "Extraction",
              "Globally unique variable `name`, source `json` or `header`, source path/name, and optional `sensitive` marker",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "URLs may be absolute, or relative when `base_url` is present. Static and extracted variables are referenced with `{{variable_name}}` in a step's URL, header values, body, and assertion values; a variable extracted by a step is available from the next step on. An unknown variable in the URL, a header or the body makes the step an error. `secret_variables` are referenced the same way, but their values are [secrets](#secrets) (encrypted, returned as `***`), and the worker replaces every value of theirs with `[REDACTED]` in everything a check reports (step URLs, errors, assertion messages, extracted values), including the URL-encoded, JSON-escaped and HTML-escaped spellings of the value; a name may not be both a variable and a secret variable. A step header with a credential name (the HTTP header rule) whose value is a literal, without a `{{reference}}`, is moved on save into a generated secret variable named `<step id>_<header>` and replaced by its reference. A redirect hop that leaves the step URL's origin (the HTTP monitor's rule, a same-host `http` to `https` upgrade included) is followed without the credential-named headers, the headers that reference a secret variable or a sensitive extraction, and the `Referer`; it is refused, failing the step with a `redirect refused` error, when the step URL or body carries a secret variable or a sensitive extraction, or when the step carries credentials and the hop would re-send the body. A secret shorter than 4 characters is replaced only where it stands as a whole token (bounded by anything but a letter or digit, or by an escape such as `%22` or `\\n`), so the same characters inside a longer word stay visible; use longer secrets. A redirect is refused for a secret only when the step's URL or body template references it by `{{name}}`, never because a secret's value happens to appear in an ordinary URL. The operator UI warns next to a step that references a name no variable, secret variable or earlier extraction defines; the save still goes through, and the worker fails that step. `failure_mode` is `fail_fast` by default; use `continue` when later diagnostic steps should still execute after a failed step. Every step's request and redirect hops dial under the worker's [network policy](/docs/security/#ssrf-network-policy).",
        },
        {
          type: "paragraph",
          text:
            "Assertions can target status, response headers, body text, or JSON paths. Status supports equality, inequality, and membership. Text and header checks support existence, equality, containment, regular expressions, and negative forms. JSON checks additionally support numeric and boolean operations.",
        },
        {
          type: "paragraph",
          text:
            "An assertion's `value` is a JSON value, and its type decides the comparison. Header and body operations, and JSON `contains`, `regex` and their negative forms, compare text: a string's content, else the value's compact JSON text, which storage can normalize (object keys are reordered), so send text as a JSON string. JSON `equals` and `not_equals` compare by type: a string matches the value's text (`\"123\"` also matches the number `123`); a number or boolean matches a value of that type or a string that parses as one; arrays and objects compare structurally; and a missing path equals nothing, so `not_equals` passes on it. In the operator UI the value input is a JSON literal or plain text: for JSON equals, `123` and `true` are a number and a boolean and `\"123\"` (quoted) is the string, while text assertions always submit what was typed. Templates work in the string values of header, body and JSON text assertions and of JSON `equals`/`not_equals`; status, `number_*` and `bool_is` values cannot be templated (saving one is rejected), and `exists` ignores its value. A defined variable is inserted as-is (in a `regex` its characters keep their regex meaning); a name that is not defined is left as literal text, so a typo shows up as an ordinary assertion failure displaying the unresolved `{{name}}`. Assertion messages show a value extracted as `sensitive` by an earlier step as `[REDACTED]` wherever it was substituted into the expected value, and elsewhere in the message when it is at least 4 characters long. A step's assertions run before its own extraction, so an assertion on a value that step extracts shows it unredacted, and a sensitive value placed in a URL is visible in step results (request errors and each step's recorded `url`). Put a credential that must never appear in results in `secret_variables` instead, which are redacted everywhere.",
        },
        {
          type: "code",
          language: "json",
          title: "Two-step API journey",
          code:
            '{\n  "base_url": "https://api.example.com",\n  "failure_mode": "fail_fast",\n  "variables": {"user": "monitor@example.com"},\n  "steps": [\n    {\n      "id": "login",\n      "request": {\n        "method": "POST",\n        "url": "/login",\n        "headers": {"Content-Type": "application/json"},\n        "body": "{\\"email\\":\\"{{user}}\\"}"\n      },\n      "assert": [\n        {"target": "status", "op": "equals", "value": 200}\n      ],\n      "extract": [\n        {"name": "token", "from": "json", "path": "token", "sensitive": true}\n      ]\n    },\n    {\n      "id": "profile",\n      "request": {\n        "method": "GET",\n        "url": "/me",\n        "headers": {"Authorization": "Bearer {{token}}"}\n      },\n      "assert": [\n        {"target": "json", "path": "email", "op": "equals", "value": "{{user}}"}\n      ]\n    }\n  ]\n}',
        },
        {
          type: "paragraph",
          text:
            "Result metrics include completed-step count, total latency, and the failed step identifier. Give every step a stable unique ID so failures remain intelligible after renaming display labels.",
        },
      ],
    },
    {
      id: "synthetic-browser",
      title: "Synthetic browser journeys",
      intro:
        "Browser monitors run 1–12 ordered actions in Chromium through Playwright.",
      blocks: [
        {
          type: "table",
          columns: ["Action", "Required variables", "Behavior"],
          rows: [
            ["`goto`", "`url`", "Navigate to a page"],
            ["`click`", "`selector`", "Click the matching element"],
            ["`fill`", "`selector`, `value`", "Replace an input value"],
            ["`wait_for`", "`selector`", "Wait until an element is available"],
            ["`assert_visible`", "`selector`", "Require an element to be visible"],
            [
              "`assert_text`",
              "`selector`, `value`",
              "Require the selected element to contain expected text",
            ],
            ["`assert_url`", "`value`", "Require the current URL to match"],
          ],
        },
        {
          type: "paragraph",
          text:
            "Journey variables include `start_url`, optional device profile, `failure_mode`, static `variables`, `secret_variables`, artifact settings, and steps. Each step has a unique ID and a 1–180 second timeout. `secret_variables` are referenced as `{{name}}` like static variables (in `start_url` and a step's URL, selector and value) but are [secrets](#secrets), and the worker replaces their values with `[REDACTED]`, in the same spellings and with the same short-value rule as API journeys, in everything the check reports: step URLs and selectors, errors (an `assert_text` failure quotes the page text), the final URL and artifact warnings. The guided login flow stores its password as the secret variable `password`. A failure screenshot is an image and is not redacted: a secret typed into a field the page shows as text, or displayed by the page, can appear in it (password inputs render masked); turn `screenshot_on_failure` off for such journeys. The operator UI warns about a step that references an undefined name, as for API journeys. The configuration model exposes screenshot, Playwright trace, and HAR-on-failure switches, but the current worker implements screenshots only; trace and HAR requests produce warnings rather than artifacts.",
        },
        {
          type: "paragraph",
          text:
            "Failure screenshots are exposed by the authenticated [monitor artifact endpoint](/docs/api/#monitor-endpoints) when the result contains a valid stored artifact path. Artifact availability depends on shared worker/API storage and retention. Do not build automation that expects trace or HAR files until worker support is implemented.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "The network policy does not apply to the browser",
          text:
            "Chromium resolves and connects on its own, so `HTTP_BLOCK_PRIVATE_IPS` and `HTTP_ALLOWED_CIDRS` are not applied to browser journeys at all: not to `start_url` or `goto` steps, and not to redirects, scripts, subresources or form submissions. A browser monitor reaches whatever its worker's network reaches. Run browser monitors only on a [location](/docs/locations/) whose network a journey may touch, and enforce egress there with firewall or Kubernetes network policy.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Selectors are part of your monitoring contract",
          text:
            "Prefer stable application-owned attributes over visual CSS structure. A browser journey can fail because the user interface changed even when the underlying API is healthy; pair it with narrower protocol monitors for diagnosis.",
        },
      ],
    },
    {
      id: "groups",
      title: "Monitor groups",
      blocks: [
        {
          type: "paragraph",
          text:
            "A `group` monitor stores member monitor IDs instead of executing a check. Its state is derived from its enabled, non-deleted leaf members' own states (a paused member or sub-group takes no part), in two views. For alerting, the group is down when any member is down, up when every member is up, suspect, or degraded, and unknown otherwise. For display in the operator UI and on status pages, a partial outage reads degraded: the group shows down only when every member with a verdict is down, degraded when some are down or degraded, and up otherwise. So a group can be alerting as down while it displays degraded.",
        },
        {
          type: "definitions",
          items: [
            {
              term: "`per_monitor` rollup",
              description:
                "The default for newly created groups. Member monitors alert independently and the group does not create an additional availability alert.",
            },
            {
              term: "`group` rollup",
              description:
                "Suppresses member availability alerts covered by that group and creates one group-level availability alert. Suppression ignores the group's own enabled flag, so pausing such a group silences its members too — see [group alert rollup](/docs/alerting/#group-rollup).",
            },
          ],
        },
        {
          type: "callout",
          tone: "info",
          title: "Groups are not locations or dependencies",
          text:
            "A group presents and rolls up a set of peers. A location controls where a check runs. A dependency expresses an upstream causal relationship used for [root-cause annotation](/docs/dependencies/#root-cause).",
        },
      ],
    },
    {
      id: "secrets",
      title: "Secret fields and masked updates",
      blocks: [
        {
          type: "paragraph",
          text:
            "When `PROBARA_SECRETS_KEY` is configured, verified monitor secret handling covers `password`, `connection_string`, and `tls_client_key_pem` for Redis, PostgreSQL, MySQL, MongoDB, and RabbitMQ, `password` and `connection_string` for SQL Server, the SSH `password`, `private_key` and `private_key_passphrase`, the SIP digest `password` (also used for INVITE test calls), the SMTP, IMAP and POP3 login `password`, the Prometheus `password` and `bearer_token`, every WebSocket header value, HTTP `secret_headers` values and `basic_auth_password`, gRPC `secret_metadata` values, and synthetic API and browser `secret_variables` values. API reads replace protected values with `***`. Every save (form, API, MCP, import) moves credential-named HTTP headers and gRPC metadata keys into their secret map, literal credential headers of synthetic API steps into secret variables, and credential-named synthetic `variables` into `secret_variables` under the same name, so they are never stored in plain text. A variable is credential-named when the last part of its name, split on `_`, `.`, `-` and camelCase, is `password`, `passphrase`, `secret`, `token` or `apikey`, or its last two parts are `api` `key`: `password`, `api_key`, `access_token`, `client_secret` and `authToken` are, while `token_url`, `token_type`, `password_reset_url` and a `forgot_password_link` selector stay ordinary variables. The synthetic forms show such a variable as secret before you save. A credential-named variable that would collide with another secret name differing only by case, or whose name a `{{reference}}` cannot reach, stays plain. Monitors saved before this release keep such values in plain text until they are saved again or the [backfill](/docs/security/#encryption-at-rest) moves them.",
        },
        {
          type: "list",
          items: [
            "Submit `***` again to preserve the already stored value.",
            "Omit the field entirely and the stored value is preserved as well, so an update that resubmits a config read back from the API cannot destroy a credential it was never shown.",
            "Submit a new value to replace and encrypt it.",
            "Submit an empty string to clear a protected field. That is the only spelling that removes a stored secret.",
            "WebSocket header names remain visible while their values are masked. Submitting the `headers` object edits it key by key, so a key left out of a submitted object is removed; omitting the whole object keeps the stored headers. HTTP `secret_headers`, gRPC `secret_metadata` and synthetic `secret_variables` follow the same rule. Two secret variable names may not differ only by case.",
            "A save whose config only conflicts once an omitted secret is kept is refused with a validation error naming the conflict: basic auth added while a stored `Authorization` secret header is kept, a plain header beside a kept secret one of the same name, a username removed while the password is kept, or an SSH `private_key` added while a stored `password` is kept (or the reverse). The operator UI's SSH login switch submits `\"\"` for the other method's secrets. Send `\"\"` to clear the stored secret, or leave it out of a submitted secret map.",
            "Secret keys, and the plain keys credentials are moved out of, are spelled exactly as documented: the API refuses a config key that matches one in another case, such as `Secret_Headers`, `Basic_Auth_Password`, `Headers`, `Metadata`, `Variables`, or a synthetic API step's `Request` or `Headers`.",
            "On create there is no stored value, so `***` is dropped exactly like an omitted field and the monitor is created without that secret. Cloning a monitor in the operator UI therefore never copies its secrets: the clone keeps WebSocket, HTTP secret header, gRPC secret metadata and synthetic secret variable names with blank values and leaves passwords, tokens, connection strings, SSH private keys and client keys empty, to be entered again.",
            "Testing a saved monitor with `POST /monitors/test` and its `monitor_id` resolves `***` against the stored secrets, so it needs write access for every type that can hold one, HTTP and gRPC included, even when that monitor holds none.",
          ],
        },
        {
          type: "callout",
          tone: "warning",
          title: "Masking is field-specific",
          text:
            "Do not assume every arbitrary config string is automatically secret. Use the product's designated protected fields and keep credentials out of names, tags, URLs, assertion messages, and other visible configuration.",
        },
      ],
    },
    {
      id: "operations",
      title: "Test, run, inspect, and delete",
      blocks: [
        {
          type: "definitions",
          items: [
            {
              term: "Test configuration",
              description:
                "Executes a provided configuration without creating or updating a monitor. It is compute-only and does not write result history or trigger alert lifecycle.",
            },
            {
              term: "Run now",
              description:
                "Queues an existing monitor for normal execution. The returned result is persisted and can change state and alerts. Group, push and agent monitors never run a check of their own, so Run now refuses them.",
            },
            {
              term: "Results",
              description:
                "Raw chronological check records. List calls accept a limit and optional RFC 3339 `since` timestamp.",
            },
            {
              term: "Analytics",
              description:
                "Summaries, time series, and downtime periods for `1h`, `6h`, `24h`, `7d`, `30d`, `90d`, or `365d`.",
            },
            {
              term: "Delete history",
              description:
                "Removes stored results for a monitor without deleting the monitor definition.",
            },
            {
              term: "Delete monitor",
              description:
                "Soft-deletes the monitor immediately. Scheduler cleanup later purges dependent historical data.",
            },
          ],
        },
        {
          type: "paragraph",
          text:
            "Analytics report uptime, SLA/availability summary fields, downtime duration, average/median/p95/latest latency, series data, downtime periods, source, coverage start, and whether the requested window is partially covered. Long ranges combine rollups with the current raw tail. The summary carries `has_data`: when no checks ran in the window the percentage fields are meaningless zeros and clients must render a no-data state, never 0% or 100%. It also carries `method`: `interval` means `availability_pct` is a time integration over the monitor's state timeline — unknown and paused time leave the denominator and surface as `coverage_pct`, and downtime inside maintenance windows counts as planned rather than unavailability; `sampled` means the window predates the timeline and the legacy success/total rate stands in. Downtime periods are the times the monitor's state was `down`, whatever the range: a failure from one location that leaves the monitor degraded, or a single failed check that never confirms, is not downtime. A group lists the union of its members' periods. Down time inside a maintenance window is still listed, although availability counts it as planned.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Deleting history is irreversible",
          text:
            "History deletion removes the evidence used for charts and long-term analysis. Export or retain external telemetry first if you need it for compliance or post-incident review.",
        },
      ],
    },
    {
      id: "bulk-and-portability",
      title: "Bulk changes, import, and export",
      blocks: [
        {
          type: "list",
          items: [
            "On the monitors list, hover a row (or tab to it) to reveal its checkbox; shift-click selects a range and Esc clears the selection. While anything is selected, a floating action bar offers grouping, moving, bulk alerting, and delete. Selection needs write access.",
            "Bulk alerting changes can update the failure threshold, the recovery threshold, notification mode and channel assignments across selected monitors. Monitors are changed in batches of 100, each all or nothing; the request is checked first (workspace, SIP test-call rule, per-type threshold rules such as the domain monitor floor of 2, channels), so a refusal names the monitor and rule and changes nothing (a type change racing the edit is caught again per batch, and then reports how many monitors earlier batches changed), and an unexpected failure part-way reports how many monitors the earlier batches changed. The edit sets the same values on every monitor, so repeating the request is safe.",
            "Bulk delete soft-deletes selected monitors and schedules cleanup.",
            "Import preview parses and validates without creating monitors. Execution reports a per-row outcome rather than treating every file as all-or-nothing.",
            "JSON, YAML, and CSV formats are accepted, including common wrapper keys and a versioned portable YAML bundle.",
            "Duplicate matching is case-insensitive on the combination of monitor name and type; duplicates are skipped.",
            "Groups are resolved in a second pass by member name, and ambiguous or missing names are reported.",
          ],
        },
        {
          type: "callout",
          tone: "warning",
          title: "Secrets do not round-trip",
          text:
            "Raw portable import accepts every monitor type in the live registry, including Redis, PostgreSQL, MySQL, MongoDB, RabbitMQ, and WebSocket. Exported masked secrets are not usable credentials, so re-enter passwords, connection strings, client keys, secret headers, secret metadata and secret variables after import; verify every preview before execution.",
        },
      ],
    },
    {
      id: "config-history",
      title: "Configuration history and restore",
      intro:
        "Every save of a monitor is recorded as a version you can view, compare and restore from the monitor's **Changes** tab, the [API](/docs/api/#monitor-endpoints) or [MCP](/docs/mcp/#tools).",
      blocks: [
        {
          type: "paragraph",
          text:
            "A version is recorded for every save, whatever it came through: the operator UI, the API, MCP, an import (both mapping paths), a Kubernetes discovery approval, a bulk alerting edit, adding or removing group members or dependencies, a restore, and a [config-as-code apply](#config-as-code) (source `apply`). A save that changes nothing records nothing, and pausing or resuming records nothing. Each version keeps who made it (the user or API key, by its name at the time, or the system), when, the source, and the fields that changed from the previous version. A version is written in the same transaction as the save it describes, so it credits that save and no concurrent one, and a save that fails leaves no version behind. A save whose member list names a monitor that cannot be added (deleted, another workspace's, or nesting the group in itself) is refused as a whole.",
        },
        {
          type: "table",
          columns: ["Recorded in a version", "Not recorded"],
          rows: [
            [
              "Name, the config-as-code key (shown in the history, never restored: a restore never changes which file manages a monitor), type, `config`, interval, timeout, tags, failure threshold, notification mode and custom channels with their delays, member alert roll-up, dependency suppression, locations and quorum, dependencies, and a group's members",
              "Pause state (`enabled`: pausing and resuming show in the state timeline and the audit log), the generated push token and agent ID, current state, results, alerts and maintenance windows",
            ],
          ],
        },
        {
          type: "list",
          items: [
            "A monitor that existed before history did gets a **baseline** on its first recorded change: version 1 is the configuration it had just before, version 2 the change, so even that first change can be compared and undone. Monitors created since start at their creation.",
            "Deleting a location, an alert channel or a monitor changes the monitors that used it (their locations, custom channels, group members or dependencies). Each affected monitor gets a **system** version at that moment, so the change is never credited to whoever saves the monitor next.",
            "Secret values are never stored in a version, in plain text or encrypted. A version holds the masked config (`***` for a set secret) and the names of the secrets that save set, replaced or cleared, so the diff can say a password changed without showing it. This also holds for monitors saved before credential-named headers, metadata and variables were moved into secret fields on every save: a version masks such a credential wherever the stored config still has it, under any key spelling. A version also masks the credentials of the URLs a check dials (an HTTP, WebSocket or Prometheus URL, a synthetic API base or request URL, a synthetic browser start URL or `goto` step URL): the password of a `user:password@` part and the value of a credential-named query parameter such as `?token=` or `?api_key=`. A credential carried in a URL path is not recognized.",
            "What a version does not mask: free text the product does not treat as a credential is stored as written, in versions as in the monitor itself — request bodies, literal values typed into synthetic browser steps (use `{{secret_variables}}` references instead), header and variable values under names that do not look like credentials, and assertion values, URLs written inside any of these included. Keep credentials in the designated secret fields.",
            "Compare a version with the one before it, any other version, or the live monitor. Secret fields read as set, not set, or changed, never as values.",
            "Restore re-applies every non-secret setting of the version through the same validation and save path as an edit (the SIP test-call rule included) and records a new version that names the one restored. Only the settings that differ are written, and the restore is all or nothing: if any part fails, nothing changes and no version is recorded. A version of another monitor type than the monitor has now cannot be restored: its secret fields would otherwise resolve against the current type's secrets.",
            "Restore keeps the secrets stored now and never writes a secret from a version: it never brings back or removes a password, token, connection string, client key, secret header, secret metadata or secret variable, keeps secret keys added since the version, leaves out a credential-named plain header or variable unless the monitor holds that same value now, and keeps a URL's masked credentials only when the stored URL is the same one (otherwise the URL is restored without them). A secret the version had and the monitor no longer holds, such as a removed secret variable a `{{name}}` step still references, stays empty: the restore applies everything else and lists the secrets to enter again in Settings.",
            "A restore is refused, with nothing changed, when the version cannot be valid without such a secret (a version in connection-string mode restored onto a monitor that no longer stores a connection string), or when it conflicts with a secret the monitor holds now (a version using basic auth restored onto a monitor that now authenticates with a secret `Authorization` header). The message names what to enter or clear in Settings before restoring again.",
            "Channels, locations, dependencies and group members the version names that no longer exist are left out and reported, and so are dependencies and members that would now close a cycle. The pause state is left as it is.",
            "Reading history follows monitor read access, so viewers can browse it. Restoring needs write access (and a signed-in tenant admin for a SIP test-call monitor) and is audited as `monitor.restore`.",
          ],
        },
        {
          type: "callout",
          tone: "info",
          title: "Bounds",
          text:
            "Each monitor keeps its newest 100 versions; older ones are pruned as new ones are recorded. History is deleted with the monitor and with its workspace. The one-off [backfill tools](/docs/security/#encryption-at-rest) rewrite stored configs directly and record no version, so the next save's version also shows what they moved; the credential backfill also scrubs existing versions.",
        },
      ],
    },
    {
      id: "config-as-code",
      title: "Config as code (apply)",
      intro:
        "Keep monitors in a file under version control and apply it: `POST /api/v1/monitors/apply/plan` shows what would change, `POST /api/v1/monitors/apply` makes the workspace match. It manages monitors only (with their group members and dependencies), not alert channels, status pages or maintenance windows. There is no apply screen in the UI: it is an API, CI and [MCP](/docs/mcp/#tools) feature.",
      blocks: [
        {
          type: "definitions",
          items: [
            {
              term: "Key",
              description:
                "A monitor is managed when it has a **key**: a name you choose, set on the monitor's settings (Labels & display), with `key` on `POST`/`PATCH /monitors`, or by the file itself. Lowercase letters, digits, `.`, `_` and `-`, starting with a letter or digit, at most 64 characters, unique among the workspace's monitors (a deleted monitor frees its key; `PATCH` with `\"key\": \"\"` removes one). The file names monitors by key, so renaming a monitor in the file keeps its identity, history and alerts. **Treat a key as permanent**: changing it in the file creates a new monitor and, with prune, deletes the old one, whose history, SLA intervals, locations, quorum, custom routing, status-page sections and maintenance targets do not follow. A plan marks a create and a delete with the same name and type as a probable rename (`probable_renames`, and `probable_rename` on both items), and apply refuses it with 409 `probable_rename` unless you send `force: true`. To re-key deliberately, change the key on the monitor first (Settings or `PATCH /monitors/{id}` with `\"key\"`), then in the file: the next plan is then unchanged. Monitors without a key are **unmanaged**: apply never changes or deletes them.",
            },
            {
              term: "The file",
              description:
                "The portable export, version 2: `GET /api/v1/monitors/export?keyed=true` (or the Export dialog's \"Monitors with a key\") writes every keyed monitor with its `key`, name, type, interval, timeout, `enabled`, tags, `config` (secrets as `***`), failure and recovery thresholds, a group's keyed members as `member_keys` and a monitor's keyed upstream dependencies as `depends_on`, both by key. A keyed export names group members by key only. Without `keyed=true` the export holds every monitor (those without a key have none, and group members are also listed by name in `group_members`) and is for importing elsewhere: when no monitor has a key it is written as version 1, which older releases import. The importer reads versions 1 and 2 and does not set keys. Every export masks secrets as configuration history does: secret fields, credentials in plain headers or variables, and the credentials of URLs a check dials (the password of a `user:password@` part, a credential-named query parameter such as `?api_key=`). An apply keeps the stored URL when the file's masked URL matches it; a masked URL that matches nothing (a new monitor, another URL) loses its masked parts and is listed as a secret to re-enter, and an import leaves them out with a preview warning. An apply needs version 2 and a key on every monitor; a field the format does not know is refused, so a misspelling fails instead of being ignored, and a `group_members` list (by name) must name the same monitors as `member_keys`, which is what apply reads.",
            },
            {
              term: "What the file sets",
              description:
                "Everything the format carries, as a whole: a field left out takes its default (no tags, failure threshold 2, recovery threshold 1, `enabled` true, no keyed members or dependencies), except a secret, which is kept. Settings the format does not carry are left as they are on an existing monitor and take their defaults on a new one: notification mode and channels, locations and quorum, member alert roll-up and dependency suppression. Group members and dependencies that are unmanaged monitors are kept too: apply only manages edges between keyed monitors. The server-owned `monitor_ids` of a group and `agent_id` of an agent are not in the file and never change, and the `timeout_seconds` of a group, push or agent monitor, which runs no check, is neither compared nor changed; a monitor's type never changes either (give it a new key to replace it). References name keys of the same file.",
            },
          ],
        },
        {
          type: "table",
          columns: ["Plan action", "Meaning"],
          rows: [
            ["`create`", "The key is not in the workspace: apply creates the monitor with that key."],
            ["`update`", "The monitor exists and differs; `changes` lists each path with before and after values, as the [history diff](#config-history) does, with `member_keys` and `depends_on` by key and `enabled` for the pause state."],
            ["`unchanged`", "The monitor already matches the file: apply does not touch it and records no version."],
            ["`delete`", "A keyed monitor the file leaves out. Listed by every plan; deleted only by an apply with `prune: true`."],
          ],
        },
        {
          type: "list",
          items: [
            "**Validation first.** A plan checks every monitor the way a save would (the type registry, schedule rules such as the SIP test-call interval, domain monitor rules, failure and recovery threshold ranges, the test-call permission, secret conflicts; a threshold out of range is refused, where an import clamps it; `0` reads as not set and takes the default) and what only a file can get wrong: a missing, malformed or repeated key, a reference to a key the file lacks, a change of type, and group or dependency cycles, including cycles that close through the workspace's unmanaged edges. Problems are listed in `errors` with the monitor's index and key, and `valid` is false. Plan answers 200 either way; an apply of an invalid file answers 422 `invalid_document` with the same plan and writes nothing.",
            "**All or nothing.** An apply is one database transaction: it creates, updates, re-links and (with prune) deletes, and either everything commits or nothing does. Two applies to one workspace never interleave: each holds a per-workspace lock for its whole transaction, so the second waits and then plans against the first's result. Each created or changed monitor records one configuration version with source `apply` and the user or API key that applied (a pause or resume alone records none, as everywhere); a delete records none, as any delete. A large file keeps the changed monitors' rows locked until it commits, which delays their check results that long, so a file holds at most 1000 monitors.",
            "**Idempotent.** Applying the same file twice changes nothing the second time and records no version, secrets included: a secret value written in the file that equals the stored one is no change.",
            "**Fingerprint.** Every plan returns a `fingerprint` of the file (secret values masked), the prune scope and the workspace's keyed monitors: an HMAC under a key the server derives from `PROBARA_SECRETS_KEY`, so it reveals nothing about the file and can be logged. Pass it to apply and the apply is refused with 409 `plan_changed`, writing nothing, if any of them changed since: what you reviewed is what runs (a change of a secret value alone is not detected, as the plan shows no values). Without `PROBARA_SECRETS_KEY` the key is random per API process, and rotating the secrets key changes it: a fingerprint then no longer matches after a restart or on another replica, so plan again. Without a fingerprint, apply plans again and applies that.",
            "**Saved meanwhile.** Apply re-plans under its workspace lock, then locks the rows of the monitors it changes and checks they are still as planned. A save that committed in between (a member added to a group in the UI, say) refuses the apply with 409 `apply_conflict`, writing nothing; apply again and it plans against that save.",
            "**One file per workspace, or one prefix per team.** Without a scope, prune covers every keyed monitor of the workspace: a file that holds only some of them deletes the rest. When several teams or repositories manage one workspace, give each a key prefix (`payments.`, `search.`) and send it as `prune_scope`: only keyed monitors whose key starts with it can be deleted, the guard counts only them, and a file with a key outside its scope is refused.",
            "**Prune guard.** `prune: true` deletes the keyed monitors in scope the file leaves out, never an unmanaged one. It is refused with 409 `prune_refused`, writing nothing, when the file lists no monitors at all, or when it would delete more than half of the keyed monitors in scope; both usually mean the wrong file or the wrong workspace. Add `force: true` to go ahead. The plan's `prune` block shows `scope`, `deletes`, `keyed_monitors` (in scope), whether `needs_force`, and `affected`: the monitors outside the file whose settings the prune changes (a group losing a deleted member, a monitor losing a deleted upstream), each recorded as a system version when it runs.",
            "**Secrets.** Per secret field, as on every save: absent or `***` keeps the stored value, so an exported file can be applied again safely; a value replaces it; `\"\"` clears it. Values never appear in a plan, an apply answer, a log or the audit log: a changed secret shows as a `changes` entry with `\"secret\": true` and `***` at most. A plan compares a value written in the file with the stored one only for a caller with write access (as testing with saved credentials requires); for a viewer or read-scope key it reports the field as set by the file, with a note. A new monitor whose file entry masks a secret (`***`) it would need is created paused with a note, as the importers do, and a later apply never resumes a monitor whose entry still masks a secret it lacks: enter the secret, then resume it. Keep real secrets out of the repository: write them into the file in CI from your secret store, or leave them `***` and manage them in the UI.",
            "**Access.** Plan needs read access (viewers and read-scope API keys); apply needs write access, so a write-scope API key is the CI credential. A SIP test-call monitor (each check places a real call) can only be created or changed by a signed-in tenant admin, through apply as everywhere; an unchanged one in the file needs nothing. Both are audited: `monitor.plan` and `monitor.apply`, with the counts and the keys created, updated and deleted, never configuration.",
          ],
        },
        {
          type: "code",
          language: "bash",
          title: "Export, edit, plan, apply",
          code:
            "export PROBARA=\"$PROBARA_API_ORIGIN/api/v1\"\nAUTH='Authorization: Bearer pk_<write-scope key>'\n\n# 1. Export the managed monitors (give monitors a key first).\ncurl -sf -H \"$AUTH\" \"$PROBARA/monitors/export?keyed=true\" -o monitors.yaml\n\n# 2. Edit monitors.yaml, commit it.\n\n# 3. Plan: what would change, nothing written.\njq -Rs '{document: .}' monitors.yaml |\n  curl -sf -H \"$AUTH\" -H 'Content-Type: application/json' --data @- \\\n    \"$PROBARA/monitors/apply/plan\" > plan.json\njq '{valid, summary, errors, prune}' plan.json\n\n# 4. Apply exactly that plan (refused with 409 if anything changed since).\njq -Rs --arg fp \"$(jq -r .fingerprint plan.json)\" \\\n    '{document: ., fingerprint: $fp, prune: true}' monitors.yaml |\n  curl -sf -H \"$AUTH\" -H 'Content-Type: application/json' --data @- \\\n    \"$PROBARA/monitors/apply\" | jq '{applied, pruned, summary}'",
        },
        {
          type: "code",
          language: "yaml",
          title: "monitors.yaml",
          code:
            "kind: monitor_export\nversion: 2\nmonitors:\n  - key: db\n    name: Database\n    type: tcp\n    interval_seconds: 60\n    timeout_seconds: 10\n    enabled: true\n    config: {host: db.internal, port: 5432}\n  - key: api\n    name: Public API\n    type: http\n    interval_seconds: 60\n    timeout_seconds: 10\n    enabled: true\n    tags: [prod]\n    depends_on: [db]\n    config:\n      url: https://api.example.com/health\n      method: GET\n      expected_status: 200\n      basic_auth_username: probe\n      basic_auth_password: \"***\"   # kept as stored\n  - key: prod\n    name: Production\n    type: group\n    interval_seconds: 60\n    timeout_seconds: 0\n    enabled: true\n    member_keys: [api, db]\n    config: {}",
        },
        {
          type: "code",
          language: "yaml",
          title: "CI: plan on every pull request, apply on the main branch",
          code:
            "# GitHub Actions for the payments team's file. PROBARA_API_ORIGIN and PROBARA_API_KEY\n# (write scope) are repository secrets; every key in payments.yaml starts with \"payments.\".\n# EXPECTED_DELETES lists keys the change means to delete (comma-separated), else empty.\non:\n  pull_request: {paths: [payments.yaml]}\n  push: {branches: [main], paths: [payments.yaml]}\njobs:\n  monitors:\n    runs-on: ubuntu-latest\n    env:\n      PROBARA: ${{ secrets.PROBARA_API_ORIGIN }}/api/v1\n      AUTH: \"Authorization: Bearer ${{ secrets.PROBARA_API_KEY }}\"\n      SCOPE: payments.\n      EXPECTED_DELETES: \"\"\n    steps:\n      - uses: actions/checkout@v4\n      - name: Plan\n        run: |\n          jq -Rs --arg scope \"$SCOPE\" '{document: ., prune_scope: $scope}' payments.yaml |\n            curl -sf -H \"$AUTH\" -H 'Content-Type: application/json' --data @- \\\n              \"$PROBARA/monitors/apply/plan\" > plan.json\n          jq '{summary, errors, prune, probable_renames}' plan.json\n          jq -e .valid plan.json > /dev/null\n          # Fail on deletes (and key renames) nobody asked for.\n          jq -e --arg expected \"$EXPECTED_DELETES\" '\n            ([.monitors[] | select(.action == \"delete\") | .key]\n              - ($expected | split(\",\") | map(select(. != \"\")))) == [] and\n            (.probable_renames | length) == 0' plan.json > /dev/null\n      - name: Apply\n        if: github.ref == 'refs/heads/main'\n        run: |\n          jq -Rs --arg fp \"$(jq -r .fingerprint plan.json)\" --arg scope \"$SCOPE\" \\\n              '{document: ., fingerprint: $fp, prune: true, prune_scope: $scope}' payments.yaml |\n            curl -sf -H \"$AUTH\" -H 'Content-Type: application/json' --data @- \\\n              \"$PROBARA/monitors/apply\"",
        },
        {
          type: "callout",
          tone: "info",
          title: "Limits",
          text:
            "Monitors only: alert channels, status pages and maintenance windows are not managed. Notification routing, locations and quorum, member alert roll-up and dependency suppression are not in the file and are left as they are. At most 1000 monitors and 10 MB per request. A deleted monitor records no version (its history goes with it). There is no CLI or Terraform provider: the API, `curl` and MCP are the clients. Changing a key in the file replaces the monitor (see Key above). A credential in a URL path is not recognized as one, in an export as in configuration history.",
        },
      ],
    },
  ],
};
