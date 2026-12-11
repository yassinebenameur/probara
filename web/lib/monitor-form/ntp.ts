import { CreateMonitorRequest, Monitor, NTPMonitorConfig } from '../types';
import { buildScheduledMonitorRequest, initialScheduledFormFields } from './common';

// NtpForm's state and request. An NTP monitor has no secrets; the offset and
// stratum bounds are optional and typed as text, blank meaning unset
// (shared/models/ntp.go).

/** The port when absent. */
export const NTP_DEFAULT_PORT = 123;
/** The highest synchronised stratum. */
export const NTP_MAX_STRATUM = 15;
/** The largest max_offset_ms the API accepts (a day). */
export const NTP_MAX_OFFSET_LIMIT_MS = 86_400_000;

/** NtpForm's initial state: the stored monitor on edit, else the clone source. */
export function initialNtpFormState(monitor?: Monitor, initialData?: CreateMonitorRequest) {
  const isEditMode = Boolean(monitor);
  const initialConfig = !isEditMode && initialData?.type === 'ntp' ? (initialData.config as NTPMonitorConfig) : undefined;
  const existingConfig = monitor && monitor.type === 'ntp' ? (monitor.config as NTPMonitorConfig) : undefined;
  const config = existingConfig ?? initialConfig;

  return {
    ...initialScheduledFormFields(monitor, initialData),
    host: config?.host ?? '',
    port: config?.port || NTP_DEFAULT_PORT,
    max_offset_ms: config?.max_offset_ms != null ? String(config.max_offset_ms) : '',
    max_stratum: config?.max_stratum != null ? String(config.max_stratum) : '',
  };
}

export type NtpFormState = ReturnType<typeof initialNtpFormState>;

/** The config NtpForm submits: the bounds only when set. */
export function buildNtpConfig(form: NtpFormState): NTPMonitorConfig {
  const config: NTPMonitorConfig = { host: form.host.trim(), port: form.port };
  if (form.max_offset_ms.trim()) config.max_offset_ms = Number(form.max_offset_ms.trim());
  if (form.max_stratum.trim()) config.max_stratum = Number(form.max_stratum.trim());
  return config;
}

/** The request NtpForm submits. */
export function buildNtpRequest(form: NtpFormState): CreateMonitorRequest {
  return buildScheduledMonitorRequest('ntp', buildNtpConfig(form), form);
}

const wholeNumberIn = (text: string, min: number, max: number): boolean =>
  /^\d+$/.test(text) && Number(text) >= min && Number(text) <= max;

/** Client-side checks mirroring the API's, keyed by form field. */
export function validateNtpForm(form: NtpFormState): Record<string, string> {
  const errors: Record<string, string> = {};
  if (!form.name.trim()) errors.name = 'Name is required';
  if (!form.host.trim()) errors.host = 'Host is required';
  if (!Number.isInteger(form.port) || form.port < 1 || form.port > 65535) errors.port = 'Port must be between 1 and 65535';
  const offset = form.max_offset_ms.trim();
  if (offset && !wholeNumberIn(offset, 1, NTP_MAX_OFFSET_LIMIT_MS)) {
    errors.max_offset_ms = `Enter a whole number of milliseconds between 1 and ${NTP_MAX_OFFSET_LIMIT_MS}`;
  }
  const stratum = form.max_stratum.trim();
  if (stratum && !wholeNumberIn(stratum, 1, NTP_MAX_STRATUM)) {
    errors.max_stratum = `Enter a stratum between 1 and ${NTP_MAX_STRATUM}`;
  }
  if (form.timeout_seconds >= form.interval_seconds) {
    errors.timeout_seconds = 'Timeout must be less than interval';
  }
  return errors;
}
