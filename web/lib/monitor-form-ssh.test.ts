import assert from 'node:assert/strict';
import test from 'node:test';
import { buildClonedMonitorInitialData } from './monitor-clone';
import {
  SshFormState,
  buildSshRequest,
  initialSshFormState,
  latestObservedSshHostKey,
  normalizeSshFingerprint,
  sshFormErrors,
  sshPinUnavailableReason,
  storedSshSecrets,
} from './monitor-form/ssh';
import {
  CLONED_SCHEDULE,
  CLONED_TAIL,
  DEFAULT_ALERTING,
  STORED_ALERTING,
  assertWire,
  cloneSource,
  storedMonitor,
} from './monitor-form/testing';
import type { CheckResult, CreateMonitorRequest, Monitor, MonitorConfig } from './types';

// SshForm. password, private_key and private_key_passphrase are monitor
// secrets: the API serves "***", and on a submit absent or "***" keeps the
// stored value while "" clears it. The API refuses a password and a key
// together, so a method switch clears the other method's stored secret.

const NEW_ENVELOPE = { interval_seconds: 60, timeout_seconds: 10, enabled: true } as const;
const NEW_TAIL = { depends_on_ids: [], location_ids: [], location_quorum: 1 } as const;
const STORED_ENVELOPE = { interval_seconds: 120, timeout_seconds: 15, enabled: false } as const;
const STORED_TAIL = {
  tags: ['prod', 'edge'],
  depends_on_ids: ['dep-1'],
  location_ids: ['loc-a', 'loc-b', 'loc-c'],
  location_quorum: 2,
} as const;

const FP = 'SHA256:nThbg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8';
const KEY = '-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----';

/** What an edit of `monitor` submits after `editForm` changes the hydrated form. */
function edit(monitor: Monitor, editForm: (form: SshFormState) => SshFormState = (form) => form): CreateMonitorRequest {
  return buildSshRequest(editForm(initialSshFormState(monitor)), storedSshSecrets(monitor));
}

const NONE = storedSshSecrets();

// --- create -------------------------------------------------------------------

test('ssh: create from defaults is a key exchange on port 22', () => {
  const form = { ...initialSshFormState(), name: 'Bastion', host: ' bastion.internal ' };
  assert.equal(form.credential_mode, 'none');
  assertWire(buildSshRequest(form, NONE), {
    name: 'Bastion',
    type: 'ssh',
    config: { host: 'bastion.internal', port: 22 },
    ...NEW_ENVELOPE,
    ...DEFAULT_ALERTING,
    ...NEW_TAIL,
  });
});

test('ssh: create with a password login and a pinned key', () => {
  const form = {
    ...initialSshFormState(),
    name: 'Bastion',
    host: 'bastion.internal',
    port: 2222,
    // Bare base64 as some tools print it: the form adds the prefix.
    host_key_sha256: ` ${FP.slice(7)} `,
    credential_mode: 'password' as const,
    username: ' monitor ',
    password: ' pw with spaces ',
    tags: 'ssh',
  };
  assert.deepEqual(sshFormErrors(form, NONE), {});
  assertWire(buildSshRequest(form, NONE), {
    name: 'Bastion',
    type: 'ssh',
    config: { host: 'bastion.internal', port: 2222, host_key_sha256: FP, username: 'monitor', password: ' pw with spaces ' },
    ...NEW_ENVELOPE,
    ...DEFAULT_ALERTING,
    tags: ['ssh'],
    ...NEW_TAIL,
  });
});

test('ssh: create with a private key and passphrase', () => {
  const form = {
    ...initialSshFormState(),
    name: 'Bastion',
    host: 'bastion.internal',
    credential_mode: 'key' as const,
    username: 'monitor',
    private_key: `\n${KEY}\n`,
    private_key_passphrase: 'phrase',
    // Typed before switching to key: never sent.
    password: 'stale',
  };
  assertWire(buildSshRequest(form, NONE).config, {
    host: 'bastion.internal',
    port: 22,
    username: 'monitor',
    private_key: KEY,
    private_key_passphrase: 'phrase',
  });
});

test('ssh: "No login" never sends a username or secret typed before the switch', () => {
  const form = { ...initialSshFormState(), host: 'b', credential_mode: 'none' as const, username: 'u', password: 'pw', private_key: KEY };
  assertWire(buildSshRequest(form, NONE).config, { host: 'b', port: 22 });
});

