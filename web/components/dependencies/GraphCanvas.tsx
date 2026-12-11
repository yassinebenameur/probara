'use client';

import { useCallback, useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { useRouter } from 'next/navigation';
import {
  applyEdgeChanges,
  applyNodeChanges,
  Background,
  BackgroundVariant,
  Controls,
  MiniMap,
  ReactFlow,
  useReactFlow,
  type Connection,
  type Edge,
  type EdgeChange,
  type NodeChange,
} from '@xyflow/react';
import '@xyflow/react/dist/style.css';
import { Expand, Focus, LayoutGrid, Workflow, X } from 'lucide-react';
import { DependencyGraphNode, DependencyMonitor } from '@/lib/types';
import type { NodeOverlay } from '@/lib/dependency-map';
import { addMonitorDependency, removeMonitorDependency } from '@/lib/api';
import { useToast } from '@/components/ui/ToastProvider';
import Button from '@/components/ui/Button';
import { EDGE_COLORS, LEGEND, stateStyle, styleEdge } from './graphTheme';
import { isGroupId, patchFlowNodes, restyleFlowEdges, type AppNode, type MonitorNodeData } from './graphModel';
import { MonitorNode } from './MonitorNode';
import { GroupNode } from './GroupNode';
import { DependencyEdge } from './DependencyEdge';
import { AddMonitorPicker } from './AddMonitorPicker';
import { setHover } from './hoverStore';
import { useThemeName } from '@/components/ui/useThemeName';
import { errorMessage } from '@/lib/errors';

const nodeTypes = { monitor: MonitorNode, depGroup: GroupNode };
const edgeTypes = { dependency: DependencyEdge };

// React Flow reads its chrome colours from these variables; pointing them at
// the glass tokens keeps the controls and minimap theme-aware.
const FLOW_CHROME = {
  '--xy-background-color': 'transparent',
  '--xy-controls-button-background-color': 'var(--glass-fill-strong)',
  '--xy-controls-button-background-color-hover': 'var(--bg-elevated)',
  '--xy-controls-button-color': 'var(--text-secondary)',
  '--xy-controls-button-color-hover': 'var(--text-primary)',
  '--xy-controls-button-border-color': 'var(--divider)',
  '--xy-controls-box-shadow': 'var(--glass-shadow)',
} as CSSProperties;

export interface GraphCanvasProps {
  /** The laid-out graph; a new one reseeds the canvas. */
  flowNodes: AppNode[];
  flowEdges: Edge[];
  /** Latest node data by id: patched into the cards in place, never re-laid out. */
  live: ReadonlyMap<string, DependencyGraphNode>;
  overlays: ReadonlyMap<string, NodeOverlay>;
  /**
   * Changes when the user asked for a different view (focus, expand, filter,
   * incident, an edit, a manual refresh): the viewport then fits the new
   * layout. A background refresh never changes it, so it never moves the view.
   */
  fitKey: string;
  /** True while an edge is being drawn, saved or is selected: refreshes then hold structural changes. */
  onEditingChange?: (editing: boolean) => void;
  /** The tag filter matched nothing: say so on the empty canvas. */
  filteredOut?: boolean;
  totalServices: number;
  totalLinks: number;
  downTotal: number;
  focusMonitor: DependencyMonitor | null;
  showAll: boolean;
  isLargeGraph: boolean;
  onClearFocus: () => void;
  onShowAll: () => void;
  onExitShowAll: () => void;
  onEdgePersisted: (from: string, to: string) => void;
  onEdgeRemoved: (from: string, to: string) => void;
  onAddExtra: (monitor: DependencyMonitor) => void;
  /** False for read-only users: no linking, unlinking or placing monitors. */
  canWrite?: boolean;
  /** Rendered next to "Add monitor" (the "Suggest with AI" trigger). */
  aiAction?: ReactNode;
}

// Read-only users can still pan, zoom and focus, but an edge never selects,
// so its unlink button and the Delete key have nothing to act on.
function lockEdges(edges: Edge[]): Edge[] {
  return edges.map((e) => ({ ...e, selectable: false, deletable: false }));
}

export function GraphCanvas({
  flowNodes,
  flowEdges,
  live,
  overlays,
  fitKey,
  onEditingChange,
  filteredOut = false,
  totalServices,
  totalLinks,
  downTotal,
  focusMonitor,
  showAll,
  isLargeGraph,
  onClearFocus,
  onShowAll,
  onExitShowAll,
  onEdgePersisted,
  onEdgeRemoved,
  onAddExtra,
  canWrite = true,
  aiAction,
}: GraphCanvasProps) {
  const router = useRouter();
  const { fitView } = useReactFlow();
  const { showToast } = useToast();
  const themeName = useThemeName();
  // Local copies so user drags layer on top of the computed layout; reseeded
  // whenever the structural state (focus/expand/graph) produces a new layout,
  // and patched in place when only live data changes.
  const liveRef = useRef({ live, overlays });
  useEffect(() => {
    liveRef.current = { live, overlays };
  }, [live, overlays]);
  const [rfNodes, setRfNodes] = useState<AppNode[]>(() => patchFlowNodes(flowNodes, live, overlays));
  const [rfEdges, setRfEdges] = useState<Edge[]>(() => {
    const edges = restyleFlowEdges(flowEdges, live);
    return canWrite ? edges : lockEdges(edges);
  });

  // The very first fit is ReactFlow's own fitView prop (it waits for node
  // measurement); after that only a user-driven fitKey change re-fits.
  const fittedKey = useRef(fitKey);
  useEffect(() => {
    const { live: currentLive, overlays: currentOverlays } = liveRef.current;
    setRfNodes(patchFlowNodes(flowNodes, currentLive, currentOverlays));
    const edges = restyleFlowEdges(flowEdges, currentLive);
    setRfEdges(canWrite ? edges : lockEdges(edges));
    if (fittedKey.current === fitKey) return;
    fittedKey.current = fitKey;
    const timer = window.setTimeout(
      () => fitView({ padding: 0.1, duration: 400, maxZoom: 1.1 }),
      60
    );
    return () => window.clearTimeout(timer);
  }, [flowNodes, flowEdges, fitView, canWrite, fitKey]);

  // Live data: new states, alerts and marks land on the mounted cards and
  // edges without a layout, a fit, or losing a drag, selection or edit.
  useEffect(() => {
    setRfNodes((ns) => patchFlowNodes(ns, live, overlays));
    setRfEdges((es) => restyleFlowEdges(es, live));
  }, [live, overlays]);

  // Edge edits in progress (drawing, saving, a selected edge showing its
  // unlink button) hold back structural refreshes, which would reseed rfEdges.
  const [connecting, setConnecting] = useState(false);
  const [pendingOps, setPendingOps] = useState(0);
  const edgeSelected = rfEdges.some((e) => e.selected);
  const editing = connecting || pendingOps > 0 || edgeSelected;
  useEffect(() => {
    onEditingChange?.(editing);
  }, [editing, onEditingChange]);
  useEffect(() => () => onEditingChange?.(false), [onEditingChange]);

  const onNodesChange = useCallback(
    (changes: NodeChange<AppNode>[]) => setRfNodes((ns) => applyNodeChanges(changes, ns)),
    []
  );
  const onEdgesChange = useCallback(
    (changes: EdgeChange[]) => setRfEdges((es) => applyEdgeChanges(changes, es)),
    []
  );

  const isValidConnection = useCallback(
    (conn: Connection | Edge) =>
      Boolean(conn.source && conn.target) &&
      conn.source !== conn.target &&
      !isGroupId(conn.source) &&
      !isGroupId(conn.target) &&
      !rfEdges.some((e) => e.source === conn.source && e.target === conn.target),
    [rfEdges]
  );

  // Drawing an edge = "source depends on target". Optimistic: the edge lands
  // immediately and snaps back if the API rejects it (e.g. a cycle).
  const onConnect = useCallback(
    (conn: Connection) => {
      if (!canWrite || !isValidConnection(conn)) return;
      const targetNode = rfNodes.find((n) => n.id === conn.target && n.type === 'monitor');
      const targetState = targetNode ? (targetNode.data as MonitorNodeData).monitor.current_state : undefined;
      const edge = styleEdge(conn.source, conn.target, targetState);
      setRfEdges((es) => [...es, edge]);
      setPendingOps((n) => n + 1);
      addMonitorDependency(conn.source, conn.target)
        .then(() => {
          showToast('Dependency linked', 'success', 2500);
          onEdgePersisted(conn.source, conn.target);
        })
        .catch((err) => {
          setRfEdges((es) => es.filter((e) => e.id !== edge.id));
          showToast(errorMessage(err, 'Something went wrong'), 'error');
        })
        .finally(() => setPendingOps((n) => n - 1));
    },
    [canWrite, isValidConnection, rfNodes, showToast, onEdgePersisted]
  );

  // Fires for the edge ✕ button and the Delete/Backspace key alike.
  const onEdgesDelete = useCallback(
    (deleted: Edge[]) => {
      for (const edge of deleted) {
        if (isGroupId(edge.source) || isGroupId(edge.target)) continue;
        setPendingOps((n) => n + 1);
        removeMonitorDependency(edge.source, edge.target)
          .then(() => {
            showToast('Dependency removed', 'success', 2500);
            onEdgeRemoved(edge.source, edge.target);
          })
          .catch((err) => {
            setRfEdges((es) => (es.some((e) => e.id === edge.id) ? es : [...es, edge]));
            showToast(errorMessage(err, 'Something went wrong'), 'error');
          })
          .finally(() => setPendingOps((n) => n - 1));
      }
    },
    [showToast, onEdgeRemoved]
  );

  const relayout = useCallback(() => {
    setRfNodes(patchFlowNodes(flowNodes, liveRef.current.live, liveRef.current.overlays));
    window.requestAnimationFrame(() => fitView({ padding: 0.1, duration: 500 }));
  }, [flowNodes, fitView]);

  const onNodeMouseEnter = useCallback(
    (_: unknown, node: AppNode) => {
      const hood = new Set([node.id]);
      for (const e of rfEdges) {
        if (e.source === node.id) hood.add(e.target);
        if (e.target === node.id) hood.add(e.source);
      }
      setHover(hood);
    },
    [rfEdges]
  );
  const onNodeMouseLeave = useCallback(() => setHover(null), []);

  const visibleMonitors = rfNodes.filter((n) => n.type === 'monitor').length;
  const existingIds = new Set(rfNodes.map((n) => n.id));

  return (
    <div className="flex min-w-0 flex-1 flex-col">
      {/* Toolbar */}
      <div className="flex min-h-12 shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-b border-divider py-2.5 pl-12 pr-4 md:px-4">
        <div className="flex items-center gap-3 text-xs text-slate-400">
          <span>
            <span className="font-medium tabular-nums text-slate-200">
              {visibleMonitors === totalServices ? totalServices : `${visibleMonitors} of ${totalServices}`}
            </span>{' '}
            services
          </span>
          <span>
            <span className="font-medium tabular-nums text-slate-200">{totalLinks}</span> links
          </span>
          {downTotal > 0 && (
            <span className="ml-1 inline-flex items-center gap-1.5 font-medium text-rose-300">
              <span className="h-2 w-2 rounded-full bg-rose-500" />
              {downTotal} down
            </span>
          )}
        </div>

        {focusMonitor && (
          // The focused service is a selection, so it is neutral (selected
          // is never orange; orange would also merge with a red Down node).
          <span className="inline-flex items-center gap-1.5 rounded-full border border-edge-strong bg-selected py-0.5 pl-2.5 pr-1 text-xs font-medium text-white shadow-glass">
            <Focus className="h-3 w-3" strokeWidth={2} />
            <span className="max-w-[180px] truncate" title={focusMonitor.name}>
              {focusMonitor.name}
            </span>
            <button
              type="button"
              onClick={onClearFocus}
              title="Leave focus"
              className="flex h-4 w-4 items-center justify-center rounded-full text-slate-400 transition-colors hover:bg-well-hover hover:text-white"
            >
              <X className="h-3 w-3" strokeWidth={2} />
            </button>
          </span>
        )}

        <div className="ml-auto flex items-center gap-2">
          {focusMonitor && !showAll && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              icon={<Expand strokeWidth={1.75} />}
              onClick={onShowAll}
              title="Render the entire dependency map"
            >
              Show all ({totalServices})
            </Button>
          )}
          {showAll && isLargeGraph && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              icon={<Focus strokeWidth={1.75} />}
              onClick={onExitShowAll}
            >
              Focus view
            </Button>
          )}
          <Button
            type="button"
            variant="ghost"
            size="xs"
            icon={<LayoutGrid strokeWidth={1.75} />}
            onClick={relayout}
            title="Re-run automatic layout"
          >
            Tidy up
          </Button>
          {canWrite && <AddMonitorPicker existingIds={existingIds} onAdd={onAddExtra} />}
          {aiAction}
        </div>
      </div>

      {/* Canvas */}
      <div className="relative min-h-0 flex-1">
        <div className="pointer-events-none absolute left-4 right-4 top-3 z-[5] flex flex-wrap items-center justify-end gap-x-3 gap-y-1">
          <span className="hidden text-2xs text-slate-500 2xl:inline">
            {canWrite
              ? 'Drag from a handle to a monitor to link it. Click a link to unlink it. Double-click a monitor to open it.'
              : 'Double-click a monitor to open it.'}
          </span>
          {LEGEND.map(({ state, label }) => (
            <span key={label} className="flex items-center gap-1.5 text-2xs text-slate-400">
              <span className={`h-2 w-2 rounded-full ${stateStyle(state).dot}`} />
              {label}
            </span>
          ))}
        </div>
        {rfNodes.length === 0 && (
          <div className="pointer-events-none absolute inset-0 z-[2] flex items-center justify-center">
            <div className="text-center">
              <Workflow className="mx-auto h-9 w-9 text-slate-500" strokeWidth={1.5} />
              <p className="mt-3 text-sm font-medium text-slate-400">
                {filteredOut ? 'No service on the map carries these tags' : 'The canvas is empty'}
              </p>
              <p className="mt-1 max-w-xs text-xs text-slate-500">
                {filteredOut
                  ? 'Pick other tags, or clear the tag filter to see the whole map.'
                  : canWrite
                    ? 'Use “Add monitor” above to place services here, then drag between them to declare who depends on whom.'
                    : 'Pick a service in the list to see its dependencies.'}
              </p>
            </div>
          </div>
        )}
        <ReactFlow
          nodes={rfNodes}
          edges={rfEdges}
          nodeTypes={nodeTypes}
          edgeTypes={edgeTypes}
          onNodesChange={onNodesChange}
          onEdgesChange={onEdgesChange}
          onConnect={onConnect}
          onConnectStart={() => setConnecting(true)}
          onConnectEnd={() => setConnecting(false)}
          onEdgesDelete={canWrite ? onEdgesDelete : undefined}
          isValidConnection={isValidConnection}
          onNodeDoubleClick={(_, node) => {
            if (node.type === 'monitor') router.push(`/monitors/${node.id}`);
          }}
          onNodeMouseEnter={onNodeMouseEnter}
          onNodeMouseLeave={onNodeMouseLeave}
          fitView
          fitViewOptions={{ padding: 0.1, maxZoom: 1.2 }}
          minZoom={0.15}
          proOptions={{ hideAttribution: true }}
          nodesDraggable
          nodesConnectable={canWrite}
          nodesFocusable={false}
          edgesFocusable={canWrite}
          deleteKeyCode={canWrite ? ['Delete', 'Backspace'] : null}
          connectionRadius={36}
          connectionLineStyle={{ stroke: 'var(--accent)', strokeWidth: 2, strokeDasharray: '6 4' }}
          colorMode={themeName}
          onlyRenderVisibleElements
          className="!bg-transparent"
          style={FLOW_CHROME}
        >
          <Background variant={BackgroundVariant.Dots} gap={24} size={1} color="var(--divider)" />
          <Controls
            showInteractive={false}
            position="bottom-left"
            className="overflow-hidden !rounded-lg border border-edge"
          />
          {!focusMonitor && rfNodes.length > 20 && (
            <MiniMap
              pannable
              zoomable
              position="bottom-right"
              maskColor="color-mix(in srgb, var(--bg-base) 60%, transparent)"
              bgColor="var(--glass-fill-strong)"
              nodeStrokeWidth={3}
              nodeColor={(node) => {
                const data = node.data as MonitorNodeData | undefined;
                const state = data?.monitor?.current_state;
                if (state === 'down') return EDGE_COLORS.down;
                if (state === 'suspect' || state === 'degraded') return EDGE_COLORS.suspect;
                if (state === 'up') return EDGE_COLORS.up;
                return 'rgb(var(--tw-slate-600))';
              }}
              className="overflow-hidden !rounded-lg border border-edge"
            />
          )}
        </ReactFlow>
      </div>
    </div>
  );
}
