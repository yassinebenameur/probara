import assert from 'node:assert/strict';
import test from 'node:test';
import { buildUdpRequest, decodedEscapeLength, initialUdpFormState, validateUdpForm } from './monitor-form/udp';
import { buildNtpRequest, initialNtpFormState, validateNtpForm } from './monitor-form/ntp';
import { buildClonedMonitorInitialData } from './monitor-clone';
import { monitorTarget } from './monitor-utils';
import { monitorTypeBadge, monitorTypeLabel } from './monitor-type-labels';
import { serverFacts } from './monitor-server-facts';
import { formatClockOffset } from './format';
import { CLONED_SCHEDULE, CLONED_TAIL, DEFAULT_ALERTING, STORED_ALERTING, assertWire, cloneSource, storedMonitor } from './monitor-form/testing';
import type { CheckResult, Monitor } from './types';

// UdpForm's and NtpForm's payloads. Neither type has secrets. UDP sends the
// payload field of the selected mode only and always sends read_limit_bytes;
// NTP always sends its port and the bounds only when set.

const NEW_ENVELOPE = { interval_seconds: 60, timeout_seconds: 10, enabled: true } as const;
const NEW_TAIL = { depends_on_ids: [], location_ids: [], location_quorum: 1 } as const;
const STORED_ENVELOPE = { interval_seconds: 120, timeout_seconds: 15, enabled: false } as const;
const STORED_TAIL = {
  tags: ['prod', 'edge'],
  depends_on_ids: ['dep-1'],
  location_ids: ['loc-a', 'loc-b', 'loc-c'],
  location_quorum: 2,
} as const;

test('udp: create from defaults', () => {
  const defaults = initialUdpFormState();
  assert.equal(defaults.port, 0); // required: the form asks for one
  assert.equal(defaults.payload_mode, 'text');
  const form = { ...defaults, name: 'Echo', host: ' echo.internal ', port: 7, send: 'ping\\r\\n', expect: 'ping' };
  assert.deepEqual(validateUdpForm(form), {});
  assertWire(buildUdpRequest(form), {
    name: 'Echo',
    type: 'udp',
    config: { host: 'echo.internal', port: 7, send: 'ping\\r\\n', expect: 'ping', read_limit_bytes: 1024 },
    ...NEW_ENVELOPE,
    ...DEFAULT_ALERTING,
    ...NEW_TAIL,
  });
});

test('udp: create from a filled form; only the selected payload mode rides', () => {
  const form = {
    ...initialUdpFormState(),
    name: 'Game query',
    host: 'game.example.com',
    port: 27015,
    payload_mode: 'hex' as const,
    send: 'left over from text mode',
    send_hex: ' ff ff ff ff 54 ',
    expect: ' \\xff',
    expect_regex: '^\\xff{4}I',
    read_limit_bytes: 512,
    tags: 'games, edge',
    location_ids: ['loc-a'],
  };
  assert.deepEqual(validateUdpForm(form), {});
  assertWire(buildUdpRequest(form), {
    name: 'Game query',
    type: 'udp',
    config: {
      host: 'game.example.com',
      port: 27015,
      send_hex: 'ff ff ff ff 54',
      expect: ' \\xff',
      expect_regex: '^\\xff{4}I',
      read_limit_bytes: 512,
    },
    ...NEW_ENVELOPE,
    ...DEFAULT_ALERTING,
    tags: ['games', 'edge'],
    depends_on_ids: [],
    location_ids: ['loc-a'],
    location_quorum: 1,
  });
  // Back in text mode the hex digits stay behind.
  assertWire(buildUdpRequest({ ...form, payload_mode: 'text' }).config, {
    host: 'game.example.com',
    port: 27015,
    send: 'left over from text mode',
    expect: ' \\xff',
    expect_regex: '^\\xff{4}I',
    read_limit_bytes: 512,
  });
});

test('udp: edit round trip keeps every field the form hydrates', () => {
  const config = { host: '10.0.0.5', port: 5000, send: '\\x00STATUS\\n', expect: 'OK', expect_regex: 'up \\d+', read_limit_bytes: 2048 };
  const form = initialUdpFormState(storedMonitor('udp', config));
  assert.equal(form.payload_mode, 'text');
  assertWire(buildUdpRequest(form), {
    name: 'Stored monitor',
    type: 'udp',
    config,
    ...STORED_ENVELOPE,
    ...STORED_ALERTING,
    ...STORED_TAIL,
  });
  const hex = initialUdpFormState(storedMonitor('udp', { host: 'h.example', port: 9, send_hex: '0001', expect_regex: '.' }));
  assert.equal(hex.payload_mode, 'hex');
  // A stored monitor without read_limit_bytes shows the API's default.
  assert.equal(hex.read_limit_bytes, 1024);
  assertWire(buildUdpRequest(hex).config, { host: 'h.example', port: 9, send_hex: '0001', expect_regex: '.', read_limit_bytes: 1024 });
});

