import { CheckResult, CreateMonitorRequest, MASKED_SECRET, Monitor, SSHMetricsEnvelope, SSHMonitorConfig } from '../types';
import { buildScheduledMonitorRequest, initialScheduledFormFields } from './common';

// SshForm's state and request. password, private_key and
// private_key_passphrase are monitor secrets: reads serve "***", and on a
// submit absent or "***" keeps the stored value while "" clears it
// (shared/secrets MergeMonitorConfigSecrets). The API refuses a password and
// a private key together, so switching the login method clears the stored
// secret of the other method with "" — omitting it would keep it.

export const SSH_DEFAULT_PORT = 22;

/** How the check logs in: not at all (key exchange only), password or private key. */
export type SshCredentialMode = 'none' | 'password' | 'key';

/** Which secrets the edited monitor has stored (inputs always start blank). */
export interface SshStoredSecrets {
  password: boolean;
  privateKey: boolean;
  passphrase: boolean;
}

const NO_STORED: SshStoredSecrets = { password: false, privateKey: false, passphrase: false };

/** The config the form builds on: the stored monitor's on edit, else the clone source's. */
function sshSourceConfig(monitor?: Monitor, initialData?: CreateMonitorRequest): SSHMonitorConfig | undefined {
  if (monitor) return monitor.type === 'ssh' ? (monitor.config as SSHMonitorConfig) : undefined;
  return initialData?.type === 'ssh' ? (initialData.config as SSHMonitorConfig) : undefined;
}

/**
 * The secrets stored on the edited monitor. A clone has none: on create the
 * API drops "***", so a copied mask would claim a credential that is gone.
 */
export function storedSshSecrets(monitor?: Monitor): SshStoredSecrets {
  if (!monitor || monitor.type !== 'ssh') return NO_STORED;
  const cfg = monitor.config as SSHMonitorConfig;
  return {
    password: cfg.password === MASKED_SECRET,
    privateKey: cfg.private_key === MASKED_SECRET,
    passphrase: cfg.private_key_passphrase === MASKED_SECRET,
  };
}

/** SshForm's initial state: the stored monitor on edit, else the clone source. */
export function initialSshFormState(monitor?: Monitor, initialData?: CreateMonitorRequest) {
  const cfg = sshSourceConfig(monitor, initialData);
  const stored = storedSshSecrets(monitor);
  // A clone carries no secrets, only their keys ("" — buildClonedConfig),
  // so the method still shows and the operator only re-enters the secret.
  const hasKey = stored.privateKey || cfg?.private_key !== undefined;
  const hasPassword = stored.password || cfg?.password !== undefined;
  const credential_mode: SshCredentialMode = hasKey ? 'key' : hasPassword || cfg?.username ? 'password' : 'none';
  return {
    ...initialScheduledFormFields(monitor, initialData),
    host: cfg?.host ?? '',
    port: cfg?.port || SSH_DEFAULT_PORT,
    host_key_sha256: cfg?.host_key_sha256 ?? '',
    credential_mode,
    username: cfg?.username ?? '',
    // Secret inputs start blank: the stored values are write-only.
    password: '',
    private_key: '',
    private_key_passphrase: '',
    /** The operator removed the stored passphrase (the key is no longer encrypted). */
    passphrase_cleared: false,
  };
}

export type SshFormState = ReturnType<typeof initialSshFormState>;

/**
 * "SHA256:…" as the API stores it. Operators paste either ssh-keygen's
 * "SHA256:abc…" or the bare base64; the server normalizes both, the form
 * adds the prefix so what it shows matches what comes back.
 */
export function normalizeSshFingerprint(value: string): string {
  const v = value.trim();
  if (!v) return '';
  return /^sha256:/i.test(v) ? `SHA256:${v.slice(7)}` : `SHA256:${v}`;
}

/** A host key a check recorded, with where and when it was seen. */
export interface SshHostKeyObservation {
  key: string;
  keyType?: string;
  checkedAt: string;
  /** The location's name; absent = the default fleet. */
  locationName?: string;
  /** The check failed (a "host key changed" failure records the new key too). */
  failed: boolean;
}

