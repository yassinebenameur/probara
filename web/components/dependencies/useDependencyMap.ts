'use client';

import { useCallback, useRef, useState } from 'react';
import { getDependencyGraph } from '@/lib/api';
import { errorMessage } from '@/lib/errors';
import {
  createResponseSequencer,
  DEPENDENCY_MAP_REFRESH_MS,
  mergeLiveNodes,
  planGraphRefresh,
} from '@/lib/dependency-map';
import type { DependencyGraph, DependencyGraphNode, DependencyGraphSuppression } from '@/lib/types';
import { useLiveRefresh, type LiveLoadOptions } from '@/lib/useLiveRefresh';

const NO_NODES: ReadonlyMap<string, DependencyGraphNode> = new Map();

/**
 * The dependency map's data, kept live (useLiveRefresh: 30 s poll, alert
 * stream events, tab return). Two halves:
 *
 * - `structure` is what the layout is built from. It is replaced only when a
 *   response changes the node or edge set (planGraphRefresh), so a refresh
 *   that only moves states or alerts never re-runs the layout, refits the
 *   view, or disturbs focus, folds or an edge edit.
 * - `live` is the latest data for every node, replaced on every refresh
 *   (unchanged nodes keep their objects) and patched onto the laid-out cards.
 *
 * While an edge edit is in progress (`setEditing`), or when one was made
 * after a request left, a structural change waits for the next refresh.
 */
export function useDependencyMap() {
  const [structure, setStructure] = useState<DependencyGraph | null>(null);
  const [live, setLive] = useState<ReadonlyMap<string, DependencyGraphNode>>(NO_NODES);
  const [suppression, setSuppression] = useState<DependencyGraphSuppression | null>(null);
  const [error, setError] = useState('');
  // Bumped when a user-requested load (first load, Refresh, an accepted
  // suggestion) re-lays out, so the canvas fits the new layout; background
  // refreshes never move the viewport.
  const [layoutSeq, setLayoutSeq] = useState(0);

  const structureRef = useRef<DependencyGraph | null>(null);
  const editingRef = useRef(false);
  const editSeq = useRef(0);
  // A manual refresh can overlap a background one; the later-started
  // request wins whichever response arrives last.
  const [responses] = useState(createResponseSequencer);

  const load = useCallback(async ({ silent }: LiveLoadOptions) => {
    const seq = editSeq.current;
    const request = responses.start();
    let data: DependencyGraph;
    try {
      data = await getDependencyGraph();
    } catch (err) {
      // Once the map is on screen a failed refresh keeps it there; the
      // header's LiveStatus says the update failed.
      if (!structureRef.current) setError(errorMessage(err, 'Something went wrong'));
      return false;
    }
    // A newer response is already on screen: this one is stale, not failed.
    if (!responses.accept(request)) return true;
    setError('');
    setLive((prev) => mergeLiveNodes(prev, data.nodes ?? []));
    setSuppression(data.dependency_suppression ?? null);
    const plan = planGraphRefresh(structureRef.current, data, {
      editing: editingRef.current || seq !== editSeq.current,
    });
    if (plan === 'relayout') {
      structureRef.current = data;
      setStructure(data);
      if (!silent) setLayoutSeq((n) => n + 1);
    }
    return true;
  }, [responses]);

  const liveState = useLiveRefresh(load, { intervalMs: DEPENDENCY_MAP_REFRESH_MS });

  /** A local edge edit: applied at once, and any in-flight response's structure is dropped. */
  const editStructure = useCallback((update: (graph: DependencyGraph) => DependencyGraph) => {
    editSeq.current += 1;
    const current = structureRef.current;
    if (!current) return;
    const next = update(current);
    if (next === current) return;
    structureRef.current = next;
    setStructure(next);
  }, []);

  const setEditing = useCallback((editing: boolean) => {
    editingRef.current = editing;
  }, []);

  return { structure, live, suppression, error, layoutSeq, liveState, editStructure, setEditing };
}

export type DependencyMapState = ReturnType<typeof useDependencyMap>;