test('udp: a clone keeps the config and the schedule, not the alerting', () => {
  const config = { host: 'h.example', port: 9, send: 'x', expect: 'y', read_limit_bytes: 64 };
  assertWire(buildUdpRequest(initialUdpFormState(undefined, cloneSource('udp', config))), {
    name: 'Source (copy)',
    type: 'udp',
    config,
    ...CLONED_SCHEDULE,
    ...DEFAULT_ALERTING,
    ...CLONED_TAIL,
  });
  assertWire(buildClonedMonitorInitialData(storedMonitor('udp', config)).config, config);
});

test('udp: client-side checks mirror the API', () => {
  const base = { ...initialUdpFormState(), name: 'n', host: 'h.example', port: 9, send: 'x', expect: 'y' };
  const errors = (overrides: Partial<typeof base>) => validateUdpForm({ ...base, ...overrides });
  assert.ok(errors({ host: ' ' }).host);
  assert.ok(errors({ port: 0 }).port);
  assert.ok(errors({ port: 70000 }).port);
  assert.ok(errors({ send: '' }).send);
  assert.equal(errors({ send: '\\q' }).send, 'Unknown escape \\q: use \\\\ \\n \\r \\t \\0 or \\xHH');
  assert.ok(errors({ send: 'ab\\' }).send);
  assert.ok(errors({ send: '\\x4' }).send);
  assert.ok(errors({ payload_mode: 'hex', send_hex: '' }).send_hex);
  assert.ok(errors({ payload_mode: 'hex', send_hex: 'abc' }).send_hex);
  assert.ok(errors({ payload_mode: 'hex', send_hex: 'zz' }).send_hex);
  assert.deepEqual(errors({ payload_mode: 'hex', send_hex: 'de AD' }), {});
  assert.ok(errors({ send: 'x'.repeat(4097) }).send);
  // A silent port proves nothing: one expectation is required.
  assert.ok(errors({ expect: '', expect_regex: '' }).expect);
  assert.deepEqual(errors({ expect: '', expect_regex: '.' }), {});
  assert.ok(errors({ expect: '\\z' }).expect);
  // The pattern matches bytes: non-ASCII is written \\xHH.
  assert.ok(errors({ expect_regex: 'é' }).expect_regex);
  assert.equal(errors({ expect_regex: '^\\xff{4}I' }).expect_regex, undefined);
  assert.ok(errors({ read_limit_bytes: 0 }).read_limit_bytes);
  assert.ok(errors({ read_limit_bytes: 4097 }).read_limit_bytes);
  assert.ok(errors({ interval_seconds: 30, timeout_seconds: 30 }).timeout_seconds);
});

test('udp: escaped payload length counts decoded bytes', () => {
  assert.deepEqual(decodedEscapeLength('\\x00\\r\\nab\\\\'), { bytes: 6 });
  assert.deepEqual(decodedEscapeLength('é😀'), { bytes: 6 });
  assert.ok('error' in decodedEscapeLength('\\'));
});

test('ntp: create from defaults', () => {
  const defaults = initialNtpFormState();
  assert.equal(defaults.port, 123);
  const form = { ...defaults, name: 'Time', host: ' time.example.com ' };
  assert.deepEqual(validateNtpForm(form), {});
  assertWire(buildNtpRequest(form), {
    name: 'Time',
    type: 'ntp',
    config: { host: 'time.example.com', port: 123 },
    ...NEW_ENVELOPE,
    ...DEFAULT_ALERTING,
    ...NEW_TAIL,
  });
});

test('ntp: create from a filled form', () => {
  const form = { ...initialNtpFormState(), name: 'Office', host: '10.0.0.1', port: 1123, max_offset_ms: ' 100 ', max_stratum: '3' };
  assert.deepEqual(validateNtpForm(form), {});
  assertWire(buildNtpRequest(form).config, { host: '10.0.0.1', port: 1123, max_offset_ms: 100, max_stratum: 3 });
});

test('ntp: edit round trip keeps every field the form hydrates', () => {
  const config = { host: 'time.example.com', port: 1123, max_offset_ms: 250, max_stratum: 2 };
  assertWire(buildNtpRequest(initialNtpFormState(storedMonitor('ntp', config))), {
    name: 'Stored monitor',
    type: 'ntp',
    config,
    ...STORED_ENVELOPE,
    ...STORED_ALERTING,
    ...STORED_TAIL,
  });
  // A stored monitor without a port shows, and saves, the default.
  assertWire(buildNtpRequest(initialNtpFormState(storedMonitor('ntp', { host: 'pool.ntp.org' }))).config, { host: 'pool.ntp.org', port: 123 });
});