/**
 * The host key the newest result recorded, for the "pin current host key"
 * action. Results arrive newest first, from every location; the caller shows
 * when and where the key was seen, so the operator knows what is pinned.
 */
export function latestObservedSshHostKey(results: CheckResult[]): SshHostKeyObservation | undefined {
  for (const result of results) {
    const ssh = (result.metrics_data as SSHMetricsEnvelope | undefined)?.ssh;
    if (ssh?.host_key_sha256) {
      return {
        key: ssh.host_key_sha256,
        keyType: ssh.host_key_type,
        checkedAt: result.created_at,
        locationName: result.location_id ? result.location_name || result.location_id : undefined,
        failed: result.status !== 'success',
      };
    }
  }
  return undefined;
}

/**
 * Why the pin action is unavailable, or undefined when it can run: the
 * recorded results are about the saved host and port, so an edit of either
 * must be saved (and checked) before its key can be pinned.
 */
export function sshPinUnavailableReason(form: SshFormState, monitor?: Monitor): string | undefined {
  if (!monitor || monitor.type !== 'ssh') return 'Save the monitor first; the first check records the key';
  const saved = monitor.config as SSHMonitorConfig;
  const savedPort = saved.port || SSH_DEFAULT_PORT;
  if (form.host.trim() !== (saved.host ?? '').trim() || form.port !== savedPort) {
    return 'Host or port changed: save first, so a check sees the new server before its key is pinned';
  }
  return undefined;
}

/** SshForm's field errors (the API refuses the same). */
export function sshFormErrors(form: SshFormState, stored: SshStoredSecrets): Record<string, string> {
  const errors: Record<string, string> = {};
  const fingerprint = form.host_key_sha256.trim();
  if (fingerprint && !/^(sha256:)?[A-Za-z0-9+/]{43}=?$/i.test(fingerprint)) {
    errors.host_key_sha256 = 'Must be an SHA256 fingerprint, as ssh-keygen -lf prints it (SHA256:…)';
  }
  if (form.credential_mode === 'none') return errors;
  if (!form.username.trim()) errors.username = 'Username is required to log in';
  if (form.credential_mode === 'password' && !form.password && !stored.password) {
    errors.password = 'Password is required';
  }
  if (form.credential_mode === 'key') {
    const key = form.private_key.trim();
    if (!key && !stored.privateKey) {
      errors.private_key = 'Private key is required';
    } else if (key && !/-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(key)) {
      errors.private_key = 'Must be a PEM private key (-----BEGIN OPENSSH PRIVATE KEY----- …)';
    }
  }
  return errors;
}

/**
 * The request SshForm submits. Only the chosen method's secrets are sent;
 * a stored secret of another method is cleared with "".
 */
export function buildSshRequest(form: SshFormState, stored: SshStoredSecrets): CreateMonitorRequest {
  const config: SSHMonitorConfig = { host: form.host.trim(), port: form.port };
  const fingerprint = normalizeSshFingerprint(form.host_key_sha256);
  if (fingerprint) config.host_key_sha256 = fingerprint;

  const mode = form.credential_mode;
  if (mode !== 'none') config.username = form.username.trim();

  if (mode === 'password') {
    // Blank + stored = keep it ("***"); typed = replace it.
    if (form.password) config.password = form.password;
    else if (stored.password) config.password = MASKED_SECRET;
  } else if (stored.password) {
    config.password = '';
  }

  if (mode === 'key') {
    const key = form.private_key.trim();
    if (key) config.private_key = key;
    else if (stored.privateKey) config.private_key = MASKED_SECRET;
    if (form.private_key_passphrase) config.private_key_passphrase = form.private_key_passphrase;
    // A new key with a blank passphrase is an unencrypted key: keeping the
    // stored passphrase would pair it with a key it does not belong to.
    else if (stored.passphrase) config.private_key_passphrase = form.passphrase_cleared || key ? '' : MASKED_SECRET;
  } else {
    if (stored.privateKey) config.private_key = '';
    if (stored.passphrase) config.private_key_passphrase = '';
  }

  return buildScheduledMonitorRequest('ssh', config, form);
}
