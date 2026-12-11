'use client';

import { useRef, useState } from 'react';
import { CreateMonitorRequest, Location, Monitor, UpdateMonitorRequest } from '@/lib/types';
import type { TestMonitorConfigResponse } from '@/lib/api';
import { NTP_MAX_STRATUM, buildNtpConfig, buildNtpRequest, initialNtpFormState, validateNtpForm } from '@/lib/monitor-form/ntp';
import { formatClockOffset } from '@/lib/format';
import FormField from '@/components/ui/FormField';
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
  PlanSummary,
  PlanTarget,
  downAfterLabel,
  everyLabel,
  revealFirstError,
  reportConstraintViolation,
  useClearErrorsOnEdit,
  useFollowEnabled,
} from './form-kit';

interface NtpFormProps {
  monitor?: Monitor;
  initialData?: CreateMonitorRequest;
  onSubmit: (data: CreateMonitorRequest | UpdateMonitorRequest) => Promise<void>;
  onCancel?: () => void;
  loading?: boolean;
}

/** "Stratum 2, offset +1.2 ms" for the Test row. */
function describeTime(result: TestMonitorConfigResponse): string {
  const ntp = result.metrics_data?.ntp;
  if (!ntp) return 'Server answered';
  return `Stratum ${ntp.stratum} (${ntp.reference_id || 'no reference'}), offset ${formatClockOffset(ntp.offset_ms)}`;
}

export default function NtpForm({ monitor, initialData, onSubmit, onCancel, loading = false }: NtpFormProps) {
  const isEditMode = Boolean(monitor);
  const [formData, setFormData] = useState(() => initialNtpFormState(monitor, initialData));
  const [errors, setErrors] = useState<Record<string, string>>({});
  useClearErrorsOnEdit(formData, setErrors);
  useFollowEnabled(monitor?.enabled, setFormData);
  const formRef = useRef<HTMLFormElement>(null);

  const configTest = useConfigTest({ monitorId: monitor?.id, locationIds: formData.location_ids });
  const [availableLocations, setAvailableLocations] = useState<Location[]>([]);

  const testNow = async () => {
    const { name: _name, ...fieldErrors } = validateNtpForm(formData);
    void _name;
    if (Object.keys(fieldErrors).length > 0) {
      setErrors(fieldErrors);
      revealFirstError(formRef.current);
      return;
    }
    await configTest.run({ type: 'ntp', config: buildNtpConfig(formData), timeout_seconds: Math.min(formData.timeout_seconds || 10, 30) });
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (reportConstraintViolation(formRef.current)) return;
    const newErrors = validateNtpForm(formData);
    setErrors(newErrors);
    if (Object.keys(newErrors).length > 0) {
      revealFirstError(formRef.current);
      return;
    }
    await onSubmit(buildNtpRequest(formData));
  };

  return (
    <form ref={formRef} onSubmit={handleSubmit} noValidate data-form-stack className="space-y-5">
      <FormPanel title="Target">
        <FormField label="Monitor name" required error={errors.name}>
          <input
            type="text"
            value={formData.name}
            onChange={(e) => setFormData((prev) => ({ ...prev, name: e.target.value }))}
            placeholder="Office time server"
            className="input"
          />
        </FormField>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <div className="sm:col-span-2">
            <FormField label="Server" required error={errors.host}>
              {(control) => (
                <>
                  <input
                    {...control}
                    type="text"
                    value={formData.host}
                    onChange={(e) => setFormData((prev) => ({ ...prev, host: e.target.value }))}
                    placeholder="time.example.com"
                    className="input font-mono"
                    autoComplete="off"
                    spellCheck={false}
                  />
                  <FieldHint>Hostname or IP address of the NTP server</FieldHint>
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
                  placeholder="123"
                  className="input tabular-nums"
                />
                <FieldHint>UDP port, 123 by default</FieldHint>
              </>
            )}
          </FormField>
        </div>
      </FormPanel>

      <FormPanel title="Check">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <FormField label="Maximum clock offset" error={errors.max_offset_ms}>
            {(control) => (
              <>
                <input
                  {...control}
                  type="number"
                  inputMode="numeric"
                  min={1}
                  value={formData.max_offset_ms}
                  onChange={(e) => setFormData((prev) => ({ ...prev, max_offset_ms: e.target.value }))}
                  placeholder="Milliseconds, e.g. 100"
                  className="input tabular-nums"
                />
                <FieldHint>Fail when the server&apos;s clock is further than this from the worker&apos;s, either way</FieldHint>
              </>
            )}
          </FormField>
          <FormField label="Maximum stratum" error={errors.max_stratum}>
            {(control) => (
              <>
                <input
                  {...control}
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={NTP_MAX_STRATUM}
                  value={formData.max_stratum}
                  onChange={(e) => setFormData((prev) => ({ ...prev, max_stratum: e.target.value }))}
                  placeholder="1–15, e.g. 3"
                  className="input tabular-nums"
                />
                <FieldHint>Fail when the server is further from a reference clock</FieldHint>
              </>
            )}
          </FormField>
        </div>
        <FieldHint>
          Either way the check fails when the server does not answer, turns the query away (kiss-of-death) or reports
          that it is not synchronised.
        </FieldHint>

        <ProbeTestRow
          configTest={configTest}
          onTest={testNow}
          loading={loading}
          locationIds={formData.location_ids}
          availableLocations={availableLocations}
          describeSuccess={describeTime}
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
        enabledDescription="Query the time server on this schedule"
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
        placeholder="infrastructure, time"
      />

      <FormActionBar
        summary={
          <PlanSummary
            errors={errors}
            parts={
              formData.host.trim()
                ? [
                    everyLabel(formData.interval_seconds),
                    <PlanTarget key="t">NTP {formData.host.trim()}</PlanTarget>,
                    formData.max_offset_ms.trim() && `offset within ${formData.max_offset_ms.trim()} ms`,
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
