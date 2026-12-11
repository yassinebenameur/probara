'use client';

import { useCallback, useEffect, useState } from 'react';
import { Info, Search, ShieldCheck, X } from 'lucide-react';
import Button from '@/components/ui/Button';
import Callout from '@/components/ui/Callout';
import EmptyState from '@/components/ui/EmptyState';
import FilterChip from '@/components/ui/FilterChip';
import IconButton from '@/components/ui/IconButton';
import Pagination from '@/components/ui/Pagination';
import Pill from '@/components/ui/Pill';
import { RelativeTime } from '@/components/ui/RelativeTime';
import TableSkeleton from '@/components/ui/TableSkeleton';
import { getCertificateInventory } from '@/lib/api';
import {
  CHANGED_RECENTLY_DAYS,
  EXPIRING_SOON_DAYS,
  certificateTitle,
  certificateTone,
  certificateWarnDays,
  expiryDaysLabel,
  formatCertificateFilter,
  hasCertificateFilter,
  intermediateExpiresFirst,
  locationsDisagreeHint,
  NO_CERTIFICATE_FILTER,
  otherNames,
  type CertificateFilterState,
} from '@/lib/certificate-inventory';
import { formatCount, formatDate, pluralize } from '@/lib/format';
import { UPTIME_TONE_TEXT } from '@/lib/status-tones';
import { commonName } from '@/lib/tls-cert';
import type { CertificateInventoryPage, CertificateSummary, InventoryCertificate } from '@/lib/types';
import { useAsyncData } from '@/lib/useAsyncData';
import CertificateDetailDialog from './CertificateDetailDialog';
import InventoryMonitorLink from './InventoryMonitorLink';

const PAGE_SIZE = 50;
// A row names this many monitors; the rest are counted (all are in the detail panel).
const ROW_MONITORS = 3;
const SEARCH_DEBOUNCE_MS = 250;

const EMPTY_PAGE: CertificateInventoryPage = {
  items: [],
  page: 1,
  page_size: PAGE_SIZE,
  total: 0,
  summary: {
    total: 0,
    expired: 0,
    expiring_soon: 0,
    expiring_soon_days: EXPIRING_SOON_DAYS,
    changed_recently: 0,
    changed_recently_days: CHANGED_RECENTLY_DAYS,
  },
};

function SummaryTile({ label, value, tone }: { label: string; value: number; tone?: 'bad' | 'warn' }) {
  // Zero stays neutral so only a problem carries colour.
  const valueTone = value > 0 && tone ? UPTIME_TONE_TEXT[tone] : 'text-white';
  return (
    <div className="glass-well min-w-0 px-3.5 py-3">
      <p className="truncate text-xs text-slate-400">{label}</p>
      <p className={`mt-0.5 text-title font-semibold tabular-nums ${valueTone}`}>{formatCount(value)}</p>
    </div>
  );
}

function SummaryTiles({ summary }: { summary: CertificateSummary }) {
  return (
    <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
      <SummaryTile label="Expired" value={summary.expired} tone="bad" />
      <SummaryTile label={`Expiring within ${summary.expiring_soon_days} days`} value={summary.expiring_soon} tone="warn" />
      <SummaryTile label={`Changed in the last ${summary.changed_recently_days} days`} value={summary.changed_recently} />
      <SummaryTile label="Certificates in use" value={summary.total} />
    </div>
  );
}

/**
 * The Certificates tab: the certificates the workspace's monitors see now,
 * soonest expiry first, filtered server-side. The filter lives in the URL
 * (`?q=`, `?expiring=1`, `?changed=1`) so the monitor page can link to it.
 */
