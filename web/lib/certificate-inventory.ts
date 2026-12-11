import { pluralize } from './format';
import { domainExpiryState, type DomainExpiryState } from './domain-expiry';
import { EXPIRY_WARN_DEFAULT_DAYS, expiryDaysTone, type UptimeTone } from './status-tones';
import { commonName } from './tls-cert';
import type {
  DomainRegistration,
  InventoryCertificate,
  InventoryCertificateFields,
  InventoryLocation,
} from './types';

// View helpers for the certificate and domain inventory (/certificates).
// The API (Go shared/certinventory) already groups, filters and computes
// days left; these only word and tone what it returns.

/**
 * The filter chips' windows: Go certinventory.ExpiringSoonDays and
 * ChangedRecentlyDays, the same windows the API's summary counts.
 */
export const EXPIRING_SOON_DAYS = 30;
export const CHANGED_RECENTLY_DAYS = 7;

/** The inventory page, optionally on a tab and pre-filtered. */
export const CERTIFICATES_PATH = '/certificates';

/** Link to the inventory filtered to one monitor's certificates. */
export function inventoryLinkForMonitor(monitorId: string): string {
  return `${CERTIFICATES_PATH}?monitor_id=${encodeURIComponent(monitorId)}`;
}

/**
 * The warning window a certificate is judged against: the strictest
 * (largest) tls_min_days_valid among the monitors that see it, else the
 * default, so it warns as soon as any of its monitors' alerts would.
 */
export function certificateWarnDays(cert: Pick<InventoryCertificate, 'monitors'>): number {
  let warn: number | undefined;
  for (const use of cert.monitors) {
    if (use.tls_min_days_valid !== undefined && (warn === undefined || use.tls_min_days_valid > warn)) {
      warn = use.tls_min_days_valid;
    }
  }
  return warn ?? EXPIRY_WARN_DEFAULT_DAYS;
}

export function certificateTone(cert: InventoryCertificateFields, warnDays: number): UptimeTone {
  return expiryDaysTone(cert.days_until_expiry, warnDays);
}

/** `expires in 12 days`, `expires today`, `expired 3 days ago`; `no expiry recorded` without one. */
export function expiryDaysLabel(days: number | null | undefined): string {
  if (days === null || days === undefined || !Number.isFinite(days)) return 'no expiry recorded';
  if (days < 0) return `expired ${pluralize(-days, 'day')} ago`;
  if (days === 0) return 'expires today';
  return `expires in ${pluralize(days, 'day')}`;
}

/** An intermediate expires before the server's own certificate. */
export function intermediateExpiresFirst(cert: InventoryCertificateFields): boolean {
  return Boolean(cert.expiring_subject && cert.expiring_subject !== cert.subject);
}

/** The row's title: the subject's CN, else the first DNS name, else the subject. */
export function certificateTitle(cert: InventoryCertificateFields): string {
  const cn = cert.subject ? commonName(cert.subject) : '';
  return cn || cert.dns_names[0] || cert.subject || 'Unnamed certificate';
}

/** DNS names besides the title, which the row counts as `+N names`. */
export function otherNames(cert: InventoryCertificateFields): string[] {
  const title = certificateTitle(cert).toLowerCase();
  return cert.dns_names.filter((name) => name.toLowerCase() !== title);
}

/**
 * A SHA-256 fingerprint as colon-separated upper-case pairs. An issuer +
 * serial identity (from a worker that predates fingerprints) has none to
 * show, so it reads as that.
 */
export function formatFingerprint(cert: Pick<InventoryCertificateFields, 'fingerprint' | 'fingerprint_derived'>): string {
  if (cert.fingerprint_derived) return 'not recorded (identified by issuer and serial number)';
  return (cert.fingerprint.toUpperCase().match(/.{1,2}/g) ?? []).join(':');
}

/** A location's display name; the default fleet has no id. */
export function locationLabel(location: InventoryLocation): string {
  return location.id === null ? 'Default fleet' : location.name;
}

/**
 * When a monitor's locations see different certificates, the row says how
 * many locations see this one (`seen by 2 locations`); empty when every
 * location of its monitors agrees.
 */
export function locationsDisagreeHint(cert: Pick<InventoryCertificate, 'monitors' | 'location_count'>): string {
  if (!cert.monitors.some((use) => use.certificates_in_use > 1)) return '';
  return `seen by ${pluralize(cert.location_count, 'location')}`;
}

/** The tiles' and filters' windows, as the API reports them. */
export interface CertificateFilterState {
  q: string;
  expiringSoon: boolean;
  changedRecently: boolean;
  /** One monitor's certificates (the monitor page links here with it); '' for all. */
  monitorId: string;
}

export const NO_CERTIFICATE_FILTER: CertificateFilterState = { q: '', expiringSoon: false, changedRecently: false, monitorId: '' };

export function hasCertificateFilter(f: CertificateFilterState): boolean {
  return f.q.trim() !== '' || f.expiringSoon || f.changedRecently || f.monitorId !== '';
}

/** Reads `?q=`, `?expiring=1`, `?changed=1` and `?monitor_id=` (the page's deep links). */
export function parseCertificateFilter(params: URLSearchParams): CertificateFilterState {
  return {
    q: params.get('q') ?? '',
    expiringSoon: params.get('expiring') === '1',
    changedRecently: params.get('changed') === '1',
    monitorId: (params.get('monitor_id') ?? '').trim(),
  };
}

/** Writes the filter back into `params`, leaving its other keys (`tab`) alone. */
export function formatCertificateFilter(f: CertificateFilterState, params: URLSearchParams): URLSearchParams {
  const next = new URLSearchParams(params);
  const set = (key: string, value: string | null) => (value ? next.set(key, value) : next.delete(key));
  set('q', f.q.trim() || null);
  set('expiring', f.expiringSoon ? '1' : null);
  set('changed', f.changedRecently ? '1' : null);
  set('monitor_id', f.monitorId || null);
  return next;
}

/** The domain row's headline and tone, by the domain monitor's own rules. */
export function domainRegistrationState(d: DomainRegistration, now: Date = new Date()): DomainExpiryState {
  // The inventory keeps whether the last check found the name registered,
  // not whether both sources confirmed it, so it never claims more.
  if (d.registered === false) return { headline: 'reported as not registered', tone: 'bad' };
  return domainExpiryState(
    {
      domain: d.domain,
      expires_at: d.expires_at,
      registered: d.registered,
      unknown_reason: d.unknown_reason,
      no_expiry_published: d.no_expiry_published,
      renewal_grace: d.renewal_grace,
      on_hold: d.on_hold,
    },
    d.min_days_valid ?? EXPIRY_WARN_DEFAULT_DAYS,
    now
  );
}

/**
 * Whether the registration was renewed: the expiry moved later. A move
 * earlier (a correction, a transfer) is not a renewal.
 */
export function domainRenewed(d: DomainRegistration): boolean {
  if (!d.previous_expires_at || !d.expires_at) return false;
  return new Date(d.expires_at).getTime() > new Date(d.previous_expires_at).getTime();
}
