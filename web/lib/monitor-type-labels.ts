import { isSipCall } from './sip-config';

// Display names for monitor types: the one source for every operator-UI type
// label (picker, list, detail, import, incidents). This is a display mirror
// of the registry (api/internal/validation/registry.go), listed in
// CLAUDE.md's "Adding a monitor type" checklist; unknown types fall back to
// the raw id.
//
//   label  sentence-case name, used everywhere text names the type
//   badge  ≤5-char tag for the fixed-width TypeBadge (components/ui/TypeBadge.tsx),
//          close to the status-page badges in status-page/internal/statuspage/render.go
//          but naming each database rather than a generic "DB"
export const TYPE_LABELS: Record<string, { label: string; badge: string }> = {
  http: { label: 'HTTP', badge: 'HTTP' },
  ping: { label: 'Ping', badge: 'PING' },
  dns: { label: 'DNS', badge: 'DNS' },
  grpc: { label: 'gRPC', badge: 'gRPC' },
  tcp: { label: 'TCP', badge: 'TCP' },
  agent: { label: 'Agent', badge: 'AGENT' },
  group: { label: 'Group', badge: 'GROUP' },
  push: { label: 'Push', badge: 'PUSH' },
  sip: { label: 'SIP', badge: 'SIP' },
  synthetic_api: { label: 'Synthetic API', badge: 'API' },
  synthetic_browser: { label: 'Synthetic browser', badge: 'E2E' },
  redis: { label: 'Redis', badge: 'REDIS' },
  postgres: { label: 'PostgreSQL', badge: 'PG' },
  mongodb: { label: 'MongoDB', badge: 'MONGO' },
  rabbitmq: { label: 'RabbitMQ', badge: 'AMQP' },
  mysql: { label: 'MySQL', badge: 'MYSQL' },
  websocket: { label: 'WebSocket', badge: 'WS' },
  prometheus: { label: 'Prometheus', badge: 'PROM' },
  domain: { label: 'Domain expiry', badge: 'DOMN' },
  udp: { label: 'UDP', badge: 'UDP' },
  ntp: { label: 'NTP', badge: 'NTP' },
  smtp: { label: 'SMTP', badge: 'SMTP' },
  imap: { label: 'IMAP', badge: 'IMAP' },
  pop3: { label: 'POP3', badge: 'POP3' },
  ssh: { label: 'SSH', badge: 'SSH' },
  mssql: { label: 'SQL Server', badge: 'MSSQL' },
};

/**
 * Display name for a monitor type. `short` is kept for older call sites and
 * now returns the same label: one name per type everywhere. Use
 * `monitorTypeBadge` (or the TypeBadge component) for a width-bound tag.
 */
export function monitorTypeLabel(type: string): string {
  return TYPE_LABELS[type]?.label ?? type.replace(/_/g, ' ');
}

/** ≤5-char uppercase tag for the TypeBadge. */
export function monitorTypeBadge(type: string): string {
  return TYPE_LABELS[type]?.badge ?? type.slice(0, 5).toUpperCase();
}

/**
 * Variants of a type that must look different in operator lists: a SIP
 * monitor that places real, possibly billed, calls (method invite) next to
 * the free OPTIONS/REGISTER probes. Status pages keep the plain type.
 */
export const TYPE_VARIANT_LABELS = {
  sip_call: { label: 'SIP call', badge: 'CALL' },
} as const;

/**
 * Label and badge for a monitor, config included: `SIP call`/`CALL` for a
 * SIP test call (isSipCall), the type's own otherwise. Use it (or TypeBadge
 * with `config`) wherever the monitor's config is at hand.
 */
export function monitorTypeDisplay(monitor: { type: string; config?: unknown }): { label: string; badge: string } {
  if (isSipCall(monitor.type, monitor.config)) return TYPE_VARIANT_LABELS.sip_call;
  return { label: monitorTypeLabel(monitor.type), badge: monitorTypeBadge(monitor.type) };
}
