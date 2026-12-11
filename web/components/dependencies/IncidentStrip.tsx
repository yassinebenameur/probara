'use client';

import { BellOff, Crosshair } from 'lucide-react';
import TypeBadge from '@/components/ui/TypeBadge';
import { ElapsedTime } from '@/components/ui/RelativeTime';
import { FOCUS_RING } from '@/components/ui/focus';
import { SELECTED_SEGMENT } from '@/components/ui/roving';
import type { DependencyIncident } from '@/lib/dependency-map';

/**
 * "Active incidents": the current root causes, most impact first. Each entry
 * is a toggle button (Tab reaches it, Enter/Space selects it) that focuses
 * the map on the root cause and its blast radius; pressing it again lets go.
 * Selection is neutral raised glass; the root cause itself wears the status
 * "bad" tone, never the accent.
 */
export function IncidentStrip({
  incidents,
  selectedId,
  onSelect,
}: {
  incidents: DependencyIncident[];
  selectedId: string | null;
  onSelect: (rootId: string) => void;
}) {
  if (incidents.length === 0) return null;
  return (
    <section className="glass flex flex-wrap items-center gap-2 px-3 py-2.5" aria-labelledby="dependency-incidents-title">
      <h2 id="dependency-incidents-title" className="mr-1 flex items-center gap-1.5 text-xs font-medium text-slate-300">
        <span className="h-2 w-2 rounded-full bg-rose-500" aria-hidden="true" />
        Active incidents
        <span className="tabular-nums text-slate-500">{incidents.length}</span>
      </h2>
      <ul className="flex min-w-0 flex-wrap items-center gap-2">
        {incidents.map((incident) => {
          const selected = incident.rootId === selectedId;
          const impacted = incident.impactedIds.length;
          return (
            <li key={incident.rootId} className="min-w-0">
              <button
                type="button"
                aria-pressed={selected}
                onClick={() => onSelect(incident.rootId)}
                className={[
                  'flex max-w-full items-center gap-2 rounded-lg border px-2.5 py-1.5 text-left text-xs transition-colors duration-fast',
                  FOCUS_RING,
                  selected
                    ? `border-edge-strong ${SELECTED_SEGMENT}`
                    : 'border-rose-500/40 text-slate-300 hover:border-rose-500/70 hover:bg-well-hover',
                ].join(' ')}
              >
                <Crosshair className="h-3.5 w-3.5 shrink-0 text-rose-400" strokeWidth={2} aria-hidden="true" />
                <span className="max-w-[14rem] truncate font-medium text-white">{incident.rootName}</span>
                {incident.root && <TypeBadge type={incident.root.type} size="sm" />}
                {incident.downSince && (
                  <span className="whitespace-nowrap text-slate-400">
                    down <ElapsedTime start={incident.downSince} className="tabular-nums" />
                  </span>
                )}
                <span className="whitespace-nowrap font-medium tabular-nums text-rose-300">
                  {impacted} impacted
                </span>
                {incident.silencedCount > 0 && (
                  <span className="flex items-center gap-1 whitespace-nowrap tabular-nums text-slate-400">
                    <BellOff className="h-3 w-3" strokeWidth={2} aria-hidden="true" />
                    {incident.silencedCount} silenced
                  </span>
                )}
                {!incident.root && <span className="whitespace-nowrap text-slate-500">not on the map</span>}
              </button>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
