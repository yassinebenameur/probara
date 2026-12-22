import assert from 'node:assert/strict';
import test from 'node:test';
import {
  MAIL_TYPE_META,
  buildMailRequest,
  initialMailFormState,
  mailDefaultPort,
  storedMailPassword,
  validateMailForm,
  type MailMonitorType,
} from './monitor-form/mail';
import { buildClonedMonitorInitialData } from './monitor-clone';
import { monitorTargetLabel } from './monitor-utils';
import {
  CLONED_SCHEDULE,
  CLONED_TAIL,
  DEFAULT_ALERTING,
  STORED_ALERTING,
  assertWire,
  cloneSource,
  storedMonitor,
} from './monitor-form/testing';
import { MASKED_SECRET } from './types';
import type { SMTPMonitorConfig } from './types';

// smtp, imap and pop3 share MailForm; every payload is pinned per type.
// password is the secret: "***" keeps it, "" clears it, a value replaces it.

const NEW_ENVELOPE = { interval_seconds: 60, timeout_seconds: 10, enabled: true } as const;
const NEW_TAIL = { tags: [], depends_on_ids: [], location_ids: [], location_quorum: 1 } as const;
const STORED_ENVELOPE = { interval_seconds: 120, timeout_seconds: 15, enabled: false } as const;
const STORED_TAIL = {
  tags: ['prod', 'edge'],
  depends_on_ids: ['dep-1'],
  location_ids: ['loc-a', 'loc-b', 'loc-c'],
  location_quorum: 2,
} as const;

const TYPES: MailMonitorType[] = ['smtp', 'imap', 'pop3'];

test('mail: default ports and security per type', () => {
  assert.deepEqual(
    TYPES.map((t) => [mailDefaultPort(t, 'none'), mailDefaultPort(t, 'starttls'), mailDefaultPort(t, 'tls')]),
    [
      [25, 587, 465],
      [143, 143, 993],
      [110, 110, 995],
    ]
  );
  assert.equal(mailDefaultPort('imap', undefined), 143);
  assert.deepEqual(TYPES.map((t) => initialMailFormState(t).security), ['starttls', 'tls', 'tls']);
  assert.equal(MAIL_TYPE_META.pop3.startTLSVerb, 'STLS');
  assert.deepEqual(TYPES.map((t) => monitorTargetLabel(t)), ['server', 'server', 'server']);
});

