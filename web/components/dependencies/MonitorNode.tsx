'use client';

import { memo, type ReactNode } from 'react';
import { Handle, Position, useConnection, type NodeProps } from '@xyflow/react';
import { BellOff, ChevronLeft, ChevronRight, Crosshair, Link2, Pause, Workflow, Wrench } from 'lucide-react';
import { stateStyle, TYPE_ICONS } from './graphTheme';
import { type MonitorFlowNode } from './graphModel';
import { useGraphActions } from './graphActions';
import { useNodeVisual } from './hoverStore';
import Pill from '@/components/ui/Pill';
import { useTooltip } from '@/components/ui/Tooltip';
import { monitorTypeLabel } from '@/lib/monitor-type-labels';
import { nodeOperatorState, silencedLabel, suppressionSettingLabel } from '@/lib/dependency-map';
import { formatDateTime } from '@/lib/format';
import { ALERT_STATUS_LABEL, MONITOR_STATUS_LABEL, MONITOR_STATUS_TONE } from '@/lib/status-tones';
import type { DependencyGraphNode } from '@/lib/types';

// A mark on the card's top edge, explained by a portaled tooltip on hover.
// Cards are not focusable, so `srText` carries the tooltip's facts for
// screen readers. Opaque backing so the card border does not run through it.
function Marker({ label, srText, children }: { label: ReactNode; srText: string; children: ReactNode }) {
  const tip = useTooltip<HTMLSpanElement>({ label, side: 'top' });
  return (
    <span ref={tip.ref} {...tip.triggerProps} className="inline-flex rounded-full bg-slate-900">
      {children}
      <span className="sr-only">: {srText}.</span>
      {tip.tooltip}
    </span>
  );
}

function TipLines({ lines }: { lines: Array<string | null | false | undefined> }) {
  const shown = lines.filter(Boolean) as string[];
  return (
    <span className="flex flex-col gap-0.5">
      {shown.map((line, i) => (
        <span key={i} className={i === 0 ? undefined : 'font-normal text-slate-400'}>
          {line}
        </span>
      ))}
    </span>
  );
}

function alertLine(monitor: DependencyGraphNode): string | null {
  const alert = monitor.alert;
  if (!alert) return null;
  return `Alert ${ALERT_STATUS_LABEL[alert.status].toLowerCase()} since ${formatDateTime(alert.triggered_at)}`;
}

