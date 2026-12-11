// The dependency map's live overlay, as pure functions: which refreshes need
// a new layout, which monitors are root causes and what they impact, the
// dependency paths between them, the tag filter's scope, and the wording of
// node markers. The React Flow layout (components/dependencies/graphModel.ts)
// and the components only consume these.
//
// Nothing here decides suppression: whether an alert is silenced, and how
// many alerts a root cause silences, come from the API, which computes them
// with the shared/alertrouting fragments the alerter dispatches on.

import { matchesAnyTag, parseMonitorListParams } from './monitor-list';
import { getEffectiveMonitorStatus } from './monitor-utils';
import type {
  DependencyGraph,
  DependencyGraphAlert,
  DependencyGraphEdge,
  DependencyGraphNode,
  DependencyGraphSuppression,
} from './types';

/** Poll period of the map; alert-stream events refresh it sooner. */
export const DEPENDENCY_MAP_REFRESH_MS = 30_000;

type GraphShape = { nodes: readonly { id: string }[]; edges: readonly DependencyGraphEdge[] };

/** The edge id the canvas uses: `from` depends on `to`. */
export function dependencyEdgeId(from: string, to: string): string {
  return `${from}->${to}`;
}

// ── Structure vs live state ──────────────────────────────────────────────

/**
 * The node and edge sets, order-independent. Two responses with the same key
 * lay out identically, whatever their states, alerts or names say.
 */
export function graphStructureKey(graph: GraphShape): string {
  const nodes = graph.nodes.map((n) => n.id).sort();
  const edges = graph.edges.map((e) => dependencyEdgeId(e.from, e.to)).sort();
  return `${nodes.join(',')}|${edges.join(',')}`;
}

/**
 * What a fresh response does to the canvas. `relayout` replaces the structure
 * the layout is built from; `live-only` keeps it (and with it the viewport,
 * positions, focus, folds and any edge being edited) and only updates what
 * the nodes show. A structural change waits while an edge edit is in
 * progress or was made after the request left: the next refresh brings it.
 */
export type GraphRefreshPlan = 'relayout' | 'live-only';

export function planGraphRefresh(
  current: GraphShape | null,
  next: GraphShape,
  options: { editing: boolean }
): GraphRefreshPlan {
  if (!current) return 'relayout';
  if (options.editing) return 'live-only';
  return graphStructureKey(current) === graphStructureKey(next) ? 'live-only' : 'relayout';
}

/**
 * Orders overlapping loads (a manual refresh can run beside a background
 * one): stamp each request when it starts, and apply a response only when no
 * later-started request has been applied already, so an older graph never
 * overwrites a newer one.
 */
export function createResponseSequencer() {
  let started = 0;
  let applied = 0;
  return {
    /** Stamp a request as it leaves. */
    start(): number {
      started += 1;
      return started;
    },
    /** True (and recorded) when the response to request `seq` may be applied. */
    accept(seq: number): boolean {
      if (seq <= applied) return false;
      applied = seq;
      return true;
    },
  };
}

function sameNode(a: DependencyGraphNode, b: DependencyGraphNode): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

/**
 * The latest node data by id, reusing the previous object for every node
 * that did not change (and the previous map when none did), so memoised
 * nodes re-render only when their own data moved.
 */
export function mergeLiveNodes(
  prev: ReadonlyMap<string, DependencyGraphNode>,
  next: readonly DependencyGraphNode[]
): ReadonlyMap<string, DependencyGraphNode> {
  let changed = prev.size !== next.length;
  const out = new Map<string, DependencyGraphNode>();
  for (const node of next) {
    const old = prev.get(node.id);
    if (old && sameNode(old, node)) {
      out.set(node.id, old);
    } else {
      out.set(node.id, node);
      changed = true;
    }
  }
  return changed ? out : prev;
}

// ── Root causes and impact ───────────────────────────────────────────────

export interface DependencyIncident {
  rootId: string;
  rootName: string;
  /** The root cause's node, when it is on the map. */
  root?: DependencyGraphNode;
  /** Monitors whose open alert names this root cause, by name. */
  impactedIds: string[];
  /** Of those, how many it silences (the API's impacted_count). */
  silencedCount: number;
  /** When the root cause went down, as its alerts recorded it. */
  downSince?: string;
}

function earlier(a: string | undefined, b: string | undefined): string | undefined {
  if (!a) return b;
  if (!b) return a;
  return Date.parse(a) <= Date.parse(b) ? a : b;
}

/**
 * Current root causes: every monitor that an open alert names as its root
 * cause, with the monitors that name it. Most impact first, then longest
 * down, then name.
 */
