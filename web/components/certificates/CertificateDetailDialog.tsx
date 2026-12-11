'use client';

import { useCallback, useState, type ReactNode } from 'react';
import Dialog from '@/components/ui/Dialog';
import FilterChip from '@/components/ui/FilterChip';
import Pill from '@/components/ui/Pill';
import { RelativeTime } from '@/components/ui/RelativeTime';
import { getMonitorCertificateHistory } from '@/lib/api';
import {
  certificateTitle,
  certificateTone,
  certificateWarnDays,
  expiryDaysLabel,
  formatFingerprint,
  intermediateExpiresFirst,
  locationLabel,
} from '@/lib/certificate-inventory';
import { formatDate, formatDateTime, pluralize } from '@/lib/format';
import { EXPIRY_WARN_DEFAULT_DAYS, UPTIME_TONE_TEXT } from '@/lib/status-tones';
import { commonName } from '@/lib/tls-cert';
import type { CertificateHistory, InventoryCertificate, InventoryLocation } from '@/lib/types';
import { useAsyncData } from '@/lib/useAsyncData';
import InventoryMonitorLink from './InventoryMonitorLink';

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[8rem_minmax(0,1fr)] gap-3 text-sm">
      <dt className="text-slate-400">{label}</dt>
      <dd className="min-w-0 break-words text-slate-200">{children}</dd>
    </div>
  );
}

function locationsText(locations: InventoryLocation[]): string {
  return locations.length === 0 ? 'no location now' : locations.map(locationLabel).join(', ');
}

/**
 * Everything the inventory knows about one certificate: its fields and
 * fingerprint, the monitors and locations that see it, and the change
 * history of one of those monitors.
 */
export default function CertificateDetailDialog({ cert, onClose }: { cert: InventoryCertificate; onClose: () => void }) {
  const warnDays = certificateWarnDays(cert);
  const tone = certificateTone(cert, warnDays);
  const [historyMonitor, setHistoryMonitor] = useState(cert.monitors[0]?.monitor.id ?? '');

  return (
    <Dialog
      onClose={onClose}
      size="lg"
      title={certificateTitle(cert)}
      description={<span className={UPTIME_TONE_TEXT[tone]}>{expiryDaysLabel(cert.days_until_expiry)}</span>}
      bodyClassName="space-y-6"
    >
      <dl className="space-y-2">
        <Field label="Subject">{cert.subject || '—'}</Field>
        <Field label="Issuer">{cert.issuer || '—'}</Field>
        <Field label="Serial number">
          <span className="font-mono text-xs">{cert.serial_number || '—'}</span>
        </Field>
        <Field label="SHA-256">
          <span className="font-mono text-xs">{formatFingerprint(cert)}</span>
        </Field>
        <Field label="DNS names">{cert.dns_names.length > 0 ? cert.dns_names.join(', ') : '—'}</Field>
        <Field label="Valid from">{formatDateTime(cert.not_before)}</Field>
        <Field label="Valid until">{formatDateTime(cert.not_after)}</Field>
        {cert.chain_not_after && (
          <Field label="Chain expires">
            {formatDateTime(cert.chain_not_after)}
            {intermediateExpiresFirst(cert) && cert.expiring_subject && (
              <span className="block text-xs text-slate-400">
                intermediate {commonName(cert.expiring_subject)} expires before this certificate
              </span>
            )}
          </Field>
        )}
        <Field label="First seen">{formatDateTime(cert.first_seen_at)}</Field>
        <Field label="Last seen">
          <RelativeTime value={cert.last_seen_at} />
        </Field>
      </dl>

      <section aria-labelledby="cert-monitors" className="space-y-2">
        <h3 id="cert-monitors" className="text-ui font-semibold text-white">
          Seen by {pluralize(cert.monitors.length, 'monitor')}
        </h3>
        <ul className="space-y-2">
          {cert.monitors.map((use) => (
            <li key={use.monitor.id} className="glass-well space-y-1 px-3 py-2 text-xs text-slate-400">
              <InventoryMonitorLink monitor={use.monitor} />
              <p>
                {locationsText(use.locations)}
                {use.certificates_in_use > 1 && ` · its locations see ${use.certificates_in_use} different certificates`}
              </p>
              <p>
                Warns {use.tls_min_days_valid ?? EXPIRY_WARN_DEFAULT_DAYS} days before expiry
                {use.tls_min_days_valid === undefined && ' (default; no tls_expiry alert configured)'}
              </p>
              {use.changed_at && use.previous && (
                <p>
                  Replaced {commonName(use.previous.subject) || 'a certificate'}
                  {use.previous.issuer && ` from ${commonName(use.previous.issuer)}`}
                  {use.previous.not_after && ` (valid until ${formatDate(use.previous.not_after)})`}{' '}
                  <RelativeTime value={use.changed_at} />
                </p>
              )}
            </li>
          ))}
        </ul>
      </section>

      <section aria-labelledby="cert-history" className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 id="cert-history" className="text-ui font-semibold text-white">Change history</h3>
          {cert.monitors.length > 1 && (
            <div role="group" aria-label="Monitor" className="flex flex-wrap gap-1.5">
              {cert.monitors.map((use) => (
                <FilterChip
                  key={use.monitor.id}
                  selected={historyMonitor === use.monitor.id}
                  onClick={() => setHistoryMonitor(use.monitor.id)}
                >
                  {use.monitor.name}
                </FilterChip>
              ))}
            </div>
          )}
        </div>
        {historyMonitor && <MonitorCertificateHistory key={historyMonitor} monitorId={historyMonitor} current={cert.fingerprint} />}
      </section>
    </Dialog>
  );
}

function MonitorCertificateHistory({ monitorId, current }: { monitorId: string; current: string }) {
  const load = useCallback(() => getMonitorCertificateHistory(monitorId), [monitorId]);
  const { data, loading, error } = useAsyncData<CertificateHistory | null>(load, null, 'Failed to load the certificate history');
  if (loading && !data) return <p className="text-sm text-slate-500" role="status">Loading history…</p>;
  if (error) return <p className="text-sm text-rose-300">{error}</p>;
  if (!data || data.items.length === 0) return <p className="text-sm text-slate-500">No certificates recorded.</p>;
  const warnDays = data.tls_min_days_valid ?? EXPIRY_WARN_DEFAULT_DAYS;
  return (
    <>
      <ol className="space-y-2">
        {data.items.map((entry) => (
          <li key={entry.fingerprint} className="glass-well space-y-0.5 px-3 py-2 text-xs text-slate-400">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium text-slate-200">{certificateTitle(entry)}</span>
              {entry.current && <Pill tone="success" size="xs">in use</Pill>}
              {entry.fingerprint === current && !entry.current && <Pill size="xs">this certificate</Pill>}
            </div>
            <p>
              {entry.issuer ? commonName(entry.issuer) : 'unknown issuer'} ·{' '}
              <span className={UPTIME_TONE_TEXT[certificateTone(entry, warnDays)]}>{expiryDaysLabel(entry.days_until_expiry)}</span>
            </p>
            <p>
              Seen {formatDateTime(entry.first_seen_at)} to {formatDateTime(entry.last_seen_at)}
              {entry.current && ` · ${locationsText(entry.locations)}`}
            </p>
          </li>
        ))}
      </ol>
      <p className="text-xs text-slate-500">
        Each monitor keeps its {data.history_cap} most recently seen certificates, those in use always.
      </p>
    </>
  );
}
