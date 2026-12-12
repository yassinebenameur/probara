import { CreateMonitorRequest, Monitor, UDPMonitorConfig } from '../types';
import { buildScheduledMonitorRequest, initialScheduledFormFields } from './common';

// UdpForm's state and request. A UDP monitor has no secrets. Its payload is
// text with backslash escapes or hex digits (one of send/send_hex), and it
// needs an expectation: a UDP port that stays silent proves nothing
// (shared/models/udp.go).

/** read_limit_bytes when absent. */
export const UDP_DEFAULT_READ_LIMIT_BYTES = 1024;
/** The largest read_limit_bytes the API accepts. */
export const UDP_MAX_READ_LIMIT_BYTES = 4096;
/** The largest payload the API accepts, decoded. */
export const UDP_MAX_PAYLOAD_BYTES = 4096;

export type UdpPayloadMode = 'text' | 'hex';

/** UdpForm's initial state: the stored monitor on edit, else the clone source. */
export function initialUdpFormState(monitor?: Monitor, initialData?: CreateMonitorRequest) {
  const isEditMode = Boolean(monitor);
  const initialConfig = !isEditMode && initialData?.type === 'udp' ? (initialData.config as UDPMonitorConfig) : undefined;
  const existingConfig = monitor && monitor.type === 'udp' ? (monitor.config as UDPMonitorConfig) : undefined;
  const config = existingConfig ?? initialConfig;

  return {
    ...initialScheduledFormFields(monitor, initialData),
    host: config?.host ?? '',
    port: config?.port ?? 0,
    payload_mode: (config?.send_hex ? 'hex' : 'text') as UdpPayloadMode,
    send: config?.send ?? '',
    send_hex: config?.send_hex ?? '',
    expect: config?.expect ?? '',
    expect_regex: config?.expect_regex ?? '',
    read_limit_bytes: config?.read_limit_bytes ?? UDP_DEFAULT_READ_LIMIT_BYTES,
  };
}

export type UdpFormState = ReturnType<typeof initialUdpFormState>;

/**
 * The config UdpForm submits: only the payload field of the selected mode,
 * and only the expectations that are filled. Payload and expect keep their
 * whitespace, which is part of what is sent and matched.
 */
export function buildUdpConfig(form: UdpFormState): UDPMonitorConfig {
  const config: UDPMonitorConfig = { host: form.host.trim(), port: form.port };
  if (form.payload_mode === 'hex') config.send_hex = form.send_hex.trim();
  else config.send = form.send;
  if (form.expect) config.expect = form.expect;
  if (form.expect_regex) config.expect_regex = form.expect_regex;
  config.read_limit_bytes = form.read_limit_bytes;
  return config;
}

/** The request UdpForm submits. */
export function buildUdpRequest(form: UdpFormState): CreateMonitorRequest {
  return buildScheduledMonitorRequest('udp', buildUdpConfig(form), form);
}

/**
 * The decoded length of an escaped payload (\\ \n \r \t \0 \xHH), or the
 * reason the API would refuse it. Mirrors DecodeEscapes in
 * shared/models/udp.go; other characters count their UTF-8 bytes.
 */
export function decodedEscapeLength(text: string): { bytes: number } | { error: string } {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    if (text[i] !== '\\') {
      const cp = text.codePointAt(i) ?? 0;
      if (cp > 0xffff) i += 1; // the low surrogate of the same character
      bytes += cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
      continue;
    }
    const next = text[i + 1];
    if (next === undefined) return { error: 'A trailing backslash must be written \\\\' };
    if ('\\nrt0'.includes(next)) {
      bytes += 1;
      i += 1;
    } else if (next === 'x') {
      if (!/^[0-9a-fA-F]{2}$/.test(text.slice(i + 2, i + 4))) return { error: '\\x needs two hex digits' };
      bytes += 1;
      i += 3;
    } else {
      return { error: `Unknown escape \\${next}: use \\\\ \\n \\r \\t \\0 or \\xHH` };
    }
  }
  return { bytes };
}

/** Client-side checks mirroring the API's, keyed by form field. */
export function validateUdpForm(form: UdpFormState): Record<string, string> {
  const errors: Record<string, string> = {};
  if (!form.name.trim()) errors.name = 'Name is required';
  if (!form.host.trim()) errors.host = 'Host is required';
  if (!Number.isInteger(form.port) || form.port < 1 || form.port > 65535) errors.port = 'Port must be between 1 and 65535';

  let payloadBytes = 0;
  if (form.payload_mode === 'hex') {
    const digits = form.send_hex.replace(/\s+/g, '');
    if (!digits) errors.send_hex = 'Enter the bytes to send';
    else if (!/^([0-9a-fA-F]{2})+$/.test(digits)) errors.send_hex = 'Must be an even number of hex digits';
    else payloadBytes = digits.length / 2;
  } else if (!form.send) {
    errors.send = 'Enter the payload to send';
  } else {
    const decoded = decodedEscapeLength(form.send);
    if ('error' in decoded) errors.send = decoded.error;
    else payloadBytes = decoded.bytes;
  }
  if (payloadBytes > UDP_MAX_PAYLOAD_BYTES) {
    errors[form.payload_mode === 'hex' ? 'send_hex' : 'send'] = `The payload must be at most ${UDP_MAX_PAYLOAD_BYTES} bytes`;
  }

  if (!form.expect && !form.expect_regex) {
    errors.expect = 'Expect a substring or a pattern: a UDP port that stays silent proves nothing';
  } else if (form.expect) {
    const decoded = decodedEscapeLength(form.expect);
    if ('error' in decoded) errors.expect = decoded.error;
  }
  // The pattern reads the reply one character per byte (shared/models
  // CompileUDPExpectRegex), so it must be ASCII, other bytes written \xHH.
  if (/[^\x00-\x7f]/.test(form.expect_regex)) {
    errors.expect_regex = 'Write non-ASCII bytes as \\xHH: the pattern matches bytes, not text';
  }
  if (!Number.isInteger(form.read_limit_bytes) || form.read_limit_bytes < 1 || form.read_limit_bytes > UDP_MAX_READ_LIMIT_BYTES) {
    errors.read_limit_bytes = `Enter a whole number of bytes between 1 and ${UDP_MAX_READ_LIMIT_BYTES}`;
  }
  if (form.timeout_seconds >= form.interval_seconds) {
    errors.timeout_seconds = 'Timeout must be less than interval';
  }
  return errors;
}