test('ntp: a clone keeps the config and the schedule, not the alerting', () => {
  const config = { host: 'time.example.com', port: 123, max_stratum: 4 };
  assertWire(buildNtpRequest(initialNtpFormState(undefined, cloneSource('ntp', config))), {
    name: 'Source (copy)',
    type: 'ntp',
    config,
    ...CLONED_SCHEDULE,
    ...DEFAULT_ALERTING,
    ...CLONED_TAIL,
  });
  assertWire(buildClonedMonitorInitialData(storedMonitor('ntp', config)).config, config);
});

test('ntp: client-side checks mirror the API', () => {
  const base = { ...initialNtpFormState(), name: 'n', host: 'time.example.com' };
  const errors = (overrides: Partial<typeof base>) => validateNtpForm({ ...base, ...overrides });
  assert.ok(errors({ host: '' }).host);
  assert.ok(errors({ port: 0 }).port);
  assert.ok(errors({ max_offset_ms: '0' }).max_offset_ms);
  assert.ok(errors({ max_offset_ms: '1.5' }).max_offset_ms);
  assert.ok(errors({ max_offset_ms: '86400001' }).max_offset_ms);
  assert.equal(errors({ max_offset_ms: '86400000' }).max_offset_ms, undefined);
  assert.ok(errors({ max_stratum: '0' }).max_stratum);
  assert.ok(errors({ max_stratum: '16' }).max_stratum);
  assert.equal(errors({ max_stratum: '15' }).max_stratum, undefined);
});

test('udp and ntp: labels, badges and list targets', () => {
  assert.equal(monitorTypeLabel('udp'), 'UDP');
  assert.equal(monitorTypeBadge('udp'), 'UDP');
  assert.equal(monitorTypeLabel('ntp'), 'NTP');
  assert.equal(monitorTypeBadge('ntp'), 'NTP');
  assert.equal(monitorTarget({ type: 'udp', config: { host: 'game.example.com', port: 27015 } }), 'game.example.com:27015');
  assert.equal(monitorTarget({ type: 'ntp', config: { host: 'time.example.com', port: 123 } }), 'time.example.com');
  assert.equal(monitorTarget({ type: 'ntp', config: { host: 'time.example.com' } }), 'time.example.com');
  assert.equal(monitorTarget({ type: 'ntp', config: { host: 'time.example.com', port: 1123 } }), 'time.example.com:1123');
});

const result = (metrics: CheckResult['metrics_data']): CheckResult => ({ id: 'r1', status: 'success', metrics_data: metrics, created_at: '2026-12-11T00:00:00Z' });

test('udp and ntp: server panel facts', () => {
  const udp = storedMonitor('udp', { host: 'h.example', port: 9, send: 'x', expect: 'y' }) as Monitor;
  assert.deepEqual(serverFacts(udp, [result({ udp: { response_bytes: 4, response_excerpt: 'OK\\r\\n', matched: true } })]), [
    { key: 'reply', label: 'Last reply', value: '4 bytes: OK\\r\\n', tone: undefined },
  ]);
  assert.deepEqual(serverFacts(udp, [result({ udp: { response_bytes: 0, matched: false } })]), [
    { key: 'reply', label: 'Last reply', value: 'none', tone: 'warning' },
  ]);

  const ntp = storedMonitor('ntp', { host: 'time.example.com', max_offset_ms: 100, max_stratum: 2 }) as Monitor;
  const facts = serverFacts(ntp, [
    result({ ntp: { offset_ms: -152.4, delay_ms: 3.21, stratum: 3, reference_id: '192.0.2.1', leap: 0, version: 4 } }),
  ]);
  assert.deepEqual(facts, [
    { key: 'offset', label: 'Clock offset', value: '-152 ms', tone: 'warning' },
    { key: 'delay', label: 'Round trip', value: '3.2 ms' },
    { key: 'stratum', label: 'Stratum', value: '3 · 192.0.2.1', tone: 'warning' },
  ]);
});

test('ntp: a refused reply shows no offset or delay, not a false zero', () => {
  const ntp = storedMonitor('ntp', { host: 'time.example.com', max_offset_ms: 100 }) as Monitor;
  assert.deepEqual(serverFacts(ntp, [result({ ntp: { stratum: 0, reference_id: 'RATE', leap: 0, version: 4 } })]), [
    { key: 'offset', label: 'Clock offset', value: '—', tone: undefined },
    { key: 'delay', label: 'Round trip', value: '—' },
    { key: 'stratum', label: 'Stratum', value: 'kiss-of-death (RATE)', tone: 'warning' },
  ]);
});

test('formatClockOffset is always signed', () => {
  assert.equal(formatClockOffset(0.42), '+0.4 ms');
  assert.equal(formatClockOffset(-2.06), '-2.1 ms');
  assert.equal(formatClockOffset(1500), '+1.5 s');
  assert.equal(formatClockOffset(undefined), '—');
});
