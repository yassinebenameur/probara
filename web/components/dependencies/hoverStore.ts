'use client';

import { useSyncExternalStore } from 'react';

// Module-level store for hover-dim, search-highlight and the selected
// incident's impact path, so pointer movement and incident selection never
// touch the React state that owns the node/edge arrays. Nodes and edges
// subscribe individually; only the ones whose visual actually flips
// re-render, and a re-render is just a class swap on a mounted card.

export type NodeVisual = { dimmed: boolean; highlighted: boolean };

const DEFAULT_VISUAL: NodeVisual = { dimmed: false, highlighted: false };

let hood: Set<string> | null = null;
let matches: Set<string> | null = null;
// The selected incident: nodes on its impact path and the path's edges
// (dependencyEdgeId). Everything else dims while it is set.
let pathNodes: ReadonlySet<string> | null = null;
let pathEdges: ReadonlySet<string> | null = null;
const listeners = new Set<() => void>();
const visualCache = new Map<string, NodeVisual>();

function notify() {
  for (const l of listeners) l();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** The hovered node's 1-hop neighborhood (itself included), or null on leave. */
export function setHover(nextHood: Set<string> | null) {
  if (hood === nextHood) return;
  hood = nextHood;
  notify();
}

/** Ids matching the current search, or null when the query is empty. */
export function setMatches(next: Set<string> | null) {
  matches = next;
  notify();
}

/** The selected incident's impact path, or null when none is selected. */
export function setIncidentPath(path: { nodes: ReadonlySet<string>; edges: ReadonlySet<string> } | null) {
  pathNodes = path?.nodes ?? null;
  pathEdges = path?.edges ?? null;
  notify();
}

function nodeVisual(id: string): NodeVisual {
  const dimmed =
    (hood ? !hood.has(id) : false) ||
    (matches ? !matches.has(id) : false) ||
    (pathNodes ? !pathNodes.has(id) : false);
  const highlighted = matches ? matches.has(id) : false;
  const prev = visualCache.get(id);
  if (prev && prev.dimmed === dimmed && prev.highlighted === highlighted) return prev;
  const next = { dimmed, highlighted };
  visualCache.set(id, next);
  return next;
}

export function useNodeVisual(id: string): NodeVisual {
  return useSyncExternalStore(subscribe, () => nodeVisual(id), () => DEFAULT_VISUAL);
}

/**
 * How the edge draws under the current hover/search/incident state: `path`
 * when it is on the selected incident's impact path, `faded` when hover,
 * search or the incident leaves it out, else `normal`.
 */
export type EdgeVisual = 'normal' | 'faded' | 'path';

export function useEdgeVisual(source: string, target: string): EdgeVisual {
  return useSyncExternalStore(
    subscribe,
    (): EdgeVisual => {
      const inHood = hood ? hood.has(source) && hood.has(target) : true;
      if (pathEdges) return inHood && pathEdges.has(`${source}->${target}`) ? 'path' : 'faded';
      const inMatch = matches ? matches.has(source) || matches.has(target) : true;
      return !inHood || !inMatch ? 'faded' : 'normal';
    },
    () => 'normal'
  );
}
