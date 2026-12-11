import {
  CreateMonitorRequest,
  MASKED_SECRET,
  MailSecurity,
  Monitor,
  MonitorType,
  SMTPMonitorConfig,
} from '../types';
import { buildScheduledMonitorRequest, initialScheduledFormFields } from './common';

// MailForm's per-type metadata, state and request (smtp, imap, pop3; the
// rules live in shared/models/mail.go). password is a monitor secret: the
// API reads it back as "***" and merges a submit per field — absent or
// "***" keeps the stored value, "" clears it — so dropping the login or the
// Clear affordance submits "".

export type MailMonitorType = 'smtp' | 'imap' | 'pop3';

export const MAIL_TYPE_META: Record<
  MailMonitorType,
  {
    /** Conventional port per security mode (models.MailDefaultPort). */
    ports: Record<MailSecurity, number>;
    /** The in-band upgrade command, as the worker names it in failures. */
    startTLSVerb: string;
    /** Security a new monitor starts with. */
    defaultSecurity: MailSecurity;
    hostPlaceholder: string;
    /** What a check does, for the plan summary. */
    checkVerb: string;
  }
> = {
  smtp: {
    ports: { none: 25, starttls: 587, tls: 465 },
    startTLSVerb: 'STARTTLS',
    defaultSecurity: 'starttls',
    hostPlaceholder: 'smtp.example.com',
    checkVerb: 'greet and EHLO',
  },
  imap: {
    ports: { none: 143, starttls: 143, tls: 993 },
    startTLSVerb: 'STARTTLS',
    defaultSecurity: 'tls',
    hostPlaceholder: 'imap.example.com',
    checkVerb: 'greet and CAPABILITY',
  },
  pop3: {
    ports: { none: 110, starttls: 110, tls: 995 },
    startTLSVerb: 'STLS',
    defaultSecurity: 'tls',
    hostPlaceholder: 'pop.example.com',
    checkVerb: 'greet and CAPA',
  },
};

export const isMailType = (type: MonitorType | string): type is MailMonitorType => type in MAIL_TYPE_META;

/** The port the worker dials when the config sets none. */
export function mailDefaultPort(type: MailMonitorType, security: string | undefined): number {
  const meta = MAIL_TYPE_META[type];
  return security === 'tls' || security === 'starttls' ? meta.ports[security] : meta.ports.none;
}

/** The config MailForm hydrates from: the stored monitor's, else the clone's. */
function mailSourceConfig(type: MailMonitorType, monitor?: Monitor, initialData?: CreateMonitorRequest): SMTPMonitorConfig | undefined {
  if (monitor) return monitor.type === type ? (monitor.config as SMTPMonitorConfig) : undefined;
  return initialData?.type === type ? (initialData.config as SMTPMonitorConfig) : undefined;
}

/**
 * Whether the edited monitor holds a stored password. Reads mask it as "***";
 * a clone never inherits one (monitor-clone strips the mask).
 */
export function storedMailPassword(type: MailMonitorType, monitor?: Monitor): boolean {
  return Boolean(monitor && monitor.type === type && (monitor.config as SMTPMonitorConfig)?.password === MASKED_SECRET);
}

/**
 * MailForm's initial state. The password input always starts blank: the
 * stored value is write-only, so `storedMailPassword` says whether one exists.
 */
export function initialMailFormState(type: MailMonitorType, monitor?: Monitor, initialData?: CreateMonitorRequest) {
  const config = mailSourceConfig(type, monitor, initialData);
  return {
    ...initialScheduledFormFields(monitor, initialData),
    host: config?.host ?? '',
    port: config?.port ? String(config.port) : '',
    security: config?.security ?? MAIL_TYPE_META[type].defaultSecurity,
    tls_skip_verify: config?.tls_skip_verify ?? false,
    tls_server_name: config?.tls_server_name ?? '',
    tls_min_days_valid: config?.tls_min_days_valid != null ? String(config.tls_min_days_valid) : '',
    username: config?.username ?? '',
    password: '',
    allow_plaintext_auth: config?.allow_plaintext_auth ?? false,
    ehlo_name: config?.ehlo_name ?? '',
    expect_banner: config?.expect_banner ?? '',
  };
}