function MonitorNodeImpl({ id, data }: NodeProps<MonitorFlowNode>) {
  const { monitor, overlay } = data;
  const s = stateStyle(monitor.current_state);
  const Icon = TYPE_ICONS[monitor.type] ?? Workflow;
  const { dimmed, highlighted } = useNodeVisual(id);
  const { focusNode, expandFrontier } = useGraphActions();
  // While a connection is being dragged from another node, the whole card
  // becomes the drop target — dropping anywhere on it completes the link.
  const connection = useConnection();
  const isDropTarget = connection.inProgress && connection.fromNode?.id !== id;
  const emphasized = highlighted || data.isFocus || isDropTarget;
  const isRootCause = overlay.impactedCount > 0;
  const operatorState = nodeOperatorState(monitor);
  const silenced = silencedLabel(monitor.alert);
  const setting = suppressionSettingLabel(monitor, null);
  const tags = monitor.tags ?? [];
  const rootLines = [
    `Root cause of ${overlay.impactedCount} open alert${overlay.impactedCount === 1 ? '' : 's'}`,
    overlay.silencedCount > 0 ? `Silences ${overlay.silencedCount} of them` : 'Silences none of them: they page too',
  ];
  const impactLines = [
    silenced ?? `Impacted by ${overlay.impactedBy}; still pages`,
    ...(silenced && overlay.impactedBy ? [`Impacted by ${overlay.impactedBy}`] : []),
  ];
  const maintenanceLine = monitor.maintenance_until
    ? `Alerts suppressed until ${formatDateTime(monitor.maintenance_until)}`
    : 'Alerts suppressed during maintenance';
  const details = useTooltip<HTMLParagraphElement>({
    side: 'top',
    label: (
      <TipLines
        lines={[
          monitor.name,
          alertLine(monitor),
          setting,
          tags.length > 0 && `Tags: ${tags.join(', ')}`,
          'Double-click to open',
        ]}
      />
    ),
  });

  // Nodes sit inside the canvas transform, so they are opaque cards rather
  // than blurred glass.
  return (
    <div
      className={[
        'group relative w-[216px] rounded-xl border bg-glass-strong shadow-[0_1px_2px_rgb(0_0_0/0.12)] transition-[opacity,border-color] duration-base',
        // A root cause wears the "bad" tone unmistakably; every other
        // emphasis (focus, highlighted path, drop target) is neutral: an
        // orange edge beside a red Down state reads as one warm blur.
        isRootCause && !isDropTarget
          ? 'border-rose-500 ring-2 ring-rose-500/50'
          : emphasized
            ? 'border-[var(--input-edge)] ring-2 ring-white/20'
            : `${s.card} hover:border-[var(--control-edge-strong)]`,
        // Paused monitors and tag-filter context recede; dimmed (hover,
        // search, a selected incident) recedes further.
        dimmed ? 'opacity-20' : operatorState === 'paused' || overlay.context ? 'opacity-60' : 'opacity-100',
      ].join(' ')}
    >
      {isDropTarget ? (
        <Handle
          type="target"
          position={Position.Left}
          className="!absolute !inset-0 !h-full !w-full !transform-none !rounded-xl !border-0 !bg-transparent"
        />
      ) : (
        <Handle
          type="target"
          position={Position.Left}
          className="!h-2.5 !w-2.5 !border-2 !border-slate-500 !bg-slate-900 transition-colors group-hover:!border-cyan-500"
        />
      )}

      {(isRootCause || overlay.impactedBy || silenced || operatorState) && (
        <div className="nodrag nopan absolute -top-2.5 left-3 z-10 flex items-center gap-1">
          {isRootCause && (
            <Marker
              label={<TipLines lines={rootLines} />}
              srText={rootLines.join('; ')}
            >
              <span className="inline-flex items-center gap-1 rounded-full border border-rose-500/70 px-1.5 py-px text-2xs font-semibold leading-4 text-rose-300">
                Root cause
                <span className="tabular-nums font-medium">· {overlay.impactedCount} impacted</span>
              </span>
            </Marker>
          )}
          {(overlay.impactedBy || silenced) && (
            <Marker label={<TipLines lines={[...impactLines, setting]} />} srText={impactLines.join('; ')}>
              <Pill
                tone="neutral"
                size="xs"
                icon={silenced ? <BellOff strokeWidth={2} /> : <Link2 strokeWidth={2} />}
              >
                {overlay.impactedBy ? 'Impacted' : 'Silenced'}
              </Pill>
            </Marker>
          )}
          {operatorState === 'maintenance' && (
            <Marker label={maintenanceLine} srText={maintenanceLine}>
              <Pill tone={MONITOR_STATUS_TONE.maintenance} size="xs" icon={<Wrench strokeWidth={2} />}>
                {MONITOR_STATUS_LABEL.maintenance}
              </Pill>
            </Marker>
          )}
          {operatorState === 'paused' && (
            <Marker label="Paused: not checked, never alerts" srText="not checked, never alerts">
              <Pill tone={MONITOR_STATUS_TONE.paused} size="xs" icon={<Pause strokeWidth={2} />}>
                {MONITOR_STATUS_LABEL.paused}
              </Pill>
            </Marker>
          )}
        </div>
      )}

      <div className="flex cursor-pointer items-center gap-2.5 px-3 py-2.5">
        <span className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${s.iconTile}`}>
          <Icon className="h-4 w-4" strokeWidth={1.75} />
        </span>
        <div className="min-w-0 flex-1">
          <p
            ref={details.ref}
            {...details.triggerProps}
            className="truncate text-ui font-medium leading-tight text-white"
          >
            {monitor.name}
          </p>
          {details.tooltip}
          <p className="node-meta mt-1 flex items-center gap-1.5 text-2xs text-slate-500">
            {monitorTypeLabel(monitor.type)}
            <span className={`h-1.5 w-1.5 rounded-full ${s.dot}`} />
            <span className={`capitalize ${s.text}`}>{monitor.current_state || 'unknown'}</span>
            {/* The details tooltip's facts, for screen readers (the card is not focusable). */}
            <span className="sr-only">
              {[alertLine(monitor), setting, tags.length > 0 && `Tags: ${tags.join(', ')}`]
                .filter(Boolean)
                .map((line) => `. ${line}`)
                .join('')}
            </span>
          </p>
        </div>
      </div>
      <Handle
        type="source"
        position={Position.Right}
        className="!h-2.5 !w-2.5 !border-2 !border-slate-500 !bg-slate-900 transition-colors group-hover:!border-cyan-500 group-hover:!bg-cyan-500/30"
      />

      {!data.isFocus && (
        <button
          type="button"
          title="Focus on this service"
          onClick={(e) => {
            e.stopPropagation();
            focusNode(id);
          }}
          className="nodrag nopan absolute -right-2 -top-2 z-10 hidden h-6 w-6 items-center justify-center rounded-full border border-edge-strong bg-slate-900 text-slate-400 shadow-[0_1px_2px_rgb(0_0_0/0.12)] transition-colors hover:border-cyan-500/50 hover:text-cyan-300 group-hover:flex"
        >
          <Crosshair className="h-3.5 w-3.5" strokeWidth={1.75} />
        </button>
      )}

      {data.hiddenIn > 0 && (
        <button
          type="button"
          title={`Reveal ${data.hiddenIn} more dependent service${data.hiddenIn === 1 ? '' : 's'}`}
          onClick={(e) => {
            e.stopPropagation();
            expandFrontier(id);
          }}
          className="nodrag nopan absolute -bottom-3 left-2 z-10 flex items-center gap-0.5 rounded-full border border-edge-control bg-slate-900 py-px pl-0.5 pr-1.5 text-2xs font-medium tabular-nums text-slate-300 transition-colors hover:border-edge-strong hover:text-white"
        >
          <ChevronLeft className="h-3 w-3" strokeWidth={2} />
          {data.hiddenIn}
        </button>
      )}
      {data.hiddenOut > 0 && (
        <button
          type="button"
          title={`Reveal ${data.hiddenOut} more ${data.hiddenOut === 1 ? 'dependency' : 'dependencies'}`}
          onClick={(e) => {
            e.stopPropagation();
            expandFrontier(id);
          }}
          className="nodrag nopan absolute -bottom-3 right-2 z-10 flex items-center gap-0.5 rounded-full border border-edge-control bg-slate-900 py-px pl-1.5 pr-0.5 text-2xs font-medium tabular-nums text-slate-300 transition-colors hover:border-edge-strong hover:text-white"
        >
          {data.hiddenOut}
          <ChevronRight className="h-3 w-3" strokeWidth={2} />
        </button>
      )}
    </div>
  );
}

export const MonitorNode = memo(MonitorNodeImpl);