test('ssh: form errors mirror the API', () => {
  const base = { ...initialSshFormState(), host: 'b' };
  assert.deepEqual(sshFormErrors({ ...base, host_key_sha256: 'MD5:aa:bb' }, NONE), {
    host_key_sha256: 'Must be an SHA256 fingerprint, as ssh-keygen -lf prints it (SHA256:…)',
  });
  assert.deepEqual(Object.keys(sshFormErrors({ ...base, credential_mode: 'password' }, NONE)), ['username', 'password']);
  assert.deepEqual(Object.keys(sshFormErrors({ ...base, credential_mode: 'key', username: 'u' }, NONE)), ['private_key']);
  assert.deepEqual(Object.keys(sshFormErrors({ ...base, credential_mode: 'key', username: 'u', private_key: 'ssh-ed25519 AAAA' }, NONE)), [
    'private_key',
  ]);
  // A stored secret satisfies the requirement.
  const stored = { password: true, privateKey: true, passphrase: false };
  assert.deepEqual(sshFormErrors({ ...base, credential_mode: 'password', username: 'u' }, stored), {});
  assert.deepEqual(sshFormErrors({ ...base, credential_mode: 'key', username: 'u' }, stored), {});
});

test('ssh: fingerprint normalization', () => {
  assert.equal(normalizeSshFingerprint(''), '');
  assert.equal(normalizeSshFingerprint(FP), FP);
  assert.equal(normalizeSshFingerprint(`sha256:${FP.slice(7)}`), FP);
  assert.equal(normalizeSshFingerprint(FP.slice(7)), FP);
});

// --- edit ---------------------------------------------------------------------

const keyMonitor = () =>
  storedMonitor('ssh', {
    host: 'bastion.internal',
    port: 2222,
    host_key_sha256: FP,
    username: 'monitor',
    private_key: '***',
    private_key_passphrase: '***',
  } as MonitorConfig);

const passwordMonitor = () =>
  storedMonitor('ssh', { host: 'bastion.internal', port: 22, username: 'monitor', password: '***' } as MonitorConfig);

test('ssh: edit round trip of a key monitor submits stored secrets back as "***"', () => {
  assert.equal(initialSshFormState(keyMonitor()).credential_mode, 'key');
  assertWire(edit(keyMonitor()), {
    name: 'Stored monitor',
    type: 'ssh',
    config: {
      host: 'bastion.internal',
      port: 2222,
      host_key_sha256: FP,
      username: 'monitor',
      private_key: '***',
      private_key_passphrase: '***',
    },
    ...STORED_ENVELOPE,
    ...STORED_ALERTING,
    ...STORED_TAIL,
  });
});

test('ssh: edit round trip of a password monitor', () => {
  assert.equal(initialSshFormState(passwordMonitor()).credential_mode, 'password');
  assertWire(edit(passwordMonitor()).config, { host: 'bastion.internal', port: 22, username: 'monitor', password: '***' });
});

test('ssh: a typed secret replaces the stored one', () => {
  assert.equal((edit(passwordMonitor(), (f) => ({ ...f, password: 'new' })).config as { password?: string }).password, 'new');
  const rekeyed = edit(keyMonitor(), (f) => ({ ...f, private_key: KEY, private_key_passphrase: 'new-phrase' })).config;
  assertWire(rekeyed, {
    host: 'bastion.internal',
    port: 2222,
    host_key_sha256: FP,
    username: 'monitor',
    private_key: KEY,
    private_key_passphrase: 'new-phrase',
  });
});

test('ssh: a new key pasted with a blank passphrase clears the stored passphrase with ""', () => {
  // The stored passphrase belonged to the old key; kept, it would be paired
  // with an unencrypted key it cannot decrypt.
  assertWire(edit(keyMonitor(), (f) => ({ ...f, private_key: KEY })).config, {
    host: 'bastion.internal',
    port: 2222,
    host_key_sha256: FP,
    username: 'monitor',
    private_key: KEY,
    private_key_passphrase: '',
  });
  // Untouched key: the stored passphrase is kept.
  assert.equal((edit(keyMonitor()).config as { private_key_passphrase?: string }).private_key_passphrase, '***');
});

test('ssh: "Clear" on the stored passphrase submits ""', () => {
  const config = edit(keyMonitor(), (f) => ({ ...f, passphrase_cleared: true })).config;
  assert.equal((config as { private_key_passphrase?: string }).private_key_passphrase, '');
  assert.equal((config as { private_key?: string }).private_key, '***');
});

test('ssh: switching key to password clears the stored key and passphrase with ""', () => {
  const config = edit(keyMonitor(), (f) => ({ ...f, credential_mode: 'password', password: 'pw' })).config;
  assertWire(config, {
    host: 'bastion.internal',
    port: 2222,
    host_key_sha256: FP,
    username: 'monitor',
    password: 'pw',
    private_key: '',
    private_key_passphrase: '',
  });
});

test('ssh: switching password to key clears the stored password with ""', () => {
  const config = edit(passwordMonitor(), (f) => ({ ...f, credential_mode: 'key', private_key: KEY })).config;
  assertWire(config, { host: 'bastion.internal', port: 22, username: 'monitor', password: '', private_key: KEY });
});

