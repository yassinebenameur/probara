'use client';

import Link from 'next/link';
import TypeBadge from '@/components/ui/TypeBadge';
import { FOCUS_RING } from '@/components/ui/focus';
import { displayStatusFromState } from '@/lib/monitor-utils';
import { MONITOR_STATUS_DOT, MONITOR_STATUS_LABEL } from '@/lib/status-tones';
import type { InventoryMonitor, MonitorState } from '@/lib/types';

/** A monitor in an inventory row: status dot, type badge, name linking to its page. */
export default function InventoryMonitorLink({ monitor }: { monitor: InventoryMonitor }) {
  const status = displayStatusFromState({ enabled: monitor.enabled, current_state: monitor.state as MonitorState });
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${MONITOR_STATUS_DOT[status]}`} aria-hidden="true" />
      <span className="sr-only">{MONITOR_STATUS_LABEL[status]}:</span>
      <TypeBadge type={monitor.type} size="sm" />
      <Link
        href={`/monitors/${monitor.id}`}
        onClick={(e) => e.stopPropagation()}
        className={`min-w-0 truncate rounded-sm text-slate-200 transition-colors hover:text-cyan-300 ${FOCUS_RING}`}
      >
        {monitor.name}
      </Link>
    </span>
  );
}
