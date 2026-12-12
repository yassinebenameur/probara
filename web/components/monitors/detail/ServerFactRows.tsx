'use client';

import type { ReactNode } from 'react';
import Link from 'next/link';
import { DetailRow } from '@/components/monitors/MonitorFactsCard';
import CopyableTarget from '@/components/ui/CopyableTarget';
import InfoTip from '@/components/ui/InfoTip';
import { FOCUS_RING } from '@/components/ui/focus';
import { serverFacts } from '@/lib/monitor-server-facts';
import { latestSIPMetrics, sipFacts, sipMediaOutdatedWorkersHint } from '@/lib/sip-metrics';
import type { CheckResult, Monitor, SIPMonitorConfig } from '@/lib/types';

// Type-specific facts for the sidebar's Server panel: what the database or
// broker reported about itself, the TCP TLS version, the certificate of
// every type listed in tlscert.MetricsPaths (linking to the inventory), a
// ping's loss and round trip, what the SIP
// server answered. All but the SIP ones are lib/monitor-server-facts.ts, the
// SIP ones lib/sip-metrics.ts. Interval and timeout
// live in the page header. Empty when the type has nothing to add, so the
// panel is not rendered at all.
function FactLink({ href, children }: { href: string; children: ReactNode }) {
  return (
    <Link href={href} className={`rounded-sm underline decoration-current/40 underline-offset-2 hover:text-cyan-300 ${FOCUS_RING}`}>
      {children}
    </Link>
  );
}

export function serverFactRows(monitor: Monitor, results: CheckResult[]): ReactNode[] {
  const rows: ReactNode[] = [];
  for (const fact of serverFacts(monitor, results)) {
    rows.push(
      <DetailRow key={fact.key} label={fact.label} tone={fact.tone}>
        {fact.href ? <FactLink href={fact.href}>{fact.value}</FactLink> : fact.value}
      </DetailRow>
    );
  }
  if (monitor.type === 'sip') {
    const sip = latestSIPMetrics(results);
    const config = monitor.config as SIPMonitorConfig;
    for (const fact of sip ? sipFacts(sip, config.tls_min_days_valid, config.call?.media, monitor.id) : []) {
      rows.push(
        <DetailRow key={fact.key} label={fact.label} tone={fact.tone}>
          {fact.href ? (
            <FactLink href={fact.href}>{fact.value}</FactLink>
          ) : fact.copyable ? (
            <CopyableTarget value={fact.value} label={fact.label} href={null} size="xs" className="min-w-0 justify-end" />
          ) : fact.tip ? (
            // Only the text truncates: the row's value cell clips, and the
            // tip at the end would be the first thing cut off.
            <span className="inline-flex max-w-full items-center gap-1">
              <span className="min-w-0 truncate">{fact.value}</span>
              <InfoTip inLabel ariaLabel={`About ${fact.label.toLowerCase()}`}>
                {fact.tip}
              </InfoTip>
            </span>
          ) : (
            fact.value
          )}
        </DetailRow>
      );
    }
    // A worker that predates call quality refuses the check before it gets
    // far enough to write a SIP envelope, so this reads the error.
    const outdated = config.call?.media ? sipMediaOutdatedWorkersHint(results) : '';
    if (outdated) {
      rows.push(
        <DetailRow key="media-outdated" label="Workers" tone="warning">
          {outdated}
        </DetailRow>
      );
    }
  }
  return rows;
}