export function deriveIncidents(nodes: Iterable<DependencyGraphNode>): DependencyIncident[] {
  const byId = new Map<string, DependencyGraphNode>();
  const groups = new Map<string, { name?: string; impacted: DependencyGraphNode[]; downSince?: string }>();
  for (const node of nodes) {
    byId.set(node.id, node);
    const rootId = node.alert?.root_cause_monitor_id;
    if (!rootId || rootId === node.id) continue;
    let group = groups.get(rootId);
    if (!group) {
      group = { impacted: [] };
      groups.set(rootId, group);
    }
    group.impacted.push(node);
    group.name ??= node.alert?.root_cause_monitor_name;
    group.downSince = earlier(group.downSince, node.alert?.root_cause_down_since);
  }

  const incidents: DependencyIncident[] = [];
  for (const [rootId, group] of groups) {
    const root = byId.get(rootId);
    const impacted = group.impacted.sort((a, b) => a.name.localeCompare(b.name));
    incidents.push({
      rootId,
      rootName: root?.name ?? group.name ?? 'Unknown monitor',
      root,
      impactedIds: impacted.map((n) => n.id),
      // The server's count when the root cause is a node; otherwise (its
      // edges were removed since the annotation) the impacted alerts the
      // server reports silenced by a dependency.
      silencedCount: root
        ? (root.impacted_count ?? 0)
        : impacted.filter((n) => n.alert?.suppression_reason === 'dependency').length,
      downSince:
        group.downSince ?? (root?.current_state === 'down' ? root.last_state_change_at : undefined),
    });
  }
  incidents.sort((a, b) => {
    const size = b.impactedIds.length - a.impactedIds.length;
    if (size !== 0) return size;
    const since = (a.downSince ? Date.parse(a.downSince) : Infinity) - (b.downSince ? Date.parse(b.downSince) : Infinity);
    if (since !== 0 && !Number.isNaN(since)) return since;
    return a.rootName.localeCompare(b.rootName);
  });
  return incidents;
}

export interface DependencyLinks {
  /** id -> monitors it depends on (upstream) */
  dependenciesOf: ReadonlyMap<string, readonly string[]>;
  /** id -> monitors that depend on it (downstream) */
  dependentsOf: ReadonlyMap<string, readonly string[]>;
}

export interface ImpactPath {
  /** The root cause, every impacted monitor, and every monitor between them. */
  nodes: Set<string>;
  /** Edges (dependencyEdgeId) on a dependency path from an impacted monitor up to the root cause. */
  edges: Set<string>;
}

function reach(start: Iterable<string>, next: ReadonlyMap<string, readonly string[]>): Set<string> {
  const seen = new Set<string>();
  const queue: string[] = [];
  for (const id of start) {
    if (!seen.has(id)) {
      seen.add(id);
      queue.push(id);
    }
  }
  // A visited set, so a cycle (which the API refuses to store) cannot loop.
  for (let i = 0; i < queue.length; i++) {
    for (const n of next.get(queue[i]) ?? []) {
      if (!seen.has(n)) {
        seen.add(n);
        queue.push(n);
      }
    }
  }
  return seen;
}

/**
 * The dependency paths from the impacted monitors up to their root cause: a
 * monitor is on a path when it is upstream of (or is) an impacted monitor and
 * the root cause is upstream of (or is) it, and an edge is on a path when both
 * its ends are. Impacted monitors the current edges no longer connect (an
 * annotation not yet re-evaluated) are kept as nodes without a path.
 */
export function impactPath(links: DependencyLinks, rootId: string, impactedIds: readonly string[]): ImpactPath {
  const fromImpacted = reach(impactedIds, links.dependenciesOf);
  const toRoot = reach([rootId], links.dependentsOf);
  const nodes = new Set<string>([rootId, ...impactedIds]);
  const onPath = new Set<string>();
  for (const id of fromImpacted) {
    if (toRoot.has(id)) onPath.add(id);
  }
  const edges = new Set<string>();
  for (const from of onPath) {
    nodes.add(from);
    for (const to of links.dependenciesOf.get(from) ?? []) {
      if (onPath.has(to)) edges.add(dependencyEdgeId(from, to));
    }
  }
  return { nodes, edges };
}

/** A stable key for a set of ids, so memoised consumers change only when its content does. */
export function idSetKey(ids: Iterable<string> | null | undefined): string {
  return ids ? [...ids].sort().join(',') : '';
}

// ── Tag filter ───────────────────────────────────────────────────────────

export interface TagScope {
  /** Monitors carrying ANY selected tag (the monitors list's rule). */
  matched: Set<string>;
  /** Matched monitors plus their direct upstream and downstream monitors. */
  scope: Set<string>;
}

/** What the tag filter keeps on the map, or null with no tag selected. */
export function tagScope(
  graph: { nodes: readonly Pick<DependencyGraphNode, 'id' | 'tags'>[]; edges: readonly DependencyGraphEdge[] },
  selected: ReadonlySet<string>
): TagScope | null {
  if (selected.size === 0) return null;
  const matched = new Set(graph.nodes.filter((n) => matchesAnyTag(n.tags, selected)).map((n) => n.id));
  const scope = new Set(matched);
  for (const e of graph.edges) {
    if (matched.has(e.from)) scope.add(e.to);
    if (matched.has(e.to)) scope.add(e.from);
  }
  return { matched, scope };
}

