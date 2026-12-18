import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';

import { getMaintenance, getSettings, rotateAdminToken, updateSettings } from '../api/admin';
import type { MaintenanceInfo, RuntimeSettings } from '../api/types';
import { useAuth } from '../auth/AuthProvider';
import {
  ArrowRightIcon,
  BranchIcon,
  CheckIcon,
  ClockIcon,
  KeyIcon,
  LogOutIcon,
  RefreshIcon,
  SendIcon,
  WifiIcon,
  WifiOffIcon
} from '../components/Icons';
import { ConfirmDialog, Dialog } from '../components/Dialog';
import { PageHeader } from '../components/PageHeader';
import { AppearancePanel } from '../components/ThemeControls';
import { ToastViewport, useToast } from '../components/Toast';
import { isArrivalNotifyEnabled, setArrivalNotifyEnabled } from '../hooks/useArrivalNotify';
import { useEventStream } from '../hooks/useEventStream';
import { useWorkspace, type HealthStatus } from '../hooks/useWorkspace';
import { useI18n } from '../i18n/I18nProvider';
import { LanguageSwitch } from '../i18n/LanguageSwitch';
import type { MessageKey } from '../i18n/messages';
import {
  formatAbsolute,
  formatBytes,
  formatDuration,
  formatNumber,
  formatRelative
} from '../lib/format';

const healthCopy: Record<HealthStatus, { labelKey: MessageKey; detailKey: MessageKey }> = {
  checking: { labelKey: 'settings.health.checking', detailKey: 'settings.health.checkingDetail' },
  online: { labelKey: 'settings.health.online', detailKey: 'settings.health.onlineDetail' },
  offline: { labelKey: 'settings.health.offline', detailKey: 'settings.health.offlineDetail' }
};

type RetentionMode = 'forever' | 'duration';
type DurationUnit = 'minute' | 'hour' | 'day';

const unitSeconds: Record<DurationUnit, number> = {
  minute: 60,
  hour: 3600,
  day: 86400
};

function splitDuration(seconds: number): { value: number; unit: DurationUnit } {
  if (seconds > 0 && seconds % 86400 === 0) return { value: seconds / 86400, unit: 'day' };
  if (seconds > 0 && seconds % 3600 === 0) return { value: seconds / 3600, unit: 'hour' };
  return { value: Math.max(1, Math.round(seconds / 60)), unit: 'minute' };
}

