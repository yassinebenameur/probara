import type { DocPage } from "../types";

export const DEPENDENCIES_PAGE: DocPage = {
  slug: "dependencies",
  group: "Use Probara",
  title: "Dependencies and analytics",
  description:
    "Model upstream relationships, interpret root-cause annotations, and use dashboards and rollups.",
  eyebrow: "Diagnosis",
  readingTime: "24 min read",
  keywords: [
    "dependency graph",
    "dependency map",
    "root cause",
    "impact path",
    "dashboard",
    "analytics",
    "retention",
  ],
  sections: [
    {
      id: "dependency-model",
      title: "Dependency model",
      blocks: [
        {
          type: "paragraph",
          text:
            "A dependency edge means a downstream monitor relies on an upstream monitor. In storage and API operations, `monitor_id` is downstream and `depends_on_id` is upstream.",
        },
        {
          type: "code",
          language: "text",
          title: "Direction",
          code:
            "Checkout API (downstream) ──depends on──► PostgreSQL (upstream)\n\nGraph edge response:\n{ \"from\": \"<checkout-id>\", \"to\": \"<postgres-id>\" }",
        },
        {
          type: "callout",
          tone: "warning",
          title: "The arrow describes reliance, not data flow",
          text:
            "Read `A → B` as “A depends on B.” If B is down, A may fail as a consequence and receive B as root-cause context.",
        },
      ],
    },
    {
      id: "validation",
      title: "Dependency validation",
      blocks: [
        {
          type: "list",
          items: [
            "Both monitors must be live resources in the authenticated tenant.",
            "A monitor cannot depend on itself.",
            "Any direct or transitive cycle is rejected with HTTP `409` and the `dependency_cycle` error code.",
            "Adding an existing edge is deduplicated instead of creating parallel edges.",
            "Removing a nonexistent edge is idempotent.",
          ],
        },
        {
          type: "code",
          language: "text",
          title: "Rejected cycle",
          code:
            "A depends on B\nB depends on C\nC depends on A   ← rejected",
        },
        {
          type: "paragraph",
          text:
            "The dependency graph response (`GET /api/v1/monitors/dependency-graph`) contains only monitors that participate in at least one edge; an unconnected monitor is absent rather than returned as an isolated node. Each node carries its ID, name, type, current state and last state change, plus `enabled` (false while paused), `in_maintenance` and `maintenance_until` (the same maintenance coverage the monitors list reports), `tags`, its own `dependency_suppression` setting and `dependency_suppression_effective` (whether suppression applies once `inherit` resolves), `impacted_count` (how many open alerts it silences as their root cause, the alert's `impacted_count`), and `alert` when it has an open availability alert: `id`, `status`, `triggered_at`, `suppressed` with `suppression_reason`, and the root cause it names (`root_cause_monitor_id`, `root_cause_monitor_name`, `root_cause_down_since`). The response also carries the workspace policy as `dependency_suppression` (`enabled`, `grace_seconds`). Suppression and impact values are computed by the same rules the alerter dispatches on, so the graph, the alert list and the notifications agree.",
        },
      ],
    },
    {
      id: "root-cause",
      title: "Root-cause annotation",
      blocks: [
        {
          type: "paragraph",
          text:
            "When an [availability alert](/docs/alerting/#availability) opens or is reevaluated, Probara traverses upstream dependencies and selects the deepest currently down candidate. When candidates are at the same depth, the one that became down first wins.",
        },
        {
          type: "code",
          language: "text",
          title: "Example",
          code:
            "Public API (down)\n└── Checkout service (down)\n    └── Primary database (down)\n\nAnnotated root cause: Primary database",
        },
        {
          type: "paragraph",
          text:
            "The annotation is updated as states change and cleared when no down upstream candidate remains. It is evidence for prioritization, not proof of causality.",
        },
        {
          type: "callout",
          tone: "info",
          title: "Annotation is always on; suppression is opt-in",
          text:
            "Every downstream availability alert is annotated. Whether the annotation also withholds the downstream's notifications — paging the root cause only, with an \"also affecting\" list on its notification and a grace period after the upstream recovers — is the workspace `dependency_suppression_enabled` setting, overridable per monitor. See [dependency-aware alerting](/docs/alerting/#dependencies). Use [monitor-group alert rollup](/docs/alerting/#group-rollup) when the intended behavior is one alert for a member set rather than one per root cause.",
        },
      ],
    },
    {
      id: "dependency-map",
      title: "Reading the dependency map",
      blocks: [
        {
          type: "paragraph",
          text:
            "The **Dependencies** page draws the graph with each monitor's state, and links coloured by the state of the monitor they point at. Above 30 services it opens focused on the most interesting one; the service list on the left focuses any other, and a focused view reveals one hop around it, folding large fans into an expandable group.",
        },
        {
          type: "definitions",
          items: [
            {
              term: "Root cause",
              description:
                "A monitor that at least one open availability alert names as its root cause. Its card has a red ring and a **Root cause · N impacted** badge, where N counts the open alerts that name it; the badge's tooltip says how many of them it silences.",
            },
            {
              term: "Impacted",
              description:
                "A monitor whose open alert names a root cause. Its tooltip names the root cause and says whether the alert still pages.",
            },
            {
              term: "Silenced",
              description:
                "A muted bell on a monitor whose open alert sends no notification: \"Silenced: depends on <root cause>\", \"Silenced: location offline\", or, just after a root cause recovers, the grace period. The tooltip also shows the monitor's own suppression setting (on, off, or the workspace default and what it currently is). When suppression is off for the workspace, the page says so once instead of on every monitor.",
            },
            {
              term: "Maintenance and paused",
              description:
                "Maintenance shows a wrench badge with the window's end in its tooltip. A paused monitor is dimmed and labelled **Paused**. Paused wins when both apply, as on the monitors list.",
            },
          ],
        },
        {
          type: "paragraph",
          text:
            "**Active incidents**, above the map, lists the current root causes with how long they have been down, how many monitors they impact and how many of those they silence. Selecting one focuses the map on that root cause, keeps every monitor on a dependency path from an impacted monitor up to it on the canvas, thickens the links on those paths and dims everything else; select it again, or leave focus, to let go. A root cause whose edges were removed since its alerts were annotated is listed as not on the map, and selecting it highlights only the impacted monitors. The entries are buttons, reachable with Tab and selected with Enter or Space.",
        },
        {
          type: "paragraph",
          text:
            "The map refreshes itself every 30 seconds while the tab is visible, sooner when an alert opens, changes or resolves, and once when you return to the tab; the header shows when it was last updated and has a refresh button. A refresh that only changes states, alerts or markers updates the cards in place: the view, positions you dragged, focus, unfolded groups, a selected incident and a link you are drawing or have selected stay as they are. The map is laid out again, without moving the view, only when links or monitors were added or removed elsewhere, when a tag change moves monitors into or out of the tag filter, or when a selected incident's path reaches a monitor not yet on the canvas; a link structure change waits for the next refresh while you are drawing, saving or have selected a link.",
        },
        {
          type: "paragraph",
          text:
            "The **Tags** filter in the header keeps monitors carrying any selected tag, the same rule as the monitors list, plus their direct dependencies and dependents for context (drawn faded); the service list follows it. Tags are read on every refresh, so a monitor tagged after the page opened joins the filter at the next one. The selected tags are written to the address as repeatable `?tag=` parameters, so a filtered map can be linked. A selected incident's path stays on the map whatever the filter.",
        },
      ],
    },
    {
      id: "suggestions",
      title: "AI-assisted dependency suggestions",
      blocks: [
        {
          type: "paragraph",
          text:
            "With [workspace local AI](/docs/administration/#ai-settings) enabled, candidate pairs come from co-firing alerts, shared service tags and groups, naming tokens, and shared name prefixes. The alert lookback is 30 days, with co-firing measured in fixed 10-minute buckets. An evidence guard gives each pair at most one basis, and only pairs with a basis are sent to the model: **Alert timing** (at least three co-firing windows, always in the same order, with at most three monitors alerting in those windows, corroborated by a tag or group held by at most 10 monitors or a two-token name prefix), **Same target** (a monitor whose name extends another's, such as `checkout` and `checkout slow` but not `node` and `node-2`, failing after its base at least twice), and **Structure** (a service and a backing resource monitor — MongoDB, MySQL, PostgreSQL, Redis, RabbitMQ, Prometheus or agent — sharing a tag held by at most 10 monitors or a two-token name prefix, with no alert correlation required). A backing resource is never proposed as depending on the service that uses it: when alert timing points that way, the pair is treated as Structure or not proposed. Same-role peers (same type and either the same tags or names that differ only by a trailing number, such as `web-01` and `web-02`), tags held by more than 10 monitors of the workspace, name prefixes shared by more than 10 monitors, simultaneous pile-ups, conflicting directions and known common upstreams abstain. A proposal also needs the model to pick the guard's direction at or above a calibrated score threshold. Correlation alone does not prove a dependency.",
        },
        {
          type: "table",
          columns: ["Bound", "Current limit"],
          rows: [
            ["Monitors considered", "Up to 250"],
            ["Co-firing pairs collected", "Up to 50 (one-direction pairs with at most 3 monitors alerting per window first)"],
            ["Candidate pairs sent for analysis", "Up to 50 that pass the evidence guard (timing, then same target, then structure)"],
            ["Minimum observed co-firings", "2 (3 for an alert-timing suggestion)"],
            ["Rare tag or group", "Held by 1 to 10 monitors"],
            ["Historical window", "30 days"],
          ],
        },
        {
          type: "paragraph",
          text:
            "Each suggestion shows its basis (Alert timing, Same target or Structure) and an explanation built from the measured evidence, plus calibrated score, model identity, evidence references and abstained-pair context; pairs the guard rejects count as abstained without reaching the model. Structure suggestions are always low confidence. When a monitor would still be suggested against both a resource and a variant of it (`orders-db` and `orders-db replica lag`) after existing and cycle-producing edges are removed, only the suggestion to the base is kept. Duplicate, existing, self and cycle-producing proposals are rejected, including paths through monitors outside the candidate set. The endpoint is compute-only: it does not write an edge until an operator explicitly accepts and creates it. The **Suggest with AI** button is disabled while local AI is off for the workspace or installation, or the local service is unavailable (see [Settings → AI](/docs/administration/#ai-settings)); the page rechecks every 30 seconds and when you return to the tab, and re-enables the button once local AI is ready. The endpoint itself answers 503 while local AI is off, or busy or restarting (with `Retry-After`).",
        },
        {
          type: "paragraph",
          text:
            "Each operator decision on a suggestion is recorded as a training label for the local model. **Accept and add dependency** saves the edge first, then records a confirmed label; if the edge cannot be saved, nothing is recorded. **Dismiss** records a rejection as not a dependency, and the row menu offers the reasons wrong direction, shared upstream explains both, and not enough evidence. The server recomputes the pair's evidence when the label is saved, so it is what the advisor would send at that moment rather than anything from the browser; a pair that is no longer a candidate cannot be labelled. Viewers cannot accept or dismiss. See [AI label endpoints](/docs/api/#ai-labels).",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Correlation is not topology",
          text:
            "Services can fail together because of a shared unmodeled dependency, deployment, or network partition. Review suggested direction with service owners and rely on cycle validation before saving.",
        },
      ],
    },
    {
      id: "dashboard-overview",
      title: "Dashboard overview",
      blocks: [
        {
          type: "paragraph",
          text:
            "The overview combines monitor and alert totals, state distribution, historical trend, 24-hour activity, platform operational health, problem monitors, recent failures, recent alerts, and available tags for the authenticated tenant.",
        },
        {
          type: "table",
          columns: ["Query variable", "Behavior"],
          rows: [
            [
              "`range`",
              "`1h`, `24h`, `7d`, `30d`, `90d`, or `365d`; defaults to `24h`",
            ],
            [
              "`tag`",
              "Repeatable tag filter that narrows the tenant dashboard to monitors carrying any of the given tags, the same rule as the monitors list's tag filter",
            ],
            [
              "`failures_limit`",
              "Recent failure count, constrained to a maximum of 50",
            ],
            [
              "`alerts_limit`",
              "Recent alert count, constrained to a maximum of 50",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Problem-monitor, recent-failure, recent-alert, and summary endpoints are also available independently so clients can refresh a focused panel without reloading the complete overview.",
        },
      ],
    },
    {
      id: "service-summary",
      title: "Service summary and groups",
      blocks: [
        {
          type: "paragraph",
          text:
            "Tenant settings define a curated ordered list of dashboard group tags. The summary uses those tags to build service rows and adds an ungrouped bucket for monitors that do not match. Each row includes member state, uptime/attention signals, and a worst-state summary.",
        },
        {
          type: "paragraph",
          text:
            "The group-sparkline endpoint returns the historical series for one dashboard group, allowing a client to defer the more expensive time-series request until the group is visible or expanded.",
        },
        {
          type: "callout",
          tone: "info",
          title: "Dashboard groups are tag-driven views",
          text:
            "They are not `group` monitor resources, notification rollups, or dependency nodes. Changing curated tags affects presentation but does not alter monitor execution or alerts.",
        },
      ],
    },
    {
      id: "monitor-analytics",
      title: "Per-monitor analytics",
      blocks: [
        {
          type: "table",
          columns: ["Response area", "Included data"],
          rows: [
            [
              "Summary",
              "Uptime/SLA fields, downtime duration, check counts, and latest state",
            ],
            [
              "Latency",
              "Average, median, p95, and latest latency where the monitor produces latency",
            ],
            ["Series", "Time-bucketed status and performance data"],
            ["Downtime periods", "Detected periods of unavailable state"],
            [
              "Coverage",
              "Data source, coverage start, and `is_partial` when retention does not cover the entire request",
            ],
          ],
        },
        {
          type: "paragraph",
          text:
            "Allowed ranges are `1h`, `6h`, `24h`, `7d`, `30d`, `90d`, and `365d`, with `24h` as the default. Not every monitor type emits every metric, so consumers should handle absent latency or TLS values rather than displaying zero.",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Unknown is not automatically downtime",
          text:
            "Use the returned summary and coverage metadata rather than deriving uptime by treating every non-up presentation state as a failed sample. Missing, platform-source, and partially retained data have separate semantics.",
        },
      ],
    },
    {
      id: "rollups",
      title: "Rollups and data coverage",
      blocks: [
        {
          type: "paragraph",
          text:
            "The scheduler builds hourly and daily rollups behind a high-water cursor. Long-range analytics combine completed rollups with a raw-result tail so recent checks appear before the next aggregation interval completes.",
        },
        {
          type: "definitions",
          items: [
            {
              term: "Raw source",
              description:
                "Fine-grained recent check results, suitable for short ranges and detailed failure inspection.",
            },
            {
              term: "Rollup source",
              description:
                "Aggregated hourly or daily buckets used for efficient longer-range queries.",
            },
            {
              term: "Partial coverage",
              description:
                "The requested range begins before the oldest retained usable result or rollup.",
            },
          ],
        },
        {
          type: "paragraph",
          text:
            "Results marked with `result_source=platform` are excluded from standard monitor analytics. This applies to expired-job results; generated [stale-agent/push state](/docs/agents/#freshness) records are written with `result_source=monitor` and are counted like ordinary results.",
        },
      ],
    },
    {
      id: "retention",
      title: "Retention",
      blocks: [
        {
          type: "paragraph",
          text:
            "Tenant telemetry retention is `0` for unlimited retention or a value from 30 through 3,650 days, and governs mesh history. Raw check results are kept 30 days for every tenant; longer ranges are answered from hourly and daily rollups, kept 400 days. See the scheduler's [retention tasks](/docs/operations/#retention).",
        },
        {
          type: "callout",
          tone: "warning",
          title: "Lower retention changes historical answers",
          text:
            "After pruning, a longer requested range can still be syntactically valid but return partial coverage. Export required evidence before shortening retention, and show `is_partial` in external reporting.",
        },
      ],
    },
    {
      id: "diagnostic-workflow",
      title: "Diagnostic workflow",
      blocks: [
        {
          type: "list",
          ordered: true,
          items: [
            "Start with the problem-monitor and recent-alert views to determine current impact.",
            "Open the dependency map, select the incident in **Active incidents**, and validate whether the annotated upstream monitor is genuinely causal.",
            "Compare raw recent failures across locations; a degraded regional result can precede a quorum-confirmed outage.",
            "Inspect per-monitor latency, downtime periods, and coverage metadata.",
            "Check maintenance and deployment history before concluding that correlated alerts share a dependency.",
            "Attach relevant alerts and monitors to an [incident](/docs/alerting/#incidents), preserving hypotheses as internal notes.",
          ],
        },
      ],
    },
  ],
};
