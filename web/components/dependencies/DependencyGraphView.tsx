'use client';

import Link from 'next/link';
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { ReactFlowProvider } from '@xyflow/react';
import { PanelLeft, Workflow } from 'lucide-react';
import { DependencyGraphNode } from '@/lib/types';
import { useToast } from '@/components/ui/ToastProvider';
import Button from '@/components/ui/Button';
import Callout from '@/components/ui/Callout';
import { ICON_BUTTON_CLASS } from '@/components/ui/IconButton';
import {
  deriveIncidents,
  idSetKey,
  impactPath,
  nodeOverlays,
  restrictGraph,
  tagScope,
} from '@/lib/dependency-map';
import {
  buildAdjacency,
  buildFlowGraph,
  EXPAND_PAGE,
  FAN_THRESHOLD,
  OVERVIEW_THRESHOLD,
  sortForRail,
} from './graphModel';
import { GraphActionsContext, type GraphActions } from './graphActions';
import { GraphCanvas } from './GraphCanvas';
import { ServiceRail } from './ServiceRail';
import { AddMonitorPicker } from './AddMonitorPicker';
import { IncidentStrip } from './IncidentStrip';
import { setIncidentPath, setMatches } from './hoverStore';
import type { DependencyMapState } from './useDependencyMap';

interface DependencyGraphViewProps {
  /** Data and live refresh state (useDependencyMap, owned by the page header's LiveStatus). */
  map: DependencyMapState;
  /** The tag filter (`?tag=`): matching monitors plus their direct neighbours stay on the map. */
  selectedTags: ReadonlySet<string>;
  /** Show graph editing (linking, unlinking, placing monitors). */
  canWrite?: boolean;
  /** Identity still loading: canWrite reads false, so say nothing role-specific yet. */
  permissionsLoading?: boolean;
  /** The "Suggest with AI" trigger, sized for where it sits. */
  renderAIButton?: (size: 'sm' | 'xs') => ReactNode;
}

function splitKey(key: string): Set<string> {
  return new Set(key ? key.split(',') : []);
}