export function SettingsPage() {
  const { user, logout } = useAuth();
  const { overview, health, refreshOverview } = useWorkspace();
  const { toast, push } = useToast();
  const { t } = useI18n();
  const [settings, setSettings] = useState<RuntimeSettings | null>(null);
  const [maintenance, setMaintenance] = useState<MaintenanceInfo | null>(null);
  const [runtimeError, setRuntimeError] = useState('');
  const [runtimeLoading, setRuntimeLoading] = useState(true);
  const [retentionMode, setRetentionMode] = useState<RetentionMode>('duration');
  const [retentionValue, setRetentionValue] = useState(7);
  const [retentionUnit, setRetentionUnit] = useState<DurationUnit>('day');
  const [retentionTouched, setRetentionTouched] = useState(false);
  const [saving, setSaving] = useState(false);
  const [confirmRetention, setConfirmRetention] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [rotatedToken, setRotatedToken] = useState<string | null>(null);
  const [arrivalNotify, setArrivalNotify] = useState(() => isArrivalNotifyEnabled());

  const data = overview.data;
  const healthInfo = healthCopy[health];
  const initial =
    user?.name?.trim().slice(0, 1).toUpperCase() || t('app.name').slice(0, 1).toUpperCase();
  const permissions = user?.permissions?.length ? user.permissions : ['admin'];
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  const mcpEndpoint = `${origin}/mcp`;

  const loadRuntime = useCallback(
    async (silent = false) => {
      if (!silent) setRuntimeLoading(true);
      try {
        const [settingsData, maintenanceData] = await Promise.all([
          getSettings(),
          getMaintenance()
        ]);
        setSettings(settingsData);
        setMaintenance(maintenanceData);
        setRuntimeError('');
      } catch (err) {
        setRuntimeError(err instanceof Error ? err.message : t('settings.runtime.loadFailed'));
      } finally {
        setRuntimeLoading(false);
      }
    },
    [t]
  );

  useEffect(() => {
    void loadRuntime();
    const handleFocus = () => void loadRuntime(true);
    window.addEventListener('focus', handleFocus);
    return () => window.removeEventListener('focus', handleFocus);
  }, [loadRuntime]);

  useEventStream({
    onEvent: () => void loadRuntime(true)
  });

  useEffect(() => {
    if (!settings || retentionTouched) return;
    const split = splitDuration(settings.retention_seconds);
    setRetentionMode(settings.retention_seconds > 0 ? 'duration' : 'forever');
    setRetentionValue(settings.retention_seconds > 0 ? split.value : 7);
    setRetentionUnit(settings.retention_seconds > 0 ? split.unit : 'day');
  }, [settings, retentionTouched]);

  const envItems = useMemo(() => {
    if (!settings) return [];
    return [
      {
        key: 'max_message_bytes',
        label: t('settings.runtime.maxMessage'),
        env: 'CHUANYAN_MAX_MESSAGE_BYTES',
        value: formatBytes(settings.max_message_bytes)
      },
      {
        key: 'max_attachment_bytes',
        label: t('settings.runtime.maxAttachment'),
        env: 'CHUANYAN_MAX_ATTACHMENT_BYTES',
        value: formatBytes(settings.max_attachment_bytes)
      },
      {
        key: 'max_total_attachment_bytes',
        label: t('settings.runtime.maxTotal'),
        env: 'CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES',
        value:
          settings.max_total_attachment_bytes > 0
            ? formatBytes(settings.max_total_attachment_bytes)
            : t('settings.runtime.unlimited')
      },
      {
        key: 'cleanup_interval_seconds',
        label: t('settings.runtime.cleanupInterval'),
        env: 'CHUANYAN_CLEANUP_INTERVAL',
        value: formatDuration(settings.cleanup_interval_seconds)
      }
    ];
  }, [settings, t]);

  const usagePercent = useMemo(() => {
    if (!maintenance || maintenance.max_total_attachment_bytes <= 0) return null;
    return Math.min(
      100,
      Math.round((maintenance.attachment_bytes / maintenance.max_total_attachment_bytes) * 100)
    );
  }, [maintenance]);

  const handleSaveRetention = async () => {
    if (!settings) return;
    if (retentionMode === 'duration' && (!Number.isFinite(retentionValue) || retentionValue <= 0)) {
      push(t('settings.runtime.durationInvalid'), 'danger');
      return;
    }
    const seconds =
      retentionMode === 'forever' ? 0 : Math.round(retentionValue * unitSeconds[retentionUnit]);
    setSaving(true);
    try {
      const result = await updateSettings(seconds);
      setSettings(result.settings);
      setRetentionTouched(false);
      push(
        t('settings.runtime.saved', { count: formatNumber(result.updated_messages) }),
        'success'
      );
      window.dispatchEvent(new Event('chuanyan:refresh'));
    } catch (err) {
      push(err instanceof Error ? err.message : t('settings.runtime.saveFailed'), 'danger');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="page">
      <PageHeader
        kicker={t('settings.eyebrow')}
        title={t('settings.title')}
        description={t('settings.description')}
      />

      <div className="settings-grid">
        <section className="panel settings-appearance">
          <div className="panel-heading">
            <span className="mono eyebrow">{t('settings.appearance')}</span>
            <h2>{t('settings.appearance.title')}</h2>
            <p>{t('settings.appearance.body')}</p>
          </div>
          <AppearancePanel showHeading={false} />
          <div className="language-row">
            <div>
              <h3>{t('settings.language.title')}</h3>
              <p>{t('settings.language.body')}</p>
            </div>
            <LanguageSwitch />
          </div>
          <div className="theme-preview" aria-hidden="true">
            <div className="theme-preview-head">
              <span className="mono">{t('settings.preview')}</span>
              <span className="preview-signal-dot" />
            </div>
            <h3>{t('settings.preview.title')}</h3>
            <p>{t('settings.preview.body')}</p>
            <div className="preview-tags">
              <span>build</span>
              <span>priority 4</span>
              <span>{t('settings.preview.justNow')}</span>
            </div>
          </div>
        </section>

        <section className="panel account-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">{t('settings.account')}</span>
            <h2>{t('settings.account.title')}</h2>
          </div>
          <div className="account-row">
            <span className="avatar avatar--lg" aria-hidden="true">
              {initial}
            </span>
            <div>
              <h3>{user?.name || t('auth.defaultAdmin')}</h3>
              <span className="mono account-role">
                {user?.isAdmin ? t('settings.account.admin') : t('settings.account.member')}
              </span>
            </div>
          </div>
          <div className="permission-chips" aria-label={t('settings.permissions')}>
            {permissions.map((permission) => (
              <span key={permission} className="chip mono">
                {permission}
              </span>
            ))}
          </div>
          {user?.topicPatterns?.length ? (
            <div className="pattern-block">
              <span className="mono eyebrow">{t('settings.topicScope')}</span>
              <div className="permission-chips">
                {user.topicPatterns.map((pattern) => (
                  <span key={pattern} className="chip mono">
                    {pattern}
                  </span>
                ))}
              </div>
            </div>
          ) : null}
          <label className="checkbox-field">
            <input
              type="checkbox"
              checked={arrivalNotify}
              onChange={(event) => {
                const enabled = event.target.checked;
                if (
                  enabled &&
                  typeof Notification !== 'undefined' &&
                  Notification.permission === 'default'
                ) {
                  void Notification.requestPermission().then((permission) => {
                    if (permission !== 'granted') {
                      push(t('settings.notifyDenied'), 'danger');
                      return;
                    }
                    setArrivalNotifyEnabled(true);
                    setArrivalNotify(true);
                  });
                  return;
                }
                if (enabled && Notification?.permission !== 'granted') {
                  push(t('settings.notifyDenied'), 'danger');
                  return;
                }
                setArrivalNotifyEnabled(enabled);
                setArrivalNotify(enabled);
              }}
            />
            {t('settings.notify')}
          </label>
          <div className="account-actions">
            <Link to="/tokens" className="btn btn-secondary">
              {t('settings.manageTokens')}
            </Link>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setConfirmRotate(true)}
              disabled={rotating}
            >
              <KeyIcon size={16} />
              {t('settings.rotate')}
            </button>
            <button type="button" className="btn btn-danger-ghost" onClick={() => void logout()}>
              <LogOutIcon size={16} />
              {t('settings.logout')}
            </button>
          </div>
        </section>

        <section className="panel mcp-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">{t('settings.mcp')}</span>
            <h2>{t('settings.mcp.title')}</h2>
            <p>{t('settings.mcp.body')}</p>
          </div>
          <dl className="runtime-facts">
            <div>
              <dt>{t('settings.mcp.endpoint')}</dt>
              <dd className="mono">{mcpEndpoint}</dd>
            </div>
            <div>
              <dt>{t('settings.mcp.stdio')}</dt>
              <dd className="mono">chuanyan mcp --url {origin}</dd>
            </div>
            <div>
              <dt>{t('settings.mcp.permissions')}</dt>
              <dd>{t('settings.mcp.permissionsValue')}</dd>
            </div>
          </dl>
          <div className="account-actions">
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => {
                void navigator.clipboard.writeText(mcpEndpoint).then(
                  () => push(t('settings.mcp.copied'), 'success'),
                  () => push(t('settings.mcp.copyFailed'), 'danger')
                );
              }}
            >
              <CheckIcon size={16} />
              {t('settings.mcp.copy')}
            </button>
            <Link to="/tokens" className="btn btn-secondary">
              {t('settings.mcp.tokens')}
            </Link>
          </div>
          <p className="field-hint">{t('settings.mcp.hint')}</p>
        </section>

        <section className="panel connection-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">{t('settings.connection')}</span>
            <h2>{t('settings.connection.title')}</h2>
          </div>
          <div className={`health-card is-${health}`}>
            <span className="health-icon">
              {health === 'offline' ? <WifiOffIcon size={20} /> : <WifiIcon size={20} />}
            </span>
            <div>
              <h3>{t(healthInfo.labelKey)}</h3>
              <p>{t(healthInfo.detailKey)}</p>
            </div>
            <span className="status-dot" />
          </div>
          <dl className="connection-stats">
            <div>
              <dt>{t('settings.connection.unread')}</dt>
              <dd>{data?.unread ?? '—'}</dd>
            </div>
            <div>
              <dt>{t('settings.connection.messages')}</dt>
              <dd>{data?.messages ?? '—'}</dd>
            </div>
            <div>
              <dt>{t('settings.connection.topics')}</dt>
              <dd>{data?.topics ?? '—'}</dd>
            </div>
            <div>
              <dt>{t('settings.connection.pending')}</dt>
              <dd>{data?.pending_deliveries ?? '—'}</dd>
            </div>
          </dl>
          <button type="button" className="btn btn-secondary" onClick={refreshOverview}>
            <RefreshIcon size={16} />
            {t('settings.connection.refresh')}
          </button>
        </section>

        <section className="panel runtime-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">{t('settings.runtime')}</span>
            <h2>{t('settings.runtime.title')}</h2>
            <p>{t('settings.runtime.body')}</p>
          </div>

          {runtimeError && (
            <div className="inline-error" role="alert">
              <span>{runtimeError}</span>
              <button type="button" className="text-button" onClick={() => void loadRuntime()}>
                {t('common.retry')}
              </button>
            </div>
          )}

          <div className="runtime-grid">
            <div className="retention-editor">
              <div className="retention-editor-head">
                <div>
                  <span className="mono eyebrow">{t('settings.runtime.globalRetention')}</span>
                  <h3>{t('settings.runtime.globalRetentionTitle')}</h3>
                </div>
              </div>
              <div className="segmented" role="tablist" aria-label={t('settings.runtime.modeAria')}>
                <button
                  type="button"
                  role="tab"
                  aria-selected={retentionMode === 'forever'}
                  className={`segment${retentionMode === 'forever' ? ' is-active' : ''}`}
                  onClick={() => {
                    setRetentionMode('forever');
                    setRetentionTouched(true);
                  }}
                >
                  {t('settings.runtime.forever')}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={retentionMode === 'duration'}
                  className={`segment${retentionMode === 'duration' ? ' is-active' : ''}`}
                  onClick={() => {
                    setRetentionMode('duration');
                    setRetentionTouched(true);
                  }}
                >
                  {t('settings.runtime.duration')}
                </button>
              </div>
              {retentionMode === 'duration' && (
                <div className="form-row">
                  <label className="field">
                    <span className="field-label">{t('settings.runtime.durationLabel')}</span>
                    <input
                      className="input"
                      type="number"
                      min={1}
                      value={retentionValue}
                      onChange={(event) => {
                        setRetentionValue(Number(event.target.value));
                        setRetentionTouched(true);
                      }}
                    />
                  </label>
                  <label className="field">
                    <span className="field-label">{t('settings.runtime.unit')}</span>
                    <select
                      className="input"
                      value={retentionUnit}
                      onChange={(event) => {
                        setRetentionUnit(event.target.value as DurationUnit);
                        setRetentionTouched(true);
                      }}
                    >
                      <option value="minute">{t('unit.minute')}</option>
                      <option value="hour">{t('unit.hour')}</option>
                      <option value="day">{t('unit.day')}</option>
                    </select>
                  </label>
                </div>
              )}
              <p className="field-hint">
                {t('settings.runtime.current', {
                  value: settings ? formatDuration(settings.retention_seconds) : '—'
                })}
              </p>
              <button
                type="button"
                className="btn btn-primary"
                onClick={() => setConfirmRetention(true)}
                disabled={saving || !settings || !retentionTouched}
              >
                <CheckIcon size={16} />
                {saving ? t('settings.runtime.saving') : t('settings.runtime.save')}
              </button>
            </div>

            <div className="env-list">
              <div className="env-list-head">
                <span className="mono eyebrow">{t('settings.runtime.environment')}</span>
              </div>
              {runtimeLoading && !settings ? (
                <p className="field-hint">{t('settings.runtime.loadingEnv')}</p>
              ) : (
                envItems.map((item) => (
                  <div className="env-item" key={item.key}>
                    <div className="env-item-copy">
                      <strong>{item.label}</strong>
                      <span className="mono env-name">{item.env}</span>
                    </div>
                    <div className="env-item-value">
                      <span>{item.value}</span>
                    </div>
                  </div>
                ))
              )}
              <p className="field-hint">{t('settings.runtime.envHint')}</p>
            </div>
          </div>
        </section>

        <section className="panel maintenance-panel">
          <div className="panel-heading maintenance-head">
            <div>
              <span className="mono eyebrow">{t('settings.maintenance')}</span>
              <h2>{t('settings.maintenance.title')}</h2>
              <p>{t('settings.maintenance.body')}</p>
            </div>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => void loadRuntime()}
              disabled={runtimeLoading}
            >
              <RefreshIcon size={16} />
              {t('settings.maintenance.refresh')}
            </button>
          </div>

          <div className="maintenance-grid">
            <div className="maintenance-card">
              <div className="maintenance-card-head">
                <ClockIcon size={16} />
                <span>{t('settings.maintenance.lastCleanup')}</span>
              </div>
              {maintenance?.last_cleanup ? (
                <>
                  <p className="maintenance-time">
                    {formatAbsolute(maintenance.last_cleanup.at)}
                    <span className="meta-inline">
                      {' '}
                      · {formatRelative(maintenance.last_cleanup.at)}
                    </span>
                  </p>
                  <div className="cleanup-counts">
                    <span>
                      <strong>{formatNumber(maintenance.last_cleanup.projections)}</strong>
                      <small>{t('settings.maintenance.projections')}</small>
                    </span>
                    <span>
                      <strong>{formatNumber(maintenance.last_cleanup.events)}</strong>
                      <small>{t('settings.maintenance.events')}</small>
                    </span>
                    <span>
                      <strong>{formatNumber(maintenance.last_cleanup.attachments)}</strong>
                      <small>{t('settings.maintenance.attachments')}</small>
                    </span>
                  </div>
                </>
              ) : (
                <p className="maintenance-empty">{t('settings.maintenance.noCleanup')}</p>
              )}
            </div>

            <div className="maintenance-card">
              <div className="maintenance-card-head">
                <SendIcon size={16} />
                <span>{t('settings.maintenance.usageTitle')}</span>
              </div>
              <p className="maintenance-time">
                {t('settings.maintenance.attachmentCount', {
                  count: formatNumber(maintenance?.attachment_count ?? 0),
                  size: formatBytes(maintenance?.attachment_bytes ?? 0)
                })}
              </p>
              <div className="usage-bar" aria-hidden="true">
                <span style={{ width: `${usagePercent ?? 0}%` }} />
              </div>
              <p className="field-hint">
                {usagePercent === null
                  ? t('settings.maintenance.noQuota')
                  : t('settings.maintenance.usage', {
                      percent: usagePercent,
                      limit: formatBytes(maintenance?.max_total_attachment_bytes ?? 0)
                    })}
              </p>
            </div>

            <div className="maintenance-card">
              <div className="maintenance-card-head">
                {health === 'offline' ? <WifiOffIcon size={16} /> : <WifiIcon size={16} />}
                <span>{t('settings.maintenance.healthTitle')}</span>
              </div>
              <dl className="runtime-facts">
                <div>
                  <dt>{t('settings.maintenance.healthStatus')}</dt>
                  <dd className={`health-inline is-${health}`}>{t(healthInfo.labelKey)}</dd>
                </div>
                <div>
                  <dt>{t('settings.maintenance.globalRetention')}</dt>
                  <dd>{settings ? formatDuration(settings.retention_seconds) : '—'}</dd>
                </div>
                <div>
                  <dt>{t('settings.maintenance.cleanupInterval')}</dt>
                  <dd>{settings ? formatDuration(settings.cleanup_interval_seconds) : '—'}</dd>
                </div>
                <div>
                  <dt>{t('settings.maintenance.pending')}</dt>
                  <dd>{data?.pending_deliveries ?? '—'}</dd>
                </div>
              </dl>
              <p className="field-hint">{t('settings.maintenance.privacy')}</p>
            </div>
          </div>
        </section>

        <section className="panel quick-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">{t('settings.shortcuts')}</span>
            <h2>{t('settings.shortcuts.title')}</h2>
          </div>
          <Link to="/tokens" className="quick-link">
            <span className="quick-icon">
              <KeyIcon size={18} />
            </span>
            <span>
              <strong>{t('settings.shortcuts.tokens')}</strong>
              <small>{t('settings.shortcuts.tokensHint')}</small>
            </span>
            <ArrowRightIcon size={16} />
          </Link>
          <Link to="/rules" className="quick-link">
            <span className="quick-icon">
              <BranchIcon size={18} />
            </span>
            <span>
              <strong>{t('settings.shortcuts.rules')}</strong>
              <small>{t('settings.shortcuts.rulesHint')}</small>
            </span>
            <ArrowRightIcon size={16} />
          </Link>
          <Link to="/deliveries" className="quick-link">
            <span className="quick-icon">
              <SendIcon size={18} />
            </span>
            <span>
              <strong>{t('settings.shortcuts.deliveries')}</strong>
              <small>{t('settings.shortcuts.deliveriesHint')}</small>
            </span>
            <ArrowRightIcon size={16} />
          </Link>
        </section>
      </div>

      <ConfirmDialog
        open={confirmRetention}
        title={t('settings.retentionConfirm.title')}
        description={t('settings.retentionConfirm.body')}
        confirmLabel={t('settings.retentionConfirm.confirm')}
        busy={saving}
        onCancel={() => setConfirmRetention(false)}
        onConfirm={() => {
          setConfirmRetention(false);
          void handleSaveRetention();
        }}
      />

      <ConfirmDialog
        open={confirmRotate}
        title={t('settings.rotateConfirm.title')}
        description={t('settings.rotateConfirm.body')}
        confirmLabel={t('settings.rotateConfirm.confirm')}
        danger
        busy={rotating}
        onCancel={() => setConfirmRotate(false)}
        onConfirm={() => {
          setConfirmRotate(false);
          setRotating(true);
          void rotateAdminToken()
            .then((result) => setRotatedToken(result.token))
            .catch((err) =>
              push(err instanceof Error ? err.message : t('settings.rotateFailed'), 'danger')
            )
            .finally(() => setRotating(false));
        }}
      />

      <Dialog
        open={Boolean(rotatedToken)}
        eyebrow={t('settings.rotateDialog.eyebrow')}
        title={t('settings.rotateDialog.title')}
        description={t('settings.rotateDialog.description')}
        onClose={() => undefined}
      >
        <div className="secret-body">
          <div className="secret-value">
            <code className="mono">{rotatedToken}</code>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => {
                if (!rotatedToken) return;
                void navigator.clipboard.writeText(rotatedToken).then(
                  () => push(t('settings.rotateDialog.copied'), 'success'),
                  () => push(t('settings.rotateDialog.copyFailed'), 'danger')
                );
              }}
            >
              {t('settings.rotateDialog.copy')}
            </button>
          </div>
          <p className="form-notice">{t('settings.rotateDialog.notice')}</p>
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => {
              setRotatedToken(null);
              void logout();
            }}
          >
            {t('settings.rotateDialog.done')}
          </button>
        </div>
      </Dialog>

      <ToastViewport toast={toast} />
    </div>
  );
}