export default function CertificateInventory({ initialFilter }: { initialFilter: CertificateFilterState }) {
  const [filter, setFilter] = useState<CertificateFilterState>(initialFilter);
  const [query, setQuery] = useState(initialFilter.q.trim());
  const [page, setPage] = useState(1);
  const [selected, setSelected] = useState<InventoryCertificate | null>(null);

  useEffect(() => {
    const next = filter.q.trim();
    if (next === query) return;
    const timer = window.setTimeout(() => {
      setQuery(next);
      setPage(1);
    }, SEARCH_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [filter.q, query]);

  const { expiringSoon, changedRecently, monitorId } = filter;
  useEffect(() => {
    const url = new URL(window.location.href);
    url.search = formatCertificateFilter({ q: query, expiringSoon, changedRecently, monitorId }, url.searchParams).toString();
    window.history.replaceState(null, '', url);
  }, [query, expiringSoon, changedRecently, monitorId]);

  const load = useCallback(
    () =>
      getCertificateInventory({
        q: query,
        expiring_within_days: expiringSoon ? EXPIRING_SOON_DAYS : undefined,
        changed_within_days: changedRecently ? CHANGED_RECENTLY_DAYS : undefined,
        monitor_id: monitorId || undefined,
        page,
        page_size: PAGE_SIZE,
      }),
    [query, expiringSoon, changedRecently, monitorId, page]
  );
  const { data, loading, error, reload } = useAsyncData<CertificateInventoryPage>(load, EMPTY_PAGE, 'Failed to load certificates');
  const [loaded, setLoaded] = useState(false);
  useEffect(() => {
    if (!loading) setLoaded(true);
  }, [loading]);

  const toggle = (key: 'expiringSoon' | 'changedRecently') => {
    setPage(1);
    setFilter((f) => ({ ...f, [key]: !f[key] }));
  };
  const clear = () => {
    setPage(1);
    setFilter(NO_CERTIFICATE_FILTER);
  };
  const clearMonitor = () => {
    setPage(1);
    setFilter((f) => ({ ...f, monitorId: '' }));
  };
  // The API names the filtered monitor; until it answers (or when it
  // refused the id) the chip says so without one.
  const monitorName = monitorId && data.monitor?.id === monitorId ? data.monitor.name : '';
  const filtered = hasCertificateFilter(filter);
  const totalPages = Math.max(1, Math.ceil(data.total / PAGE_SIZE));

  if (!loaded) return <TableSkeleton rows={5} columns={4} label="Loading certificates" />;

  if (!error && data.summary.total === 0) {
    return (
      <EmptyState
        icon={<ShieldCheck strokeWidth={1.5} />}
        title="No certificates yet"
        description="Certificates appear here as monitors that speak TLS run their checks: HTTPS, SIP over TLS, TLS-wrapped TCP, gRPC, secure WebSocket, PostgreSQL, MySQL, MongoDB and RabbitMQ."
      />
    );
  }

  return (
    <div className="space-y-4">
      <SummaryTiles summary={data.summary} />

      <div className="flex flex-wrap items-center gap-2">
        <div className="relative w-full sm:w-72">
          <Search
            className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-500"
            strokeWidth={1.75}
            aria-hidden="true"
          />
          <input
            type="search"
            placeholder="Search name, issuer or monitor"
            aria-label="Search certificates by name, issuer, fingerprint or monitor"
            value={filter.q}
            onChange={(e) => setFilter((f) => ({ ...f, q: e.target.value }))}
            className="input input-sm h-8 py-0 !pl-8"
          />
        </div>
        <FilterChip selected={expiringSoon} onClick={() => toggle('expiringSoon')}>
          Expiring soon
        </FilterChip>
        <FilterChip selected={changedRecently} onClick={() => toggle('changedRecently')}>
          Recently changed
        </FilterChip>
        {monitorId && (
          <FilterChip
            selected
            icon={<X strokeWidth={1.75} />}
            onClick={clearMonitor}
            // An applied filter that removes itself, not a toggle.
            aria-pressed={undefined}
            aria-label={`Remove the monitor filter${monitorName ? ` (${monitorName})` : ''}`}
          >
            Monitor{monitorName ? `: ${monitorName}` : ''}
          </FilterChip>
        )}
        {filtered && (
          <Button variant="ghost" size="xs" icon={<X strokeWidth={1.75} />} onClick={clear}>
            Clear filters
          </Button>
        )}
      </div>

      {error && (
        <Callout tone="danger" action={<Button variant="ghost" size="xs" onClick={reload} loading={loading}>Retry</Button>}>
          {error}
        </Callout>
      )}

      <div className="glass overflow-hidden" aria-busy={loading}>
        {data.items.length === 0 ? (
          <EmptyState
            variant="inline"
            icon={<Search strokeWidth={1.5} />}
            title="No certificates match these filters"
            action={
              <Button variant="ghost" size="sm" icon={<X strokeWidth={1.75} />} onClick={clear}>
                Clear filters
              </Button>
            }
          />
        ) : (
          <>
            <div className="overflow-x-auto">
              <table className="data-table min-w-[860px] text-sm">
                <thead>
                  <tr>
                    <th>Certificate</th>
                    <th>Expiry</th>
                    <th>Monitors</th>
                    <th>Last change</th>
                    <th><span className="sr-only">Actions</span></th>
                  </tr>
                </thead>
                <tbody>
                  {data.items.map((cert) => (
                    <CertificateRow key={cert.fingerprint} cert={cert} onOpen={() => setSelected(cert)} />
                  ))}
                </tbody>
              </table>
            </div>
            <Pagination
              variant="footer"
              page={page}
              totalPages={totalPages}
              onPageChange={setPage}
              summary={`${pluralize(data.total, 'certificate')}${filtered ? ' match' : ''}`}
            />
          </>
        )}
      </div>

      {selected && <CertificateDetailDialog cert={selected} onClose={() => setSelected(null)} />}
    </div>
  );
}

function CertificateRow({ cert, onOpen }: { cert: InventoryCertificate; onOpen: () => void }) {
  const tone = certificateTone(cert, certificateWarnDays(cert));
  const others = otherNames(cert);
  const hint = locationsDisagreeHint(cert);
  const shown = cert.monitors.slice(0, ROW_MONITORS);
  return (
    <tr className="cursor-pointer" onClick={onOpen}>
      <td className="max-w-[22rem]">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate font-medium text-white" title={cert.subject}>{certificateTitle(cert)}</span>
          {others.length > 0 && (
            <span className="shrink-0 text-xs text-slate-500" title={others.join(', ')}>
              +{pluralize(others.length, 'name')}
            </span>
          )}
        </div>
        <div className="mt-0.5 truncate text-xs text-slate-500" title={cert.issuer}>
          {cert.issuer ? commonName(cert.issuer) : 'unknown issuer'}
        </div>
      </td>
      <td className="whitespace-nowrap">
        <div className={`tabular-nums ${UPTIME_TONE_TEXT[tone]}`}>{expiryDaysLabel(cert.days_until_expiry)}</div>
        <div className="mt-0.5 text-xs tabular-nums text-slate-500">
          {formatDate(cert.expires_at)}
          {intermediateExpiresFirst(cert) && cert.expiring_subject && ` · intermediate ${commonName(cert.expiring_subject)}`}
        </div>
      </td>
      <td className="max-w-[20rem]">
        <ul className="space-y-0.5">
          {shown.map((use) => (
            <li key={use.monitor.id} className="flex min-w-0">
              <InventoryMonitorLink monitor={use.monitor} />
            </li>
          ))}
        </ul>
        {cert.monitors.length > ROW_MONITORS && (
          <div className="mt-0.5 text-xs text-slate-500">+{pluralize(cert.monitors.length - ROW_MONITORS, 'more monitor')}</div>
        )}
        {hint && <div className={`mt-0.5 text-xs ${UPTIME_TONE_TEXT.warn}`} title="This monitor's locations see different certificates">{hint}</div>}
      </td>
      <td className="whitespace-nowrap">
        {cert.changed_at ? (
          <Pill tone="info" size="xs">
            changed <RelativeTime value={cert.changed_at} />
          </Pill>
        ) : (
          <span className="text-xs text-slate-500">
            first seen <RelativeTime value={cert.first_seen_at} />
          </span>
        )}
      </td>
      <td>
        <div className="flex justify-end" onClick={(e) => e.stopPropagation()}>
          <IconButton icon={<Info strokeWidth={1.75} />} label="Certificate details" onClick={onOpen} />
        </div>
      </td>
    </tr>
  );
}
