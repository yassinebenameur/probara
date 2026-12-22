'use client';

import { useRef, useState } from 'react';
import { Monitor, CreateMonitorRequest, UpdateMonitorRequest, MailSecurity } from '@/lib/types';
import {
  MAIL_TYPE_META,
  type MailMonitorType,
  buildMailRequest,
  initialMailFormState,
  mailDefaultPort,
  storedMailPassword,
  validateMailForm,
} from '@/lib/monitor-form/mail';
import { monitorTypeLabel } from '@/lib/monitor-type-labels';
import FormField from '@/components/ui/FormField';
import SecretInput from './database/SecretInput';
import { AlertingSection } from './AlertingSection';
import ScheduleSection from './ScheduleSection';
import DependenciesField from './DependenciesField';
import {
  FieldHint,
  FormActionBar,
  FormPanel,
  LabelsSection,
  PlanSummary,
  PlanTarget,
  ToggleRow,
  downAfterLabel,
  everyLabel,
  revealFirstError,
  reportConstraintViolation,
  useClearErrorsOnEdit,
  useFollowEnabled,
} from './form-kit';

interface MailFormProps {
  monitor?: Monitor;
  initialData?: CreateMonitorRequest;
  onSubmit: (data: CreateMonitorRequest | UpdateMonitorRequest) => Promise<void>;
  onCancel?: () => void;
  loading?: boolean;
}