export default function DependencyGraphView({
  map,
  selectedTags,
  canWrite = true,
  permissionsLoading = false,
  renderAIButton,
}: DependencyGraphViewProps) {
  const { showToast } = useToast();
  const { structure, live, suppression, error, layoutSeq, liveState, editStructure, setEditing } = map;

  // Structural view state: what subset of the graph is on the canvas.
  const [focusId, setFocusId] = useState<string | null>(null);
  const [showAll, setShowAll] = useState(false);
  const [expandedFrom, setExpandedFrom] = useState<ReadonlySet<string>>(new Set());
  const [expandedCounts, setExpandedCounts] = useState<Record<string, number>>({});
  const [extraNodes, setExtraNodes] = useState<DependencyGraphNode[]>([]);
  const [query, setQuery] = useState('');
  const [railOpen, setRailOpen] = useState(false);
  // The selected incident (its root cause), and a counter bumped by every
  // user action that should refit the viewport.
  const [incidentSel, setIncidentSel] = useState<{ id: string; name: string } | null>(null);
  // Read by focusNode without making it (and the actions every node
  // consumes) change identity on each selection.
  const incidentSelRef = useRef(incidentSel);
  useEffect(() => {
    incidentSelRef.current = incidentSel;
  }, [incidentSel]);
  const [fitSeq, setFitSeq] = useState(0);
  const bumpFit = useCallback(() => setFitSeq((n) => n + 1), []);

  // The whole graph's links (impact paths are traced on these, whatever is
  // on the canvas) and the live overlay: root causes and what they impact.
  const fullAdjacency = useMemo(() => (structure ? buildAdjacency(structure) : null), [structure]);
  const incidents = useMemo(() => deriveIncidents(live.values()), [live]);
  const incident = incidentSel ? (incidents.find((i) => i.rootId === incidentSel.id) ?? null) : null;

  // A selected incident that cleared (the root cause recovered) lets go.
  useEffect(() => {
    if (incidentSel && !incident) {
      setIncidentSel(null);
      showToast(`${incidentSel.name} is no longer a root cause`, 'info', 3500);
    }
  }, [incidentSel, incident, showToast]);

  // The live impact path drives the highlight (hover store) on every
  // refresh. The layout pins a separate copy (`layoutPinKey`): set when an
  // incident is selected, and moved by a refresh only when the path reaches
  // a monitor not yet on the canvas, so an alert-only refresh that reshapes
  // the path among cards already shown never re-runs the layout.
  const path = useMemo(
    () => (incident && fullAdjacency ? impactPath(fullAdjacency, incident.rootId, incident.impactedIds) : null),
    [incident, fullAdjacency]
  );
  const pathNodesKey = idSetKey(path?.nodes);
  const pathEdgesKey = idSetKey(path?.edges);
  useEffect(() => {
    setIncidentPath(pathNodesKey ? { nodes: splitKey(pathNodesKey), edges: splitKey(pathEdgesKey) } : null);
    return () => setIncidentPath(null);
  }, [pathNodesKey, pathEdgesKey]);
  const [layoutPinKey, setLayoutPinKey] = useState('');
  const pinnedIds = useMemo(() => splitKey(layoutPinKey), [layoutPinKey]);

  // Tag filter: matches plus one hop, and the selected incident's path so its
  // blast radius stays visible whatever the filter. Tags are read live (a
  // monitor tagged after the page loaded matches), but the scope is keyed by
  // its content, so a refresh re-filters only when the kept set changes.
  const liveScope = useMemo(() => {
    if (!structure) return null;
    const nodes = structure.nodes.map((n) => ({ id: n.id, tags: live.get(n.id)?.tags ?? n.tags }));
    return tagScope({ nodes, edges: structure.edges }, selectedTags);
  }, [structure, live, selectedTags]);
  const scopeKey = liveScope ? `${idSetKey(liveScope.matched)}|${idSetKey(liveScope.scope)}` : null;
  const scope = useMemo(() => {
    if (scopeKey === null) return null;
    const [matched, kept] = scopeKey.split('|');
    return { matched: splitKey(matched), scope: splitKey(kept) };
  }, [scopeKey]);
  const tagKey = idSetKey(selectedTags);
  const adjacency = useMemo(() => {
    if (!structure || !fullAdjacency) return null;
    if (!scope) return fullAdjacency;
    const ids = new Set(scope.scope);
    for (const id of pinnedIds) ids.add(id);
    return buildAdjacency(restrictGraph(structure, ids));
  }, [structure, fullAdjacency, scope, pinnedIds]);

  const railEntries = useMemo(() => (adjacency ? sortForRail(adjacency, live) : []), [adjacency, live]);
  const overlays = useMemo(() => nodeOverlays(incidents, scope), [incidents, scope]);

  // If the focused service left the graph (deleted, last edge removed), fall
  // back to the most interesting service instead of an empty canvas.
  useEffect(() => {
    if (!fullAdjacency || !focusId) return;
    if (!fullAdjacency.byId.has(focusId) && !extraNodes.some((m) => m.id === focusId)) {
      setFocusId(null);
      showToast('The focused service is no longer in the dependency map', 'info', 3500);
    }
  }, [fullAdjacency, focusId, extraNodes, showToast]);

  const totalServices = adjacency?.byId.size ?? 0;
  const isLargeGraph = totalServices > OVERVIEW_THRESHOLD;
  // A focus the tag filter hides is set aside, not cleared: it comes back
  // with the filter.
  const focusVisible =
    focusId !== null && (Boolean(adjacency?.byId.has(focusId)) || extraNodes.some((m) => m.id === focusId));
  // Large graphs open focused on the top rail entry (worst state, busiest)
  // instead of an unreadable full render; small graphs keep the old overview.
  // Ranked on the structure snapshot, not live data: the rail re-sorts on
  // every refresh, and a default focus that followed it would re-lay out the
  // map whenever a state changed.
  const defaultFocusId = useMemo(() => (adjacency ? (sortForRail(adjacency)[0]?.monitor.id ?? null) : null), [adjacency]);
  const effectiveFocusId = showAll
    ? null
    : ((focusVisible ? focusId : null) ?? (isLargeGraph ? defaultFocusId : null));

  const flow = useMemo(() => {
    if (!adjacency) return { nodes: [], edges: [] };
    return buildFlowGraph(adjacency, {
      focusId: effectiveFocusId,
      expandedFrom,
      expandedCounts,
      extraNodes,
      pinnedIds,
    });
  }, [adjacency, effectiveFocusId, expandedFrom, expandedCounts, extraNodes, pinnedIds]);

  // A refresh that extends the selected incident's path to a monitor the
  // canvas does not show (folded, outside the focus or the tag filter) pins
  // it, which re-lays out; anything else only moves the highlight.
  const renderedIds = useMemo(() => new Set(flow.nodes.map((n) => n.id)), [flow]);
  useEffect(() => {
    if (!pathNodesKey || pathNodesKey === layoutPinKey || !fullAdjacency) return;
    const missing = [...splitKey(pathNodesKey)].some((id) => fullAdjacency.byId.has(id) && !renderedIds.has(id));
    if (missing) setLayoutPinKey(pathNodesKey);
  }, [pathNodesKey, layoutPinKey, fullAdjacency, renderedIds]);

  const resetView = useCallback(() => {
    setShowAll(false);
    setExpandedFrom(new Set());
    setExpandedCounts({});
  }, []);

  const focusNode = useCallback(
    (id: string) => {
      setFocusId(id);
      resetView();
      setExtraNodes([]);
      // Moving to another service lets go of the incident (its own root keeps it).
      if (incidentSelRef.current?.id !== id) {
        setIncidentSel(null);
        setLayoutPinKey('');
      }
      bumpFit();
    },
    [resetView, bumpFit]
  );

  const selectIncident = useCallback(
    (rootId: string) => {
      if (incidentSel?.id === rootId) {
        // Letting go only drops the highlight; the canvas stays as it is.
        setIncidentSel(null);
        return;
      }
      const target = incidents.find((i) => i.rootId === rootId);
      if (!target) return;
      setIncidentSel({ id: rootId, name: target.rootName });
      setLayoutPinKey(fullAdjacency ? idSetKey(impactPath(fullAdjacency, rootId, target.impactedIds).nodes) : '');
      // A root cause no longer on the map (its edges were removed since the
      // alert was annotated) cannot be focused; its impacted monitors can.
      const focus = fullAdjacency?.byId.has(rootId)
        ? rootId
        : (target.impactedIds.find((id) => fullAdjacency?.byId.has(id)) ?? null);
      setFocusId(focus);
      resetView();
      bumpFit();
    },
    [incidentSel, incidents, fullAdjacency, resetView, bumpFit]
  );

  const expandFrontier = useCallback(
    (id: string) => {
      setExpandedFrom((prev) => new Set(prev).add(id));
      bumpFit();
    },
    [bumpFit]
  );

  const expandGroup = useCallback(
    (groupId: string, mode: 'page' | 'all') => {
      setExpandedCounts((prev) => ({
        ...prev,
        [groupId]:
          mode === 'all'
            ? Number.MAX_SAFE_INTEGER
            : (prev[groupId] ?? FAN_THRESHOLD) + EXPAND_PAGE,
      }));
      bumpFit();
    },
    [bumpFit]
  );

  const actions = useMemo<GraphActions>(
    () => ({ focusNode, expandFrontier, expandGroup }),
    [focusNode, expandFrontier, expandGroup]
  );

  // Search highlights matches on the canvas without touching the node arrays.
  const matchIds = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q || !adjacency) return null;
    const ids = new Set<string>();
    for (const n of adjacency.byId.values()) {
      const m = live.get(n.id) ?? n;
      if (m.name.toLowerCase().includes(q) || m.type.toLowerCase().includes(q)) ids.add(n.id);
    }
    return ids;
  }, [query, adjacency, live]);
  useEffect(() => {
    setMatches(matchIds);
    return () => setMatches(null);
  }, [matchIds]);

  const onEdgePersisted = useCallback(
    (from: string, to: string) => {
      editStructure((g) => {
        if (g.edges.some((e) => e.from === from && e.to === to)) return g;
        // A picker-placed monitor that just got wired up becomes a real node
        // (until the next refresh returns it as one).
        const placed = extraNodes.filter((m) => (m.id === from || m.id === to) && !g.nodes.some((n) => n.id === m.id));
        return { ...g, nodes: [...g.nodes, ...placed], edges: [...g.edges, { from, to }] };
      });
      setExtraNodes((extras) => extras.filter((m) => m.id !== from && m.id !== to));
      bumpFit();
    },
    [editStructure, extraNodes, bumpFit]
  );

  const onEdgeRemoved = useCallback(
    (from: string, to: string) => {
      editStructure((g) => ({ ...g, edges: g.edges.filter((e) => !(e.from === from && e.to === to)) }));
      // Keep the endpoints on the canvas even if that was their last edge.
      const orphanCandidates = (structure?.nodes ?? [])
        .filter((n) => n.id === from || n.id === to)
        .map((n) => live.get(n.id) ?? n);
      setExtraNodes((extras) => [
        ...extras,
        ...orphanCandidates.filter((m) => !extras.some((e) => e.id === m.id)),
      ]);
      bumpFit();
    },
    [editStructure, structure, live, bumpFit]
  );

  const onAddExtra = useCallback(
    (monitor: DependencyGraphNode) => {
      setExtraNodes((extras) => (extras.some((m) => m.id === monitor.id) ? extras : [...extras, monitor]));
      bumpFit();
    },
    [bumpFit]
  );

  const onClearFocus = useCallback(() => {
    setFocusId(null);
    setIncidentSel(null);
    setLayoutPinKey('');
    // Leaving focus on a large graph means "let me see everything".
    if (isLargeGraph) setShowAll(true);
    bumpFit();
  }, [isLargeGraph, bumpFit]);

  if (!structure && !error) {
    return (
      <div className="glass flex h-[calc(100vh-220px)] items-center justify-center">
        <div className="flex items-center gap-3 text-sm text-slate-500">
          <Workflow className="h-4 w-4 animate-pulse" strokeWidth={1.5} />
          Mapping dependencies…
        </div>
      </div>
    );
  }

  if (!structure || !adjacency) {
    return (
      <Callout
        tone="danger"
        action={
          <Button variant="ghost" size="xs" onClick={() => void liveState.refresh()}>
            Retry
          </Button>
        }
      >
        {error || 'Something went wrong'}
      </Callout>
    );
  }

  // Nothing declared and nothing placed yet: one empty state with the two
  // ways in, instead of an empty rail, an empty canvas and their chrome.
  if (structure.nodes.length === 0 && extraNodes.length === 0) {
    return (
      <div className="glass flex min-h-[420px] flex-col items-center justify-center px-6 py-14 text-center">
        <span
          className="mb-4 inline-flex h-11 w-11 items-center justify-center rounded-full bg-well-hover text-slate-400"
          aria-hidden="true"
        >
          <Workflow className="h-5 w-5" strokeWidth={1.5} />
        </span>
        <h3 className="text-title font-semibold text-white">No dependencies yet</h3>
        {!permissionsLoading && (
          <p className="mt-1.5 max-w-sm text-sm text-slate-400">
            {canWrite
              ? 'Place monitors on the canvas, then drag from one to another to declare who depends on whom.'
              : 'No dependencies have been declared in this workspace.'}
          </p>
        )}
        {canWrite && (
          <div className="mt-5 flex flex-wrap items-center justify-center gap-2">
            <AddMonitorPicker existingIds={new Set()} onAdd={onAddExtra} variant="accent" align="center" />
            {renderAIButton?.('sm')}
          </div>
        )}
      </div>
    );
  }

  const focusMonitor = effectiveFocusId
    ? (live.get(effectiveFocusId) ??
      adjacency.byId.get(effectiveFocusId) ??
      extraNodes.find((m) => m.id === effectiveFocusId) ??
      null)
    : null;
  let downTotal = 0;
  for (const id of adjacency.byId.keys()) if ((live.get(id) ?? adjacency.byId.get(id))?.current_state === 'down') downTotal++;

  return (
    <div className="space-y-3">
      {/* Said once for the page rather than on every impacted node. */}
      {suppression && !suppression.enabled && incidents.length > 0 && (
        <Callout tone="info">
          Dependency suppression is off for this workspace, so monitors impacted by a root cause page as well,
          unless a monitor turns it on for itself.{' '}
          <Link href="/settings?tab=channels" className="font-medium text-white underline underline-offset-2">
            Notification settings
          </Link>
        </Callout>
      )}
      <IncidentStrip incidents={incidents} selectedId={incident?.rootId ?? null} onSelect={selectIncident} />
      <GraphActionsContext.Provider value={actions}>
        <div className="glass relative flex h-[calc(100vh-220px)] overflow-hidden">
          <button
            type="button"
            onClick={() => setRailOpen((v) => !v)}
            title={railOpen ? 'Hide service list' : 'Show service list'}
            className={`${ICON_BUTTON_CLASS} absolute left-2 top-2 z-20 border border-edge-control bg-glass-strong md:hidden`}
          >
            <PanelLeft strokeWidth={1.75} />
          </button>
          <div
            className={`${railOpen ? 'flex' : 'hidden'} absolute inset-y-0 left-0 z-10 bg-slate-900 shadow-overlay md:static md:flex md:bg-transparent md:shadow-none`}
          >
            <ServiceRail
              entries={railEntries}
              focusId={effectiveFocusId}
              query={query}
              onQueryChange={setQuery}
              onSelect={focusNode}
            />
          </div>
          <ReactFlowProvider>
            <GraphCanvas
              flowNodes={flow.nodes}
              flowEdges={flow.edges}
              live={live}
              overlays={overlays}
              fitKey={`${fitSeq}|${layoutSeq}|${tagKey}`}
              onEditingChange={setEditing}
              filteredOut={scope !== null && scope.matched.size === 0}
              totalServices={totalServices}
              totalLinks={adjacency.edges.length}
              downTotal={downTotal}
              focusMonitor={focusMonitor}
              showAll={showAll}
              isLargeGraph={isLargeGraph}
              onClearFocus={onClearFocus}
              onShowAll={() => {
                setShowAll(true);
                bumpFit();
              }}
              onExitShowAll={() => {
                setShowAll(false);
                bumpFit();
              }}
              onEdgePersisted={onEdgePersisted}
              onEdgeRemoved={onEdgeRemoved}
              onAddExtra={onAddExtra}
              canWrite={canWrite}
              aiAction={renderAIButton?.('xs')}
            />
          </ReactFlowProvider>
        </div>
      </GraphActionsContext.Provider>
    </div>
  );
}