for (const type of TYPES) {
  const security = MAIL_TYPE_META[type].defaultSecurity;

  test(`${type}: create from defaults`, () => {
    const form = { ...initialMailFormState(type), name: 'Mail', host: ' mail.example.com ' };
    assert.deepEqual(validateMailForm(type, form, false), {});
    assertWire(buildMailRequest(type, form), {
      name: 'Mail',
      type,
      config: { host: 'mail.example.com', security },
      ...NEW_ENVELOPE,
      ...DEFAULT_ALERTING,
      ...NEW_TAIL,
    });
  });

  test(`${type}: create from a filled form`, () => {
    const form = {
      ...initialMailFormState(type),
      name: 'Mail',
      host: 'mail.example.com',
      port: '2525',
      security: 'starttls' as const,
      tls_skip_verify: true,
      tls_server_name: ' mx.example.com ',
      tls_min_days_valid: ' 14 ',
      username: ' probe@example.com ',
      password: 'pw',
      allow_plaintext_auth: true, // dropped: not security none
      ehlo_name: ' probe.example.com ',
      expect_banner: ' ESMTP ',
      interval_seconds: 300,
      timeout_seconds: 20,
      tags: 'mail, edge',
      location_ids: ['loc-a', 'loc-b'],
      location_quorum: 2,
    };
    assert.deepEqual(validateMailForm(type, form, false), {});
    const smtpOnly = type === 'smtp' ? { ehlo_name: 'probe.example.com', expect_banner: 'ESMTP' } : {};
    assertWire(buildMailRequest(type, form), {
      name: 'Mail',
      type,
      config: {
        host: 'mail.example.com',
        port: 2525,
        security: 'starttls',
        tls_skip_verify: true,
        tls_server_name: 'mx.example.com',
        tls_min_days_valid: 14,
        username: 'probe@example.com',
        password: 'pw',
        ...smtpOnly,
      },
      interval_seconds: 300,
      timeout_seconds: 20,
      enabled: true,
      ...DEFAULT_ALERTING,
      tags: ['mail', 'edge'],
      depends_on_ids: [],
      location_ids: ['loc-a', 'loc-b'],
      location_quorum: 2,
    });
  });

  test(`${type}: TLS fields never ride a cleartext config; a plaintext login needs the opt-in`, () => {
    const form = {
      ...initialMailFormState(type),
      name: 'Mail',
      host: 'mail.example.com',
      security: 'none' as const,
      tls_skip_verify: true,
      tls_server_name: 'x.example.com',
      tls_min_days_valid: '14',
      username: 'probe',
      password: 'pw',
    };
    assert.equal(validateMailForm(type, form, false).security, 'A login needs STARTTLS or TLS, or allow a plaintext login below');
    const allowed = { ...form, allow_plaintext_auth: true };
    assert.deepEqual(validateMailForm(type, allowed, false), {});
    assertWire(buildMailRequest(type, allowed).config, {
      host: 'mail.example.com',
      security: 'none',
      username: 'probe',
      password: 'pw',
      allow_plaintext_auth: true,
    });
  });

  // Every field the form hydrates, stored with the masked password.
  const storedConfig: SMTPMonitorConfig = {
    host: 'mail.internal',
    port: 2465,
    security: 'tls',
    tls_skip_verify: true,
    tls_server_name: 'mail.example.com',
    tls_min_days_valid: 21,
    username: 'probe',
    password: MASKED_SECRET,
    ...(type === 'smtp' ? { ehlo_name: 'probe.example.com', expect_banner: 'Postfix' } : {}),
  };

  test(`${type}: edit round trip keeps the stored password`, () => {
    const monitor = storedMonitor(type, storedConfig);
    assert.equal(storedMailPassword(type, monitor), true);
    const form = initialMailFormState(type, monitor);
    assert.equal(form.password, '');
    assert.deepEqual(validateMailForm(type, form, true), {});
    assertWire(buildMailRequest(type, form, true, false), {
      name: 'Stored monitor',
      type,
      config: storedConfig,
      ...STORED_ENVELOPE,
      ...STORED_ALERTING,
      ...STORED_TAIL,
    });
  });

  test(`${type}: secret clear vs keep vs replace`, () => {
    const monitor = storedMonitor(type, storedConfig);
    const form = initialMailFormState(type, monitor);
    const config = (stored: boolean, cleared: boolean, f = form) =>
      buildMailRequest(type, f, stored, cleared).config as SMTPMonitorConfig;
    // Keep: untouched input submits the mask.
    assert.equal(config(true, false).password, MASKED_SECRET);
    // Replace: a typed value wins.
    assert.equal(config(true, false, { ...form, password: 'rotated' }).password, 'rotated');
    // Clear with the username kept: "" goes out, and the form asks for one.
    assert.equal(config(true, true).password, '');
    assert.equal(validateMailForm(type, form, false).password, 'Password is required when a username is set');
    // Dropping the login clears the stored password with "".
    const noLogin = config(true, false, { ...form, username: '' });
    assert.equal(noLogin.password, '');
    assert.equal(noLogin.username, undefined);
    // Nothing stored, nothing typed: no password key at all.
    assert.equal('password' in config(false, false, { ...form, username: '' }), false);
  });

  test(`${type}: a clone takes config, schedule, tags and locations, never the password`, () => {
    const clone = buildClonedMonitorInitialData(storedMonitor(type, storedConfig));
    assert.ok(!JSON.stringify(clone).includes(MASKED_SECRET));
    const form = initialMailFormState(type, undefined, clone);
    assert.equal(storedMailPassword(type, undefined), false);
    assert.equal(validateMailForm(type, form, false).password, 'Password is required when a username is set');

    const initialData = cloneSource(type, { ...storedConfig, password: undefined });
    const cloned = { ...initialMailFormState(type, undefined, initialData), password: 'pw' };
    assertWire(buildMailRequest(type, cloned), {
      name: 'Source (copy)',
      type,
      config: { ...storedConfig, password: 'pw' },
      ...CLONED_SCHEDULE,
      ...DEFAULT_ALERTING,
      ...CLONED_TAIL,
    });
  });
}

test('mail: client validation mirrors the API', () => {
  const base = { ...initialMailFormState('smtp'), name: 'Mail', host: 'mx.example.com' };
  assert.deepEqual(validateMailForm('smtp', { ...base, host: '' }, false), { host: 'Host is required' });
  assert.deepEqual(validateMailForm('smtp', { ...base, host: 'smtp://mx' }, false), {
    host: 'Enter a hostname or IP address, without scheme, user or path',
  });
  assert.deepEqual(validateMailForm('smtp', { ...base, port: '70000' }, false), { port: 'Port must be between 1 and 65535' });
  assert.deepEqual(validateMailForm('smtp', { ...base, password: 'pw' }, false), { username: 'Username is required with a password' });
  assert.deepEqual(validateMailForm('smtp', { ...base, ehlo_name: 'a b' }, false), {
    ehlo_name: 'Must be a hostname or an address literal such as [192.0.2.1]',
  });
  // EHLO name and banner are smtp-only: other types ignore them.
  assert.deepEqual(validateMailForm('imap', { ...base, ehlo_name: 'a b' }, false), {});
  assert.deepEqual(validateMailForm('smtp', { ...base, tls_min_days_valid: '-1' }, false), {
    tls_min_days_valid: 'Must be a whole number of days, 0 or more',
  });
  assert.deepEqual(validateMailForm('smtp', { ...base, timeout_seconds: 60 }, false), {
    timeout_seconds: 'Timeout must be less than interval',
  });
});