export type MailFormState = ReturnType<typeof initialMailFormState>;

/**
 * The config MailForm submits. `storedPassword`: the edited monitor holds
 * one; `cleared`: the operator pressed its Clear. TLS-only fields ride only
 * with starttls or tls, the plaintext opt-in only with security none and a
 * login (the API refuses the rest).
 */
export function buildMailConfig(
  type: MailMonitorType,
  form: MailFormState,
  storedPassword: boolean,
  cleared: boolean
): SMTPMonitorConfig {
  const tls = form.security !== 'none';
  const port = form.port.trim();
  const config: SMTPMonitorConfig = {
    host: form.host.trim(),
    ...(port ? { port: Number(port) } : {}),
    security: form.security,
  };
  if (tls && form.tls_skip_verify) config.tls_skip_verify = true;
  if (tls && form.tls_server_name.trim()) config.tls_server_name = form.tls_server_name.trim();
  if (tls && form.tls_min_days_valid.trim()) config.tls_min_days_valid = Number(form.tls_min_days_valid.trim());

  const username = form.username.trim();
  if (username) {
    config.username = username;
    if (form.password) {
      config.password = form.password;
    } else if (storedPassword && !cleared) {
      config.password = MASKED_SECRET;
    } else if (storedPassword) {
      config.password = '';
    }
    if (form.security === 'none' && form.allow_plaintext_auth) config.allow_plaintext_auth = true;
  } else if (storedPassword) {
    // No login any more: clear the stored password ("" is the only clear).
    config.password = '';
  }

  if (type === 'smtp') {
    if (form.ehlo_name.trim()) config.ehlo_name = form.ehlo_name.trim();
    if (form.expect_banner.trim()) config.expect_banner = form.expect_banner.trim();
  }
  return config;
}

/** The request MailForm submits. Tags are always sent, so a save can clear them. */
export function buildMailRequest(
  type: MailMonitorType,
  form: MailFormState,
  storedPassword = false,
  cleared = false
): CreateMonitorRequest {
  return buildScheduledMonitorRequest(type, buildMailConfig(type, form, storedPassword, cleared), form, { alwaysSendTags: true });
}

/** Client-side checks mirroring the API's, keyed by form field. */
export function validateMailForm(type: MailMonitorType, form: MailFormState, hasStoredPassword: boolean): Record<string, string> {
  const errors: Record<string, string> = {};
  if (!form.name.trim()) errors.name = 'Name is required';
  const host = form.host.trim();
  if (!host) {
    errors.host = 'Host is required';
  } else if (/[\s/@]/.test(host)) {
    errors.host = 'Enter a hostname or IP address, without scheme, user or path';
  }
  const port = form.port.trim();
  if (port && (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535)) {
    errors.port = 'Port must be between 1 and 65535';
  }
  if (form.timeout_seconds >= form.interval_seconds) {
    errors.timeout_seconds = 'Timeout must be less than interval';
  }
  if (form.security !== 'none') {
    if (form.tls_min_days_valid.trim() && !/^\d+$/.test(form.tls_min_days_valid.trim())) {
      errors.tls_min_days_valid = 'Must be a whole number of days, 0 or more';
    }
    if (/\s/.test(form.tls_server_name.trim())) {
      errors.tls_server_name = 'Must be a hostname or IP address';
    }
  }
  const username = form.username.trim();
  if (username && !form.password && !hasStoredPassword) {
    errors.password = 'Password is required when a username is set';
  }
  if (!username && form.password) {
    errors.username = 'Username is required with a password';
  }
  if (username && form.security === 'none' && !form.allow_plaintext_auth) {
    errors.security = 'A login needs STARTTLS or TLS, or allow a plaintext login below';
  }
  if (type === 'smtp' && /\s/.test(form.ehlo_name.trim())) {
    errors.ehlo_name = 'Must be a hostname or an address literal such as [192.0.2.1]';
  }
  if (type === 'smtp' && form.expect_banner.trim().length > 256) {
    errors.expect_banner = 'At most 256 characters';
  }
  return errors;
}
