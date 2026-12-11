import assert from 'node:assert/strict';
import test from 'node:test';
import {
  certificateTitle,
  certificateTone,
  certificateWarnDays,
  domainRegistrationState,
  domainRenewed,
  expiryDaysLabel,
  formatCertificateFilter,
  formatFingerprint,
  hasCertificateFilter,
  intermediateExpiresFirst,
  inventoryLinkForMonitor,
  locationLabel,
  locationsDisagreeHint,
  otherNames,
  parseCertificateFilter,
} from './certificate-inventory';
import { EXPIRY_WARN_DEFAULT_DAYS } from './status-tones';
import type { CertificateUse, DomainRegistration, InventoryCertificate } from './types';

const monitor = { id: 'm1', name: 'shop', type: 'http', state: 'up', enabled: true };

function monitorUse(partial: Partial<CertificateUse> = {}): CertificateUse {
  return {
    monitor,
    locations: [{ id: null, name: '' }],
    certificates_in_use: 1,
    first_seen_at: '2026-11-01T00:00:00Z',
    last_seen_at: '2026-12-01T00:00:00Z',
    ...partial,
  };
}

function cert(partial: Partial<InventoryCertificate> = {}): InventoryCertificate {
  return {
    fingerprint: 'abcdef01',
    fingerprint_derived: false,
    subject: 'CN=shop.example.com,O=Example',
    issuer: 'CN=Test CA',
    serial_number: '1',
    dns_names: ['shop.example.com', 'www.example.com'],
    first_seen_at: '2026-11-01T00:00:00Z',
    last_seen_at: '2026-12-01T00:00:00Z',
    monitors: [monitorUse()],
    location_count: 1,
    ...partial,
  };
}

test('certificateWarnDays takes the strictest monitor threshold, else the default', () => {
  assert.equal(certificateWarnDays(cert()), EXPIRY_WARN_DEFAULT_DAYS);
  assert.equal(certificateWarnDays(cert({ monitors: [monitorUse({ tls_min_days_valid: 7 }), monitorUse(), monitorUse({ tls_min_days_valid: 21 })] })), 21);
  assert.equal(certificateWarnDays(cert({ monitors: [monitorUse({ tls_min_days_valid: 0 })] })), 0);
});

test('certificateTone follows expiryDaysTone against the warning window', () => {
  assert.equal(certificateTone(cert({ days_until_expiry: -1 }), 30), 'bad');
  assert.equal(certificateTone(cert({ days_until_expiry: 29 }), 30), 'warn');
  assert.equal(certificateTone(cert({ days_until_expiry: 30 }), 30), 'good');
  assert.equal(certificateTone(cert(), 30), 'none');
});

test('expiryDaysLabel words past, present and future', () => {
  assert.equal(expiryDaysLabel(12), 'expires in 12 days');
  assert.equal(expiryDaysLabel(1), 'expires in 1 day');
  assert.equal(expiryDaysLabel(0), 'expires today');
  assert.equal(expiryDaysLabel(-3), 'expired 3 days ago');
  assert.equal(expiryDaysLabel(undefined), 'no expiry recorded');
});

test('title, other names and an intermediate that expires first', () => {
  const c = cert();
  assert.equal(certificateTitle(c), 'shop.example.com');
  assert.deepEqual(otherNames(c), ['www.example.com']);
  assert.equal(certificateTitle(cert({ subject: '', dns_names: ['a.example.com'] })), 'a.example.com');
  assert.equal(intermediateExpiresFirst(cert({ expiring_subject: 'CN=R3' })), true);
  assert.equal(intermediateExpiresFirst(cert({ expiring_subject: 'CN=shop.example.com,O=Example' })), false);
});

test('formatFingerprint groups hex pairs and admits a derived identity', () => {
  assert.equal(formatFingerprint(cert()), 'AB:CD:EF:01');
  assert.match(formatFingerprint(cert({ fingerprint: 'issuer-serial:00', fingerprint_derived: true })), /issuer and serial/);
});

test('locations: default fleet label and the disagreement hint', () => {
  assert.equal(locationLabel({ id: null, name: '' }), 'Default fleet');
  assert.equal(locationLabel({ id: 'l1', name: 'paris' }), 'paris');
  assert.equal(locationsDisagreeHint(cert()), '');
  assert.equal(locationsDisagreeHint(cert({ location_count: 2, monitors: [monitorUse({ certificates_in_use: 2 })] })), 'seen by 2 locations');
});

test('filter deep links round-trip and keep the tab', () => {
  const params = new URLSearchParams('tab=certificates&q=shop&expiring=1');
  const f = parseCertificateFilter(params);
  assert.deepEqual(f, { q: 'shop', expiringSoon: true, changedRecently: false, monitorId: '' });
  assert.equal(hasCertificateFilter(f), true);
  const next = formatCertificateFilter({ q: ' ', expiringSoon: false, changedRecently: true, monitorId: '' }, params);
  assert.equal(next.toString(), 'tab=certificates&changed=1');
  assert.equal(hasCertificateFilter(parseCertificateFilter(new URLSearchParams())), false);
  // The monitor page's link filters by id, never by a name search.
  const link = inventoryLinkForMonitor('0b6c1f7e-1c3a-4c38-9d2a-5f0e1e2a3b4c');
  assert.equal(link, '/certificates?monitor_id=0b6c1f7e-1c3a-4c38-9d2a-5f0e1e2a3b4c');
  const byMonitor = parseCertificateFilter(new URLSearchParams(link.split('?')[1]));
  assert.equal(byMonitor.monitorId, '0b6c1f7e-1c3a-4c38-9d2a-5f0e1e2a3b4c');
  assert.equal(hasCertificateFilter(byMonitor), true);
  assert.equal(formatCertificateFilter({ ...byMonitor, monitorId: '' }, new URLSearchParams(link.split('?')[1])).toString(), '');
});

function domain(partial: Partial<DomainRegistration> = {}): DomainRegistration {
  return {
    monitor: { ...monitor, type: 'domain' },
    domain: 'example.com',
    statuses: [],
    last_seen_at: '2026-12-01T00:00:00Z',
    ...partial,
  };
}

test('domainRegistrationState uses the monitor window and never over-claims', () => {
  const now = new Date('2026-12-01T00:00:00Z');
  assert.deepEqual(domainRegistrationState(domain({ expires_at: '2026-12-21T00:00:00Z' }), now), { headline: 'expires in 20 days', tone: 'warn' });
  assert.equal(domainRegistrationState(domain({ expires_at: '2026-12-21T00:00:00Z', min_days_valid: 14 }), now).tone, 'good');
  assert.equal(domainRegistrationState(domain({ registered: false }), now).headline, 'reported as not registered');
  const unknown = domainRegistrationState(domain({ unknown_reason: 'rate limited' }), now);
  assert.deepEqual(unknown, { headline: 'expiry unknown', tone: 'warn', reason: 'rate limited' });
});

test('domainRenewed only when the expiry moved later', () => {
  assert.equal(domainRenewed(domain()), false);
  assert.equal(domainRenewed(domain({ expires_at: '2028-01-01T00:00:00Z', previous_expires_at: '2027-01-01T00:00:00Z' })), true);
  assert.equal(domainRenewed(domain({ expires_at: '2026-01-01T00:00:00Z', previous_expires_at: '2027-01-01T00:00:00Z' })), false);
});
