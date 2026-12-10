import React, { useState } from 'react';
import type {
  AppConfig,
  BruteForceConfig,
  BruteForceRule,
  HostConfig,
  LoggingConfig,
  ProxyConfig,
  SecurityConfig,
} from '../../types';
import { api } from '../../api';
import {
  Checkbox,
  errorText,
  FieldRow,
  NumberInput,
  PageIntro,
  PasswordInput,
  SaveBar,
  Section,
  Select,
  TextInput,
  useDraftState,
} from './fields';
import { useConfirm } from '../modals/ConfirmModal';

const LOCKED_HELP = 'Set by an environment variable and applied at startup.';
const DEFAULT_BRUTE_FORCE: BruteForceConfig = {
  login: { enabled: true, maxAttempts: 3, lockoutMinutes: 30 },
  api: { enabled: true, maxAttempts: 3, lockoutMinutes: 30 },
};

interface GeneralPageProps {
  config: AppConfig;
  onSave: (next: AppConfig) => Promise<AppConfig>;
  onDirtyChange: (dirty: boolean) => void;
  onNotify: (msg: string, isError?: boolean) => void;
  onApiKey: (apiKey: string) => void;
}

export const GeneralPage: React.FC<GeneralPageProps> = ({
  config,
  onSave,
  onDirtyChange,
  onNotify,
  onApiKey,
}) => {
  const { confirm, dialog } = useConfirm();
  const { draft, setDraft, setBaseline, isDirty, saving, setSaving, commit } = useDraftState(
    config,
    onDirtyChange
  );
  const [regenerating, setRegenerating] = useState(false);
  const [clearingLockouts, setClearingLockouts] = useState(false);

  const bruteForce = draft.security.bruteForce ?? DEFAULT_BRUTE_FORCE;

  const patchHost = <K extends keyof HostConfig>(key: K, value: HostConfig[K]) => {
    setDraft((current) => ({ ...current, host: { ...current.host, [key]: value } }));
  };
  const patchSecurity = <K extends keyof SecurityConfig>(key: K, value: SecurityConfig[K]) => {
    setDraft((current) => ({ ...current, security: { ...current.security, [key]: value } }));
  };
  const patchBruteForce = <K extends keyof BruteForceRule>(
    target: keyof BruteForceConfig,
    key: K,
    value: BruteForceRule[K]
  ) => {
    setDraft((current) => {
      const bf = current.security.bruteForce ?? DEFAULT_BRUTE_FORCE;
      return {
        ...current,
        security: {
          ...current.security,
          bruteForce: {
            ...bf,
            [target]: { ...bf[target], [key]: value },
          },
        },
      };
    });
  };
  const patchProxy = <K extends keyof ProxyConfig>(key: K, value: ProxyConfig[K]) => {
    setDraft((current) => ({ ...current, proxy: { ...current.proxy, [key]: value } }));
  };
  const patchLogging = <K extends keyof LoggingConfig>(key: K, value: LoggingConfig[K]) => {
    setDraft((current) => ({ ...current, logging: { ...current.logging, [key]: value } }));
  };

  const handleSave = async () => {
    setSaving(true);
    try {
      const next: AppConfig = {
        ...draft,
        updates: { ...draft.updates, mechanism: 'docker' },
      };
      const saved = await onSave(next);
      commit(saved);
    } catch {
      // Parent already reported the error.
    } finally {
      setSaving(false);
    }
  };

  const handleRegenerate = async () => {
    const ok = await confirm({
      title: 'Regenerate API key',
      message: 'Regenerate the API key? Clients using the current key will need the new value.',
      confirmLabel: 'Regenerate',
    });
    if (!ok) return;
    setRegenerating(true);
    try {
      const res = await api.regenerateApiKey();
      setDraft((current) => ({
        ...current,
        security: { ...current.security, apiKey: res.apiKey },
      }));
      setBaseline((current) => ({
        ...current,
        security: { ...current.security, apiKey: res.apiKey },
      }));
      onApiKey(res.apiKey);
      onNotify('API key regenerated. Copy it now.');
    } catch (err) {
      onNotify(errorText(err, 'Failed to regenerate API key'), true);
    } finally {
      setRegenerating(false);
    }
  };

  const handleClearLockouts = async () => {
    setClearingLockouts(true);
    try {
      await api.clearAuthLockouts();
      onNotify('Active brute force lockouts cleared.');
    } catch (err) {
      onNotify(errorText(err, 'Failed to clear lockouts'), true);
    } finally {
      setClearingLockouts(false);
    }
  };

  return (
    <div>
      <PageIntro title="General" caption="Host, security, proxy, and logging. Backup and updates live under System." />

      {draft.host.pendingRestart ? (
        <p className="text-xs text-amber-200/90 bg-amber-500/10 border border-amber-500/20 rounded-lg px-3 py-2 mb-4">
          Bind address, port, or URL base changes apply the next time Replacearr starts.
        </p>
      ) : null}

      <Section title="Host">
        <FieldRow
          label="Bind Address"
          helpText={draft.host.bindAddressEnvLocked ? LOCKED_HELP : undefined}
        >
          <TextInput
            value={draft.host.bindAddress}
            disabled={draft.host.bindAddressEnvLocked}
            onChange={(value) => patchHost('bindAddress', value)}
          />
        </FieldRow>
        <FieldRow label="Port" helpText={draft.host.portEnvLocked ? LOCKED_HELP : undefined}>
          <NumberInput
            value={draft.host.port}
            disabled={draft.host.portEnvLocked}
            onChange={(value) => patchHost('port', value)}
          />
        </FieldRow>
        <FieldRow label="URL Base" helpText={draft.host.urlBaseEnvLocked ? LOCKED_HELP : undefined}>
          <TextInput
            value={draft.host.urlBase}
            disabled={draft.host.urlBaseEnvLocked}
            onChange={(value) => patchHost('urlBase', value)}
          />
        </FieldRow>
        <FieldRow label="Instance Name">
          <TextInput
            value={draft.host.instanceName}
            onChange={(value) => patchHost('instanceName', value)}
          />
        </FieldRow>
        <FieldRow label="Application URL">
          <TextInput
            value={draft.host.applicationUrl}
            onChange={(value) => patchHost('applicationUrl', value)}
          />
        </FieldRow>
      </Section>

      <Section title="Security">
        <FieldRow
          label="Authentication Method"
          helpText="Sign-in is the Users page. There is no shared single password."
        >
          <Select
            value="forms"
            disabled
            onChange={() => undefined}
            options={[{ value: 'forms', label: 'Forms' }]}
          />
        </FieldRow>
        <FieldRow label="Authentication Required">
          <Select
            value={draft.security.authenticationRequired}
            onChange={(value) => patchSecurity('authenticationRequired', value)}
            options={[
              { value: 'enabled', label: 'Enabled' },
              { value: 'disabledForLocalAddresses', label: 'Disabled for Local Addresses' },
            ]}
          />
        </FieldRow>
        <FieldRow label="Certificate Validation">
          <Select
            value={draft.security.certificateValidation}
            onChange={(value) => patchSecurity('certificateValidation', value)}
            options={[
              { value: 'enabled', label: 'Enabled' },
              { value: 'disabledForLocalAddresses', label: 'Disabled for Local Addresses' },
              { value: 'disabled', label: 'Disabled' },
            ]}
          />
        </FieldRow>
        <FieldRow label="API Key">
          <div className="space-y-2">
            <PasswordInput value={draft.security.apiKey} readOnly onChange={() => undefined} />
            <button
              type="button"
              onClick={() => void handleRegenerate()}
              disabled={regenerating}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-300 disabled:opacity-40"
            >
              {regenerating ? 'Regenerating...' : 'Regenerate'}
            </button>
          </div>
        </FieldRow>
        <FieldRow
          label="Login Brute Force Protection"
          helpText="Lock out an IP address after repeated failed user login attempts."
        >
          <Checkbox
            checked={bruteForce.login.enabled}
            label="Enabled"
            onChange={(value) => patchBruteForce('login', 'enabled', value)}
          />
        </FieldRow>
        <FieldRow
          label="Login Max Attempts"
          helpText="Failed login attempts before lockout (default: 3)."
        >
          <NumberInput
            value={bruteForce.login.maxAttempts}
            min={1}
            max={1000}
            disabled={!bruteForce.login.enabled}
            onChange={(value) => patchBruteForce('login', 'maxAttempts', value)}
          />
        </FieldRow>
        <FieldRow
          label="Login Lockout Duration (Minutes)"
          helpText="Minutes to lock out an IP after exceeding login attempts (default: 30)."
        >
          <NumberInput
            value={bruteForce.login.lockoutMinutes}
            min={1}
            max={10080}
            disabled={!bruteForce.login.enabled}
            onChange={(value) => patchBruteForce('login', 'lockoutMinutes', value)}
          />
        </FieldRow>
        <FieldRow
          label="API Brute Force Protection"
          helpText="Lock out an IP address after repeated failed API key or token authentication attempts."
        >
          <Checkbox
            checked={bruteForce.api.enabled}
            label="Enabled"
            onChange={(value) => patchBruteForce('api', 'enabled', value)}
          />
        </FieldRow>
        <FieldRow
          label="API Max Attempts"
          helpText="Failed API authentication attempts before lockout (default: 3)."
        >
          <NumberInput
            value={bruteForce.api.maxAttempts}
            min={1}
            max={1000}
            disabled={!bruteForce.api.enabled}
            onChange={(value) => patchBruteForce('api', 'maxAttempts', value)}
          />
        </FieldRow>
        <FieldRow
          label="API Lockout Duration (Minutes)"
          helpText="Minutes to lock out an IP after exceeding API attempts (default: 30)."
        >
          <NumberInput
            value={bruteForce.api.lockoutMinutes}
            min={1}
            max={10080}
            disabled={!bruteForce.api.enabled}
            onChange={(value) => patchBruteForce('api', 'lockoutMinutes', value)}
          />
        </FieldRow>
        <FieldRow
          label="Active Lockouts"
          helpText="Immediately unlock any IP addresses currently blocked by brute force rules."
        >
          <button
            type="button"
            onClick={() => void handleClearLockouts()}
            disabled={clearingLockouts}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-300 disabled:opacity-40"
          >
            {clearingLockouts ? 'Clearing...' : 'Clear Active Lockouts'}
          </button>
        </FieldRow>
      </Section>

      <Section
        title="SSL"
        caption="Replacearr does not terminate TLS in-process. Use a reverse proxy in front of the bind address."
      >
        <FieldRow label="Enable SSL">
          <Checkbox checked={draft.host.enableSsl} onChange={(value) => patchHost('enableSsl', value)} />
        </FieldRow>
        <FieldRow label="SSL Port">
          <NumberInput value={draft.host.sslPort} onChange={(value) => patchHost('sslPort', value)} />
        </FieldRow>
        <FieldRow label="SSL Certificate Path">
          <TextInput value={draft.host.sslCertPath} onChange={(value) => patchHost('sslCertPath', value)} />
        </FieldRow>
        <FieldRow label="SSL Key Path">
          <TextInput value={draft.host.sslKeyPath} onChange={(value) => patchHost('sslKeyPath', value)} />
        </FieldRow>
        <FieldRow label="SSL Certificate Password">
          <PasswordInput
            value={draft.host.sslCertPassword}
            onChange={(value) => patchHost('sslCertPassword', value)}
          />
        </FieldRow>
      </Section>

      <Section title="Proxy">
        <FieldRow label="Use Proxy">
          <Checkbox checked={draft.proxy.enabled} onChange={(value) => patchProxy('enabled', value)} />
        </FieldRow>
        <FieldRow label="Proxy Type">
          <Select
            value={draft.proxy.type}
            onChange={(value) => patchProxy('type', value)}
            options={[
              { value: 'http', label: 'HTTP' },
              { value: 'socks4', label: 'SOCKS4' },
              { value: 'socks5', label: 'SOCKS5' },
            ]}
          />
        </FieldRow>
        <FieldRow label="Hostname">
          <TextInput value={draft.proxy.hostname} onChange={(value) => patchProxy('hostname', value)} />
        </FieldRow>
        <FieldRow label="Port">
          <NumberInput value={draft.proxy.port} onChange={(value) => patchProxy('port', value)} />
        </FieldRow>
        <FieldRow label="Username">
          <TextInput value={draft.proxy.username} onChange={(value) => patchProxy('username', value)} />
        </FieldRow>
        <FieldRow label="Password">
          <PasswordInput value={draft.proxy.password} onChange={(value) => patchProxy('password', value)} />
        </FieldRow>
        <FieldRow label="Bypass Filter">
          <TextInput value={draft.proxy.bypassFilter} onChange={(value) => patchProxy('bypassFilter', value)} />
        </FieldRow>
        <FieldRow label="Bypass Local Addresses">
          <Checkbox
            checked={draft.proxy.bypassLocalAddresses}
            onChange={(value) => patchProxy('bypassLocalAddresses', value)}
          />
        </FieldRow>
      </Section>

      <Section title="Logging">
        <FieldRow label="Log Level">
          <Select
            value={draft.logging.logLevel}
            onChange={(value) => patchLogging('logLevel', value)}
            options={[
              { value: 'info', label: 'Info' },
              { value: 'debug', label: 'Debug' },
              { value: 'trace', label: 'Trace' },
            ]}
          />
        </FieldRow>
        <FieldRow label="Console Log Level">
          <Select
            value={draft.logging.consoleLogLevel}
            onChange={(value) => patchLogging('consoleLogLevel', value)}
            options={[
              { value: 'info', label: 'Info' },
              { value: 'debug', label: 'Debug' },
              { value: 'trace', label: 'Trace' },
            ]}
          />
        </FieldRow>
        <FieldRow label="Log Size Limit">
          <NumberInput
            value={draft.logging.logSizeLimit}
            onChange={(value) => patchLogging('logSizeLimit', value)}
          />
        </FieldRow>
        <FieldRow label="History Cleanup Days">
          <NumberInput
            value={draft.logging.historyCleanupDays}
            onChange={(value) => patchLogging('historyCleanupDays', value)}
          />
        </FieldRow>
        <FieldRow label="Log Indexer Response">
          <Checkbox
            checked={draft.logging.logIndexerResponse}
            onChange={(value) => patchLogging('logIndexerResponse', value)}
          />
        </FieldRow>
      </Section>

      <p className="text-xs text-slate-400 mb-4">
        Backup settings live under <span className="text-slate-200">System → Backup</span>. Check for
        Docker image updates under <span className="text-slate-200">System → Updates</span>.
      </p>

      <SaveBar disabled={!isDirty} saving={saving} onSave={() => void handleSave()} />
      {dialog}
    </div>
  );
};