/** The part of a graph whose nodes are in `ids` (edges need both ends). */
export function restrictGraph(graph: DependencyGraph, ids: ReadonlySet<string>): DependencyGraph {
  return {
    ...graph,
    nodes: graph.nodes.filter((n) => ids.has(n.id)),
    edges: graph.edges.filter((e) => ids.has(e.from) && ids.has(e.to)),
  };
}

/** Every tag a map node carries plus the selected ones, sorted. */
export function dependencyMapTags(nodes: Iterable<Pick<DependencyGraphNode, 'tags'>>, selected: Iterable<string>): string[] {
  const tags = new Set<string>(selected);
  for (const n of nodes) for (const t of n.tags ?? []) tags.add(t);
  return [...tags].sort((a, b) => a.localeCompare(b));
}

/** `?tag=` (repeatable or comma-separated), parsed exactly as /monitors does. */
export function parseDependencyMapTags(search: string): string[] {
  return parseMonitorListParams(search).tags;
}

/** Writes the selected tags as repeatable `?tag=`, keeping other parameters. No leading `?`. */
export function formatDependencyMapTags(tags: readonly string[], search = ''): string {
  const next = new URLSearchParams(search);
  next.delete('tag');
  tags.forEach((tag) => next.append('tag', tag));
  return next.toString();
}

// ── Per-node overlay and wording ─────────────────────────────────────────

/** What a node shows beyond its own data. Flat, so equality is cheap. */
export interface NodeOverlay {
  /** Named as root cause by this many open alerts (0 = not a root cause). */
  impactedCount: number;
  /** Of those, how many it silences. */
  silencedCount: number;
  /** The root cause this monitor's open alert names, by name. */
  impactedBy: string | null;
  /** On the map only as a neighbour of a tag-filter match. */
  context: boolean;
}

export const NO_OVERLAY: NodeOverlay = Object.freeze({
  impactedCount: 0,
  silencedCount: 0,
  impactedBy: null,
  context: false,
});

export function sameOverlay(a: NodeOverlay, b: NodeOverlay): boolean {
  return (
    a.impactedCount === b.impactedCount &&
    a.silencedCount === b.silencedCount &&
    a.impactedBy === b.impactedBy &&
    a.context === b.context
  );
}

/** Overlays for the nodes that need one; everything else is NO_OVERLAY. */
export function nodeOverlays(incidents: readonly DependencyIncident[], scope: TagScope | null): Map<string, NodeOverlay> {
  const out = new Map<string, NodeOverlay>();
  const get = (id: string) => out.get(id) ?? { ...NO_OVERLAY };
  for (const incident of incidents) {
    out.set(incident.rootId, {
      ...get(incident.rootId),
      impactedCount: incident.impactedIds.length,
      silencedCount: incident.silencedCount,
    });
    for (const id of incident.impactedIds) {
      out.set(id, { ...get(id), impactedBy: incident.rootName });
    }
  }
  if (scope) {
    for (const id of scope.scope) {
      if (!scope.matched.has(id)) out.set(id, { ...get(id), context: true });
    }
  }
  return out;
}

/**
 * Paused or maintenance, with the monitors list's precedence
 * (getEffectiveMonitorStatus): paused wins. Null for a running monitor.
 */
export function nodeOperatorState(node: DependencyGraphNode): 'paused' | 'maintenance' | null {
  const status = getEffectiveMonitorStatus(
    {
      enabled: node.enabled !== false,
      in_maintenance: Boolean(node.in_maintenance),
      current_state: node.current_state,
      location_ids: undefined,
      consecutive_successes: 0,
    },
    []
  );
  return status === 'paused' || status === 'maintenance' ? status : null;
}

/** Why a silenced alert is silent, or null when it pages. */
export function silencedLabel(alert: DependencyGraphAlert | undefined): string | null {
  if (!alert?.suppressed) return null;
  if (alert.suppression_reason === 'location_offline') return 'Silenced: location offline';
  if (alert.root_cause_monitor_id) {
    return `Silenced: depends on ${alert.root_cause_monitor_name ?? 'a monitor that is down'}`;
  }
  // Suppressed without a root cause: the cause recovered inside the grace period.
  return 'Silenced: its root cause just recovered (grace period)';
}

/** The node's own suppression setting, and what it resolves to. */
export function suppressionSettingLabel(
  node: Pick<DependencyGraphNode, 'dependency_suppression' | 'dependency_suppression_effective'>,
  workspace: DependencyGraphSuppression | null | undefined
): string {
  switch (node.dependency_suppression) {
    case 'on':
      return 'Dependency suppression: on';
    case 'off':
      return 'Dependency suppression: off (always pages)';
    default: {
      const effective = node.dependency_suppression_effective ?? workspace?.enabled;
      return effective === undefined
        ? 'Dependency suppression: workspace default'
        : `Dependency suppression: workspace default (${effective ? 'on' : 'off'})`;
    }
  }
}
