'use client';

import { useCallback, useEffect, useState } from 'react';
import { Globe, Plus } from 'lucide-react';
import Button from '@/components/ui/Button';
import Callout from '@/components/ui/Callout';
import EmptyState from '@/components/ui/EmptyState';
import Pagination from '@/components/ui/Pagination';
import Pill from '@/components/ui/Pill';
import { RelativeTime } from '@/components/ui/RelativeTime';
import TableSkeleton from '@/components/ui/TableSkeleton';
import { useCanWrite } from '@/components/providers/CurrentUserProvider';
import { getDomainInventory } from '@/lib/api';
import { domainRegistrationState, domainRenewed } from '@/lib/certificate-inventory';
import { formatDate, pluralize } from '@/lib/format';
import { UPTIME_TONE_TEXT } from '@/lib/status-tones';
import type { DomainInventoryPage, DomainRegistration } from '@/lib/types';
import { useAsyncData } from '@/lib/useAsyncData';
import InventoryMonitorLink from './InventoryMonitorLink';

const PAGE_SIZE = 50;
const EMPTY_PAGE: DomainInventoryPage = { items: [], page: 1, page_size: PAGE_SIZE, total: 0 };

/** The Domains tab: each domain monitor's registration as its last check saw it, soonest expiry first. */
export default function DomainInventory() {
  const canWrite = useCanWrite();
  const [page, setPage] = useState(1);
  const load = useCallback(() => getDomainInventory({ page, page_size: PAGE_SIZE }), [page]);
  const { data, loading, error, reload } = useAsyncData<DomainInventoryPage>(load, EMPTY_PAGE, 'Failed to load domains');
  const [loaded, setLoaded] = useState(false);
  useEffect(() => {
    if (!loading) setLoaded(true);
  }, [loading]);

  if (!loaded) return <TableSkeleton rows={4} columns={4} label="Loading domains" />;

  return (
    <div className="space-y-4">
      {error && (
        <Callout tone="danger" action={<Button variant="ghost" size="xs" onClick={reload} loading={loading}>Retry</Button>}>
          {error}
        </Callout>
      )}
      {!error && data.total === 0 ? (
        <EmptyState
          icon={<Globe strokeWidth={1.5} />}
          title="No domain registrations yet"
          description="Domain monitors record their registration (registrar, expiry, renewals) here after their first check."
          action={canWrite ? { label: 'Add monitor', href: '/monitors/new', icon: <Plus strokeWidth={1.75} /> } : undefined}
        />
      ) : data.items.length > 0 ? (
        <div className="glass overflow-hidden" aria-busy={loading}>
          <div className="overflow-x-auto">
            <table className="data-table min-w-[760px] text-sm">
              <thead>
                <tr>
                  <th>Domain</th>
                  <th>Expiry</th>
                  <th>Monitor</th>
                  <th>Last checked</th>
                </tr>
              </thead>
              <tbody>
                {data.items.map((d) => (
                  <DomainRow key={d.monitor.id} registration={d} />
                ))}
              </tbody>
            </table>
          </div>
          <Pagination
            variant="footer"
            page={page}
            totalPages={Math.max(1, Math.ceil(data.total / PAGE_SIZE))}
            onPageChange={setPage}
            summary={pluralize(data.total, 'domain')}
          />
        </div>
      ) : null}
    </div>
  );
}

function DomainRow({ registration: d }: { registration: DomainRegistration }) {
  const state = domainRegistrationState(d);
  const renewed = domainRenewed(d);
  return (
    <tr>
      <td>
        <div className="font-medium text-white">{d.domain}</div>
        <div className="mt-0.5 text-xs text-slate-500">{d.registrar || 'registrar unknown'}</div>
      </td>
      <td>
        <div className="flex flex-wrap items-center gap-2">
          <span className={`tabular-nums ${UPTIME_TONE_TEXT[state.tone]}`}>{state.headline}</span>
          {renewed && d.expiry_changed_at && (
            <Pill tone="success" size="xs">
              renewed <RelativeTime value={d.expiry_changed_at} />
            </Pill>
          )}
          {d.on_hold && <Pill tone="warning" size="xs">on hold</Pill>}
        </div>
        <div className="mt-0.5 text-xs tabular-nums text-slate-500">
          {d.expires_at ? formatDate(d.expires_at) : state.reason || 'no expiry recorded'}
          {renewed && d.previous_expires_at && ` · was ${formatDate(d.previous_expires_at)}`}
        </div>
      </td>
      <td className="max-w-[18rem]">
        <InventoryMonitorLink monitor={d.monitor} />
      </td>
      <td className="whitespace-nowrap text-xs text-slate-400">
        <RelativeTime value={d.last_seen_at} />
      </td>
    </tr>
  );
}