// One form for smtp, imap and pop3: the same target, TLS and login fields,
// plus SMTP's EHLO name and expected banner. Its state and request come from
// lib/monitor-form/mail.ts.
function MailForm({
  type,
  monitor,
  initialData,
  onSubmit,
  onCancel,
  loading = false,
}: MailFormProps & { type: MailMonitorType }) {
  const isEditMode = Boolean(monitor);
  const meta = MAIL_TYPE_META[type];
  const label = monitorTypeLabel(type);
  const storedPassword = storedMailPassword(type, monitor);

  const [formData, setFormData] = useState(() => initialMailFormState(type, monitor, initialData));
  const [passwordCleared, setPasswordCleared] = useState(false);
  const hasStoredPassword = storedPassword && !passwordCleared;

  const [errors, setErrors] = useState<Record<string, string>>({});
  useClearErrorsOnEdit(formData, setErrors);
  useFollowEnabled(monitor?.enabled, setFormData);
  const formRef = useRef<HTMLFormElement>(null);

  const tls = formData.security !== 'none';
  const defaultPort = mailDefaultPort(type, formData.security);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (reportConstraintViolation(formRef.current)) return;
    setErrors({});
    const newErrors = validateMailForm(type, formData, hasStoredPassword);
    if (Object.keys(newErrors).length > 0) {
      setErrors(newErrors);
      revealFirstError(formRef.current);
      return;
    }
    await onSubmit(buildMailRequest(type, formData, storedPassword, passwordCleared));
  };

  return (
    <form ref={formRef} onSubmit={handleSubmit} noValidate data-form-stack className="space-y-5">
      <FormPanel title="Target">
        <FormField label="Monitor name" required error={errors.name}>
          <input
            type="text"
            value={formData.name}
            onChange={(e) => setFormData({ ...formData, name: e.target.value })}
            placeholder={`${label} server`}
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
                    placeholder={meta.hostPlaceholder}
                    className="input font-mono"
                  />
                  <FieldHint>Hostname or IP address of the mail server</FieldHint>
                </>
              )}
            </FormField>
          </div>

          <FormField label="Port" error={errors.port}>
            {(control) => (
              <>
                <input
                  {...control}
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={65535}
                  value={formData.port}
                  onChange={(e) => setFormData({ ...formData, port: e.target.value })}
                  placeholder={String(defaultPort)}
                  className="input tabular-nums"
                />
                <FieldHint>Default {defaultPort}</FieldHint>
              </>
            )}
          </FormField>
        </div>

        <FormField label="Security" error={errors.security}>
          {(control) => (
            <>
              <select
                {...control}
                value={formData.security}
                onChange={(e) => setFormData({ ...formData, security: e.target.value as MailSecurity })}
                className="input"
              >
                <option value="tls">TLS from the first byte (port {meta.ports.tls})</option>
                <option value="starttls">
                  {meta.startTLSVerb} upgrade (port {meta.ports.starttls})
                </option>
                <option value="none">None: cleartext (port {meta.ports.none})</option>
              </select>
              <FieldHint>
                {formData.security === 'starttls'
                  ? `The server must advertise ${meta.startTLSVerb}; the check fails rather than continue in cleartext`
                  : formData.security === 'tls'
                    ? 'The TLS handshake comes before the greeting'
                    : 'Nothing is encrypted'}
              </FieldHint>
            </>
          )}
        </FormField>

        {tls && (
          <ToggleRow
            title="Skip certificate verification"
            description="Accept self-signed or mismatched certificates"
            checked={formData.tls_skip_verify}
            onChange={(v) => setFormData({ ...formData, tls_skip_verify: v })}
            tone="warning"
          />
        )}

        {tls && (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <FormField label="Certificate valid for at least" error={errors.tls_min_days_valid}>
              {(control) => (
                <>
                  <input
                    {...control}
                    type="number"
                    inputMode="numeric"
                    min={0}
                    value={formData.tls_min_days_valid}
                    onChange={(e) => setFormData({ ...formData, tls_min_days_valid: e.target.value })}
                    placeholder="Days, e.g. 14"
                    className="input tabular-nums"
                  />
                  <FieldHint>
                    Open a certificate-expiry alert when the server certificate or an intermediate it presents has fewer
                    days left; the check itself still passes
                  </FieldHint>
                </>
              )}
            </FormField>
            <FormField label="Server name (SNI)" error={errors.tls_server_name}>
              {(control) => (
                <>
                  <input
                    {...control}
                    type="text"
                    value={formData.tls_server_name}
                    onChange={(e) => setFormData({ ...formData, tls_server_name: e.target.value })}
                    placeholder={formData.host.trim() || meta.hostPlaceholder}
                    className="input font-mono"
                  />
                  <FieldHint>Name sent and verified in the handshake; defaults to the host</FieldHint>
                </>
              )}
            </FormField>
          </div>
        )}
      </FormPanel>

      <FormPanel
        title="Check"
        description="A check greets the server and, with a login, signs in. It never sends, reads or deletes mail."
      >
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <FormField label="Username" error={errors.username}>
            {(control) => (
              <>
                <input
                  {...control}
                  type="text"
                  value={formData.username}
                  onChange={(e) => setFormData({ ...formData, username: e.target.value })}
                  placeholder="monitor@example.com"
                  autoComplete="off"
                  className="input"
                />
                <FieldHint>Optional: leave blank to check the handshake only</FieldHint>
              </>
            )}
          </FormField>
          <FormField label="Password" error={errors.password}>
            <SecretInput
              value={formData.password}
              onChange={(v) => setFormData({ ...formData, password: v })}
              hasStored={hasStoredPassword}
              onClear={() => setPasswordCleared(true)}
              placeholder="••••••••"
              storedPlaceholder="Unchanged"
              ariaLabel="Password"
            />
            {!errors.password && (
              <p className="mt-1 text-xs text-slate-500">
                {hasStoredPassword ? 'Leave blank to keep the current password' : 'Stored encrypted, never displayed'}
              </p>
            )}
          </FormField>
        </div>

        {formData.security === 'none' && formData.username.trim() && (
          <ToggleRow
            title="Allow plaintext login"
            description="Send the username and password unencrypted. Prefer STARTTLS or TLS."
            checked={formData.allow_plaintext_auth}
            onChange={(v) => setFormData({ ...formData, allow_plaintext_auth: v })}
            tone="warning"
          />
        )}

        {type === 'smtp' && (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <FormField label="EHLO name" error={errors.ehlo_name}>
              {(control) => (
                <>
                  <input
                    {...control}
                    type="text"
                    value={formData.ehlo_name}
                    onChange={(e) => setFormData({ ...formData, ehlo_name: e.target.value })}
                    placeholder="probara.invalid"
                    className="input font-mono"
                  />
                  <FieldHint>Name the check introduces itself with</FieldHint>
                </>
              )}
            </FormField>
            <FormField label="Expected banner" error={errors.expect_banner}>
              {(control) => (
                <>
                  <input
                    {...control}
                    type="text"
                    value={formData.expect_banner}
                    onChange={(e) => setFormData({ ...formData, expect_banner: e.target.value })}
                    placeholder="ESMTP Postfix"
                    className="input"
                  />
                  <FieldHint>Text the 220 greeting must contain</FieldHint>
                </>
              )}
            </FormField>
          </div>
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
        enabledDescription={`Run ${label} checks on this schedule`}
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
        placeholder="production, mail, critical"
      />

      <FormActionBar
        summary={
          <PlanSummary
            errors={errors}
            parts={
              formData.host.trim()
                ? [
                    everyLabel(formData.interval_seconds),
                    <PlanTarget key="t">
                      {label} {formData.host.trim()}:{formData.port.trim() || defaultPort}
                    </PlanTarget>,
                    formData.username.trim() ? `${meta.checkVerb}, then sign in` : meta.checkVerb,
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

export function SmtpForm(props: MailFormProps) {
  return <MailForm type="smtp" {...props} />;
}

export function ImapForm(props: MailFormProps) {
  return <MailForm type="imap" {...props} />;
}

export function Pop3Form(props: MailFormProps) {
  return <MailForm type="pop3" {...props} />;
}