test('ssh: switching to "No login" clears every stored secret and drops the username', () => {
  assertWire(edit(keyMonitor(), (f) => ({ ...f, credential_mode: 'none' })).config, {
    host: 'bastion.internal',
    port: 2222,
    host_key_sha256: FP,
    private_key: '',
    private_key_passphrase: '',
  });
  assertWire(edit(passwordMonitor(), (f) => ({ ...f, credential_mode: 'none' })).config, {
    host: 'bastion.internal',
    port: 22,
    password: '',
  });
});

test('ssh: unpinning sends no host_key_sha256', () => {
  const config = edit(keyMonitor(), (f) => ({ ...f, host_key_sha256: '' })).config;
  assert.ok(!('host_key_sha256' in (config as Record<string, unknown>)));
});

// --- clone --------------------------------------------------------------------

test('ssh: a clone keeps host, port, pin, username and the login method, never the masked secrets', () => {
  const initialData = buildClonedMonitorInitialData(keyMonitor());
  assertWire(initialData.config, {
    host: 'bastion.internal',
    port: 2222,
    host_key_sha256: FP,
    username: 'monitor',
    private_key: '',
    private_key_passphrase: '',
  });
  // A private-key monitor clones into Private key mode, with no stored
  // secret claimed: the form asks for the key again.
  const form = initialSshFormState(undefined, cloneSource('ssh', initialData.config));
  assert.equal(form.credential_mode, 'key');
  assert.deepEqual(sshFormErrors(form, storedSshSecrets()), { private_key: 'Private key is required' });
  assertWire(buildSshRequest({ ...form, private_key: KEY }, storedSshSecrets()), {
    name: 'Source (copy)',
    type: 'ssh',
    config: { host: 'bastion.internal', port: 2222, host_key_sha256: FP, username: 'monitor', private_key: KEY },
    ...CLONED_SCHEDULE,
    ...DEFAULT_ALERTING,
    ...CLONED_TAIL,
  });
});

test('ssh: a password monitor clones into Password mode', () => {
  const initialData = buildClonedMonitorInitialData(passwordMonitor());
  const form = initialSshFormState(undefined, cloneSource('ssh', initialData.config));
  assert.equal(form.credential_mode, 'password');
  assert.deepEqual(sshFormErrors(form, storedSshSecrets()), { password: 'Password is required' });
});

test('ssh: a clone source carrying masks never counts as stored secrets', () => {
  const initialData = cloneSource('ssh', { host: 'b', username: 'u', password: '***' } as MonitorConfig);
  const form = initialSshFormState(undefined, initialData);
  assertWire(buildSshRequest(form, storedSshSecrets()).config, { host: 'b', port: 22, username: 'u' });
});

// --- pin current host key ------------------------------------------------------

test('ssh: the pin action takes the newest recorded host key, with when and where it was seen', () => {
  const results = [
    { status: 'failure', created_at: '2026-12-11T10:03:00Z', metrics_data: undefined },
    { status: 'success', created_at: '2026-12-11T10:02:00Z', metrics_data: { ssh: { server_version: 'SSH-2.0-OpenSSH_9.6' } } },
    {
      status: 'failure',
      created_at: '2026-12-11T10:01:00Z',
      location_id: 'loc-par',
      location_name: 'Paris',
      metrics_data: { ssh: { host_key_type: 'ssh-ed25519', host_key_sha256: FP } },
    },
    { status: 'success', created_at: '2026-12-11T10:00:00Z', metrics_data: { ssh: { host_key_sha256: 'SHA256:older' } } },
  ] as unknown as CheckResult[];
  assert.deepEqual(latestObservedSshHostKey(results), {
    key: FP,
    keyType: 'ssh-ed25519',
    checkedAt: '2026-12-11T10:01:00Z',
    locationName: 'Paris',
    failed: true,
  });
  const fleet = latestObservedSshHostKey([results[3]]);
  assert.equal(fleet?.locationName, undefined);
  assert.equal(fleet?.failed, false);
  assert.equal(latestObservedSshHostKey([]), undefined);
});

test('ssh: the pin action needs the saved host and port', () => {
  const monitor = keyMonitor();
  const form = initialSshFormState(monitor);
  assert.equal(sshPinUnavailableReason(form, monitor), undefined);
  assert.match(sshPinUnavailableReason({ ...form, host: 'other.internal' }, monitor) ?? '', /Host or port changed/);
  assert.match(sshPinUnavailableReason({ ...form, port: 22 }, monitor) ?? '', /Host or port changed/);
  assert.match(sshPinUnavailableReason(initialSshFormState()) ?? '', /Save the monitor first/);
  // An unset stored port is 22.
  const portless = storedMonitor('ssh', { host: 'b' } as MonitorConfig);
  assert.equal(sshPinUnavailableReason(initialSshFormState(portless), portless), undefined);
});
