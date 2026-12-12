'use client';

import { useRef, useState } from 'react';
import { Pin } from 'lucide-react';
import { getMonitorResults } from '@/lib/api';
import { errorMessage } from '@/lib/errors';
import { formatDateTime } from '@/lib/format';
import { Monitor, CreateMonitorRequest, UpdateMonitorRequest } from '@/lib/types';
import {
  SSH_DEFAULT_PORT,
  SshCredentialMode,
  buildSshRequest,
  initialSshFormState,
  latestObservedSshHostKey,
  sshFormErrors,
  sshPinUnavailableReason,
  storedSshSecrets,
} from '@/lib/monitor-form/ssh';
import FormField from '@/components/ui/FormField';
import Button from '@/components/ui/Button';
import SegmentedControl from '@/components/ui/SegmentedControl';
import { AlertingSection } from './AlertingSection';
import ScheduleSection from './ScheduleSection';
import DependenciesField from './DependenciesField';
import SecretInput from './database/SecretInput';
import {
  FieldHint,
  FormActionBar,
  FormPanel,
  FormRow,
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

interface SshFormProps {
  monitor?: Monitor;
  initialData?: CreateMonitorRequest;
  onSubmit: (data: CreateMonitorRequest | UpdateMonitorRequest) => Promise<void>;
  onCancel?: () => void;
  loading?: boolean;
}

const CREDENTIAL_OPTIONS = [
  { value: 'none', label: 'No login', title: 'Key exchange only: banner and host key' },
  { value: 'password', label: 'Password' },
  { value: 'key', label: 'Private key' },
] as const;

// Results the pin action looks through for a recorded host key: a run of
// refused connections records none.
const PIN_RESULTS_LIMIT = 20;

export default function SshForm({ monitor, initialData, onSubmit, onCancel, loading = false }: SshFormProps) {
  const isEditMode = Boolean(monitor);
  const [stored] = useState(() => storedSshSecrets(monitor));
  const [formData, setFormData] = useState(() => initialSshFormState(monitor, initialData));
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [pinState, setPinState] = useState<{ busy: boolean; note: string }>({ busy: false, note: '' });
  useClearErrorsOnEdit(formData, setErrors);
  useFollowEnabled(monitor?.enabled, setFormData);
  const formRef = useRef<HTMLFormElement>(null);

  const mode = formData.credential_mode;
  const pinUnavailable = sshPinUnavailableReason(formData, monitor);

  // Copies the fingerprint the latest check saw, and says which check that
  // was (when, from where, and whether it failed). Trust on first use: the
  // operator is pinning whatever answered, so the hint says to compare it
  // with the server's own (ssh-keygen -lf) when that matters.
  const pinCurrentHostKey = async () => {
    if (!monitor || pinUnavailable) return;
    setPinState({ busy: true, note: '' });
    try {
      const response = await getMonitorResults(monitor.id, { limit: PIN_RESULTS_LIMIT });
      const seen = latestObservedSshHostKey(response.results);
      if (seen) {
        setFormData((prev) => ({ ...prev, host_key_sha256: seen.key }));
        const where = seen.locationName ? `from ${seen.locationName}` : 'from the default fleet';
        const type = seen.keyType ? `${seen.keyType} key` : 'Key';
        setPinState({
          busy: false,
          note: `${type} seen by the check at ${formatDateTime(seen.checkedAt)} ${where}${
            seen.failed ? ' (a failed check: make sure this is the key you expect)' : ''
          }. Save to pin it`,
        });
      } else {
        setPinState({ busy: false, note: 'No recent check recorded a host key yet. Run the check, then try again.' });
      }
    } catch (err) {
      setPinState({ busy: false, note: errorMessage(err, 'Could not load the latest results') });
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (reportConstraintViolation(formRef.current)) return;
    setErrors({});

    const newErrors: Record<string, string> = {};
    if (!formData.name.trim()) newErrors.name = 'Name is required';
    if (!formData.host.trim()) newErrors.host = 'Host is required';
    if (formData.port < 1 || formData.port > 65535) newErrors.port = 'Port must be between 1 and 65535';
    if (formData.timeout_seconds >= formData.interval_seconds) {
      newErrors.timeout_seconds = 'Timeout must be less than interval';
    }
    Object.assign(newErrors, sshFormErrors(formData, stored));

    if (Object.keys(newErrors).length > 0) {
      setErrors(newErrors);
      revealFirstError(formRef.current);
      return;
    }

    await onSubmit(buildSshRequest(formData, stored));
  };

  return (
    <form ref={formRef} onSubmit={handleSubmit} noValidate data-form-stack className="space-y-5">
      <FormPanel title="Target">
        <FormField label="Monitor name" required error={errors.name}>
          <input
            type="text"
            value={formData.name}
            onChange={(e) => setFormData({ ...formData, name: e.target.value })}
            placeholder="Bastion SSH"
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
                    onChange={(e) => setFormData({ ...formData, host: e.target.value })}
                    placeholder="bastion.example.com"
                    className="input font-mono"
                  />
                  <FieldHint>Hostname or IP address of the SSH server</FieldHint>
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
                  onChange={(e) => setFormData({ ...formData, port: parseInt(e.target.value, 10) || 0 })}
                  min={1}
                  max={65535}
                  placeholder={String(SSH_DEFAULT_PORT)}
                  className="input tabular-nums"
                />
                <FieldHint>Default {SSH_DEFAULT_PORT}</FieldHint>
              </>
            )}
          </FormField>
        </div>

        <FormField label="Pinned host key (optional)" error={errors.host_key_sha256}>
          {(control) => (
            <>
              <div className="flex flex-wrap items-start gap-2">
                <input
                  {...control}
                  type="text"
                  value={formData.host_key_sha256}
                  onChange={(e) => setFormData({ ...formData, host_key_sha256: e.target.value })}
                  placeholder="SHA256:…"
                  spellCheck={false}
                  autoComplete="off"
                  className="input min-w-0 flex-1 font-mono"
                />
                {isEditMode && (
                  <Button
                    type="button"
                    variant="subtle"
                    icon={<Pin strokeWidth={1.75} />}
                    loading={pinState.busy}
                    disabled={pinState.busy || Boolean(pinUnavailable)}
                    title={pinUnavailable}
                    onClick={pinCurrentHostKey}
                  >
                    Pin current host key
                  </Button>
                )}
              </div>
              <FieldHint>
                {(isEditMode && pinUnavailable) ||
                  pinState.note ||
                  (isEditMode
                    ? 'Fail the check when the server presents another key. Pin the key of the type shown under Server on the monitor page (ed25519 first, as OpenSSH). "Pin current host key" copies the fingerprint the latest check saw; compare it with ssh-keygen -lf on the server if the path to it is not trusted'
                    : 'Fail the check when the server presents another key. Paste the fingerprint ssh-keygen -lf prints for the key type the check negotiates (ed25519 first, as OpenSSH), or save first and pin the key the first check sees')}
              </FieldHint>
            </>
          )}
        </FormField>

        <FormRow
          title="Login"
          description={
            mode === 'none'
              ? 'Key exchange only: the check records the banner and host key, and a server that refuses anonymous login still passes'
              : 'Log in and require it to succeed. No session, command or forwarding is opened; the connection closes right after'
          }
          control={({ titleId, descriptionId }) => (
            <SegmentedControl
              options={CREDENTIAL_OPTIONS}
              value={mode}
              onChange={(v: SshCredentialMode) => setFormData({ ...formData, credential_mode: v })}
              labelledBy={titleId}
              describedBy={descriptionId}
            />
          )}
        />

        {mode !== 'none' && (
          <FormField label="Username" required error={errors.username}>
            <input
              type="text"
              value={formData.username}
              onChange={(e) => setFormData({ ...formData, username: e.target.value })}
              placeholder="monitor"
              autoComplete="off"
              className="input font-mono"
            />
          </FormField>
        )}

        {mode === 'password' && (
          <FormField label="Password" required error={errors.password}>
            <>
              <SecretInput
                value={formData.password}
                onChange={(v) => setFormData({ ...formData, password: v })}
                hasStored={stored.password}
                placeholder="Password"
                storedPlaceholder="Stored password (leave blank to keep)"
                ariaLabel="Password"
                mono
              />
              <FieldHint>
                Uses the SSH password method (not keyboard-interactive). Stored encrypted, never displayed
              </FieldHint>
            </>
          </FormField>
        )}

        {mode === 'key' && (
          <>
            <FormField label="Private key (PEM)" required error={errors.private_key}>
              {(control) => (
                <>
                  <textarea
                    {...control}
                    rows={5}
                    value={formData.private_key}
                    onChange={(e) => setFormData({ ...formData, private_key: e.target.value })}
                    placeholder={
                      stored.privateKey
                        ? 'A key is stored. Leave blank to keep it, or paste a new one'
                        : '-----BEGIN OPENSSH PRIVATE KEY-----\n…\n-----END OPENSSH PRIVATE KEY-----'
                    }
                    spellCheck={false}
                    autoComplete="off"
                    className="input min-h-[104px] font-mono"
                  />
                  <FieldHint>Stored encrypted, never displayed. Use a key dedicated to monitoring</FieldHint>
                </>
              )}
            </FormField>
            <FormField label="Key passphrase (optional)">
              <SecretInput
                value={formData.private_key_passphrase}
                onChange={(v) => setFormData({ ...formData, private_key_passphrase: v })}
                // A newly pasted key with a blank passphrase drops the
                // stored one (buildSshRequest sends "").
                hasStored={stored.passphrase && !formData.passphrase_cleared && !formData.private_key.trim()}
                onClear={() => setFormData({ ...formData, passphrase_cleared: true })}
                placeholder="Only for an encrypted key"
                storedPlaceholder="Stored passphrase (leave blank to keep)"
                ariaLabel="Key passphrase"
                mono
              />
            </FormField>
          </>
        )}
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
        }}
        enabled={formData.enabled}
        onEnabledChange={(v) => setFormData((prev) => ({ ...prev, enabled: v }))}
        enabledDescription="Run SSH checks on this schedule"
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
        onTagsChange={(v) => setFormData({ ...formData, tags: v })}
        placeholder="production, bastion, critical"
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
                      SSH {formData.host.trim()}:{formData.port}
                    </PlanTarget>,
                    mode !== 'none' && 'with login',
                    formData.host_key_sha256.trim() && 'host key pinned',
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
