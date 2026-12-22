'use client';

import { useRef, useState } from 'react';
import { CreateMonitorRequest, Location, Monitor, UpdateMonitorRequest } from '@/lib/types';
import type { TestMonitorConfigResponse } from '@/lib/api';
import {
  UDP_MAX_READ_LIMIT_BYTES,
  buildUdpConfig,
  buildUdpRequest,
  initialUdpFormState,
  validateUdpForm,
  type UdpPayloadMode,
} from '@/lib/monitor-form/udp';
import { formatLatency } from '@/lib/format';
import FormField from '@/components/ui/FormField';
import SegmentedControl from '@/components/ui/SegmentedControl';
import { AlertingSection } from './AlertingSection';
import ScheduleSection from './ScheduleSection';
import DependenciesField from './DependenciesField';
import ProbeTestRow from './ProbeTestRow';
import { useConfigTest } from './useConfigTest';
import {
  FieldHint,
  FormActionBar,
  FormPanel,
  LabelsSection,
  NumberInput,
  PlanSummary,
  PlanTarget,
  downAfterLabel,
  everyLabel,
  revealFirstError,
  reportConstraintViolation,
  useClearErrorsOnEdit,
  useFollowEnabled,
} from './form-kit';

interface UdpFormProps {
  monitor?: Monitor;
  initialData?: CreateMonitorRequest;
  onSubmit: (data: CreateMonitorRequest | UpdateMonitorRequest) => Promise<void>;
  onCancel?: () => void;
  loading?: boolean;
}

const PAYLOAD_MODES = [
  { value: 'text', label: 'Text', title: 'Text with backslash escapes' },
  { value: 'hex', label: 'Hex', title: 'Hex digits' },
] as const;

const ESCAPES_HINT = 'Escapes: \\n \\r \\t \\0 \\xHH, and \\\\ for a backslash';

/** "Reply in 12 ms, 40 bytes: PONG…" for the Test row. */
function describeReply(result: TestMonitorConfigResponse): string {
  const udp = result.metrics_data?.udp;
  const parts = [`Reply in ${formatLatency(result.latency_ms)}`];
  if (udp) parts.push(`${udp.response_bytes} bytes`);
  const excerpt = udp?.response_excerpt;
  return excerpt ? `${parts.join(', ')}: ${excerpt.length > 80 ? `${excerpt.slice(0, 80)}…` : excerpt}` : parts.join(', ');
}

export default function UdpForm({ monitor, initialData, onSubmit, onCancel, loading = false }: UdpFormProps) {
  const isEditMode = Boolean(monitor);
  const [formData, setFormData] = useState(() => initialUdpFormState(monitor, initialData));
  const [errors, setErrors] = useState<Record<string, string>>({});
  useClearErrorsOnEdit(formData, setErrors);
  useFollowEnabled(monitor?.enabled, setFormData);
  const formRef = useRef<HTMLFormElement>(null);

  const configTest = useConfigTest({ monitorId: monitor?.id, locationIds: formData.location_ids });
  const [availableLocations, setAvailableLocations] = useState<Location[]>([]);

  const testNow = async () => {
    const { name: _name, ...fieldErrors } = validateUdpForm(formData);
    void _name;
    if (Object.keys(fieldErrors).length > 0) {
      setErrors(fieldErrors);
      revealFirstError(formRef.current);
      return;
    }
    await configTest.run({ type: 'udp', config: buildUdpConfig(formData), timeout_seconds: Math.min(formData.timeout_seconds || 10, 30) });
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (reportConstraintViolation(formRef.current)) return;
    const newErrors = validateUdpForm(formData);
    setErrors(newErrors);
    if (Object.keys(newErrors).length > 0) {
      revealFirstError(formRef.current);
      return;
    }
    await onSubmit(buildUdpRequest(formData));
  };

  return (
    <form ref={formRef} onSubmit={handleSubmit} noValidate data-form-stack className="space-y-5">
      <FormPanel title="Target">
        <FormField label="Monitor name" required error={errors.name}>
          <input
            type="text"
            value={formData.name}
            onChange={(e) => setFormData((prev) => ({ ...prev, name: e.target.value }))}
            placeholder="Game server query"
            className="input"
          />
        </FormField>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <div className="sm:col-span-2">
            <FormField label="Host" required error={errors.host}>
              {(control) => (
                <>
                  <input
                    {...control}
                    type="text"
                    value={formData.host}
                    onChange={(e) => setFormData((prev) => ({ ...prev, host: e.target.value }))}
                    placeholder="game.example.com"
                    className="input font-mono"
                    autoComplete="off"
                    spellCheck={false}
                  />
                  <FieldHint>Hostname or IP address to send the datagram to</FieldHint>
                </>
              )}
            </FormField>
          </div>
          <FormField label="Port" required error={errors.port}>
            {(control) => (
              <>
                <input
                  {...control}
                  type="number"
                  value={formData.port || ''}
                  onChange={(e) => setFormData((prev) => ({ ...prev, port: parseInt(e.target.value, 10) || 0 }))}
                  min={1}
                  max={65535}
                  placeholder="27015"
                  className="input tabular-nums"
                />
                <FieldHint>UDP port</FieldHint>
              </>
            )}
          </FormField>
        </div>
      </FormPanel>

      <FormPanel title="Check">
        <FormField label="Payload" required error={formData.payload_mode === 'hex' ? errors.send_hex : errors.send}>
          {(control) => (
            <>
              <SegmentedControl
                options={PAYLOAD_MODES}
                value={formData.payload_mode}
                onChange={(mode: UdpPayloadMode) => setFormData((prev) => ({ ...prev, payload_mode: mode }))}
                label="Payload format"
                className="mb-2"
              />
              {formData.payload_mode === 'hex' ? (
                <input
                  {...control}
                  type="text"
                  value={formData.send_hex}
                  onChange={(e) => setFormData((prev) => ({ ...prev, send_hex: e.target.value }))}
                  placeholder="ff ff ff ff 54 53 6f 75 72 63 65"
                  className="input font-mono"
                  autoComplete="off"
                  spellCheck={false}
                />
              ) : (
                <input
                  {...control}
                  type="text"
                  value={formData.send}
                  onChange={(e) => setFormData((prev) => ({ ...prev, send: e.target.value }))}
                  placeholder="PING\r\n"
                  className="input font-mono"
                  autoComplete="off"
                  spellCheck={false}
                />
              )}
              <FieldHint>
                {formData.payload_mode === 'hex'
                  ? 'The datagram as hex digits; spaces are ignored'
                  : `The datagram, sent once. ${ESCAPES_HINT}`}
              </FieldHint>
            </>
          )}
        </FormField>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <FormField label="Reply contains" error={errors.expect}>
            {(control) => (
              <>
                <input
                  {...control}
                  type="text"
                  value={formData.expect}
                  onChange={(e) => setFormData((prev) => ({ ...prev, expect: e.target.value }))}
                  placeholder="PONG"
                  className="input font-mono"
                  autoComplete="off"
                  spellCheck={false}
                />
                <FieldHint>Same escapes as the payload</FieldHint>
              </>
            )}
          </FormField>
          <FormField label="Reply matches pattern" error={errors.expect_regex}>
            {(control) => (
              <>
                <input
                  {...control}
                  type="text"
                  value={formData.expect_regex}
                  onChange={(e) => setFormData((prev) => ({ ...prev, expect_regex: e.target.value }))}
                  placeholder="^PONG \d+"
                  className="input font-mono"
                  autoComplete="off"
                  spellCheck={false}
                />
                <FieldHint>Go regular expression over the reply&apos;s bytes; \xHH is one byte</FieldHint>
              </>
            )}
          </FormField>
        </div>
        <FieldHint>
          Set at least one: a UDP port that stays silent proves nothing. With both, both must hold.
        </FieldHint>

        <FormField label="Bytes of the reply to match" error={errors.read_limit_bytes}>
          {(control) => (
            <>
              <span className="flex items-center gap-2">
                <NumberInput
                  {...control}
                  value={formData.read_limit_bytes}
                  onChange={(n) => setFormData((prev) => ({ ...prev, read_limit_bytes: n }))}
                  min={1}
                  max={UDP_MAX_READ_LIMIT_BYTES}
                  className="input input-sm !w-24 tabular-nums"
                />
                <span className="text-xs text-slate-500">bytes</span>
              </span>
              <FieldHint>A longer reply is matched on its first bytes only</FieldHint>
            </>
          )}
        </FormField>

        <ProbeTestRow
          configTest={configTest}
          onTest={testNow}
          loading={loading}
          locationIds={formData.location_ids}
          availableLocations={availableLocations}
          describeSuccess={describeReply}
        />
      </FormPanel>

      <ScheduleSection
        intervalSeconds={formData.interval_seconds}
        onIntervalChange={(n) => setFormData((prev) => ({ ...prev, interval_seconds: n }))}
        timeoutSeconds={formData.timeout_seconds}
        onTimeoutChange={(n) => setFormData((prev) => ({ ...prev, timeout_seconds: n }))}
        timeoutError={errors.timeout_seconds}
        locations={{
          selectedIds: formData.location_ids,
          onChange: (ids) => setFormData((prev) => ({ ...prev, location_ids: ids })),
          quorum: formData.location_quorum,
          onQuorumChange: (n) => setFormData((prev) => ({ ...prev, location_quorum: n })),
          onLocationsLoaded: setAvailableLocations,
        }}
        enabled={formData.enabled}
        onEnabledChange={(v) => setFormData((prev) => ({ ...prev, enabled: v }))}
        enabledDescription="Send the datagram on this schedule"
      />

      <FormPanel
        title="Alerting"
        rows={
          <DependenciesField
            selectedIds={formData.depends_on_ids}
            onChange={(ids) => setFormData((prev) => ({ ...prev, depends_on_ids: ids }))}
            excludeId={monitor?.id}
            error={errors.depends_on_ids}
          />
        }
      >
        <AlertingSection
          isGroup={false}
          intervalSeconds={formData.interval_seconds}
          threshold={formData.consecutive_failures_threshold}
          onThresholdChange={(n) => setFormData((prev) => ({ ...prev, consecutive_failures_threshold: n }))}
          recoveryThreshold={formData.recovery_threshold}
          onRecoveryThresholdChange={(n) => setFormData((prev) => ({ ...prev, recovery_threshold: n }))}
          mode={formData.notification_mode}
          onModeChange={(m) => setFormData((prev) => ({ ...prev, notification_mode: m }))}
          dependencySuppression={formData.dependency_suppression}
          hasDependencies={formData.depends_on_ids.length > 0}
          onDependencySuppressionChange={(d) => setFormData((prev) => ({ ...prev, dependency_suppression: d }))}
          customChannels={formData.notification_channels}
          onCustomChannelsChange={(next) => setFormData((prev) => ({ ...prev, notification_channels: next }))}
        />
      </FormPanel>

      <LabelsSection
        tags={formData.tags}
        onTagsChange={(v) => setFormData((prev) => ({ ...prev, tags: v }))}
        placeholder="production, network, critical"
      />

      <FormActionBar
        summary={
          <PlanSummary
            errors={errors}
            parts={
              formData.host.trim() && formData.port
                ? [
                    everyLabel(formData.interval_seconds),
                    <PlanTarget key="t">
                      UDP {formData.host.trim()}:{formData.port}
                    </PlanTarget>,
                    downAfterLabel(formData.consecutive_failures_threshold),
                  ]
                : []
            }
          />
        }
        cancel={onCancel ? { label: 'Cancel', onClick: onCancel, disabled: loading } : undefined}
        submit={{
          label: loading ? 'Saving…' : isEditMode ? 'Save changes' : 'Create monitor',
          loading,
          disabled: loading,
          type: 'submit',
        }}
      />
    </form>
  );
}
