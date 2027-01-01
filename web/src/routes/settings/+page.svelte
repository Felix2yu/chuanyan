<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { resolve } from '$app/paths';
  import { getMaintenance, getSettings, rotateAdminToken, updateSettings } from '../../api/admin';
  import type { MaintenanceInfo, RuntimeSettings } from '../../api/types';
  import { isArrivalNotifyEnabled, setArrivalNotifyEnabled } from '../../lib/arrival-notify';
  import AppearancePanel from '../../lib/components/AppearancePanel.svelte';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import LanguageSwitch from '../../lib/components/LanguageSwitch.svelte';
  import PageHeader from '../../lib/components/PageHeader.svelte';
  import ToastViewport from '../../lib/components/ToastViewport.svelte';
  import { EventStream } from '../../lib/event-stream.svelte';
  import {
    formatAbsolute,
    formatBytes,
    formatDuration,
    formatNumber,
    formatRelative
  } from '../../lib/format';
  import { t } from '../../lib/i18n.svelte';
  import type { MessageKey } from '../../i18n/messages';
  import { auth } from '../../lib/auth.svelte';
  import { createToast } from '../../lib/toast.svelte';
  import { workspace, type HealthStatus } from '../../lib/workspace.svelte';

  const toasts = createToast();
  const push = toasts.push;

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

  let settings = $state<RuntimeSettings | null>(null);
  let maintenance = $state<MaintenanceInfo | null>(null);
  let runtimeError = $state('');
  let runtimeLoading = $state(true);
  let retentionMode = $state<RetentionMode>('duration');
  let retentionValue = $state(7);
  let retentionUnit = $state<DurationUnit>('day');
  let retentionTouched = $state(false);
  let saving = $state(false);
  let confirmRetention = $state(false);
  let confirmRotate = $state(false);
  let rotating = $state(false);
  let rotatedToken = $state<string | null>(null);
  let arrivalNotify = $state(isArrivalNotifyEnabled());

  const data = $derived(workspace.overview.data);
  const health = $derived(workspace.health);
  const healthInfo = $derived(healthCopy[health]);
  const initial = $derived(
    auth.user?.name?.trim().slice(0, 1).toUpperCase() || t('app.name').slice(0, 1).toUpperCase()
  );
  const permissions = $derived(auth.user?.permissions?.length ? auth.user.permissions : ['admin']);
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  const mcpEndpoint = `${origin}/mcp`;

  const envItems = $derived.by(() => {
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
  });

  const usagePercent = $derived.by(() => {
    if (!maintenance || maintenance.max_total_attachment_bytes <= 0) return null;
    return Math.min(
      100,
      Math.round((maintenance.attachment_bytes / maintenance.max_total_attachment_bytes) * 100)
    );
  });

  async function loadRuntime(silent = false): Promise<void> {
    // runtimeLoading 是展示态而非重取依赖，untrack 读。
    if (!silent && untrack(() => runtimeLoading) !== true) runtimeLoading = true;
    try {
      const [settingsData, maintenanceData] = await Promise.all([getSettings(), getMaintenance()]);
      settings = settingsData;
      maintenance = maintenanceData;
      runtimeError = '';
    } catch (err) {
      runtimeError = err instanceof Error ? err.message : t('settings.runtime.loadFailed');
    } finally {
      runtimeLoading = false;
    }
  }

  // 首次加载 + 回到前台静默刷新（原 useEffect [loadRuntime]）。
  $effect(() => {
    void loadRuntime();
    const handleFocus = () => void loadRuntime(true);
    window.addEventListener('focus', handleFocus);
    return () => window.removeEventListener('focus', handleFocus);
  });

  onMount(() => {
    const stream = new EventStream({
      onEvent: () => void loadRuntime(true)
    });
    return () => stream.destroy();
  });

  // 服务器上的保留时长变化时同步编辑器（用户已手动改过则不再覆盖）。
  $effect(() => {
    const current = settings;
    if (!current || retentionTouched) return;
    const split = splitDuration(current.retention_seconds);
    retentionMode = current.retention_seconds > 0 ? 'duration' : 'forever';
    retentionValue = current.retention_seconds > 0 ? split.value : 7;
    retentionUnit = current.retention_seconds > 0 ? split.unit : 'day';
  });

  async function handleSaveRetention(): Promise<void> {
    const current = settings;
    if (!current) return;
    if (retentionMode === 'duration' && (!Number.isFinite(retentionValue) || retentionValue <= 0)) {
      push(t('settings.runtime.durationInvalid'), 'danger');
      return;
    }
    const seconds =
      retentionMode === 'forever' ? 0 : Math.round(retentionValue * unitSeconds[retentionUnit]);
    saving = true;
    try {
      const result = await updateSettings(seconds);
      settings = result.settings;
      retentionTouched = false;
      push(
        t('settings.runtime.saved', { count: formatNumber(result.updated_messages) }),
        'success'
      );
      window.dispatchEvent(new Event('chuanyan:refresh'));
    } catch (err) {
      push(err instanceof Error ? err.message : t('settings.runtime.saveFailed'), 'danger');
    } finally {
      saving = false;
    }
  }

  function handleArrivalToggle(event: Event): void {
    const enabled = (event.target as HTMLInputElement).checked;
    if (enabled && typeof Notification !== 'undefined' && Notification.permission === 'default') {
      void Notification.requestPermission().then((permission) => {
        if (permission !== 'granted') {
          push(t('settings.notifyDenied'), 'danger');
          return;
        }
        setArrivalNotifyEnabled(true);
        arrivalNotify = true;
      });
      return;
    }
    if (enabled && Notification?.permission !== 'granted') {
      push(t('settings.notifyDenied'), 'danger');
      return;
    }
    setArrivalNotifyEnabled(enabled);
    arrivalNotify = enabled;
  }

  function copyRotatedToken(): void {
    const current = rotatedToken;
    if (!current) return;
    void navigator.clipboard.writeText(current).then(
      () => push(t('settings.rotateDialog.copied'), 'success'),
      () => push(t('settings.rotateDialog.copyFailed'), 'danger')
    );
  }
</script>

<div class="page">
  <PageHeader
    kicker={t('settings.eyebrow')}
    title={t('settings.title')}
    description={t('settings.description')}
  />

  <div class="settings-grid">
    <section class="panel settings-appearance">
      <div class="panel-heading">
        <span class="mono eyebrow">{t('settings.appearance')}</span>
        <h2>{t('settings.appearance.title')}</h2>
        <p>{t('settings.appearance.body')}</p>
      </div>
      <AppearancePanel showHeading={false} />
      <div class="language-row">
        <div>
          <h3>{t('settings.language.title')}</h3>
          <p>{t('settings.language.body')}</p>
        </div>
        <LanguageSwitch />
      </div>
      <div class="theme-preview" aria-hidden="true">
        <div class="theme-preview-head">
          <span class="mono">{t('settings.preview')}</span>
          <span class="preview-signal-dot"></span>
        </div>
        <h3>{t('settings.preview.title')}</h3>
        <p>{t('settings.preview.body')}</p>
        <div class="preview-tags">
          <span>build</span>
          <span>priority 4</span>
          <span>{t('settings.preview.justNow')}</span>
        </div>
      </div>
    </section>

    <section class="panel account-panel">
      <div class="panel-heading">
        <span class="mono eyebrow">{t('settings.account')}</span>
        <h2>{t('settings.account.title')}</h2>
      </div>
      <div class="account-row">
        <span class="avatar avatar--lg" aria-hidden="true">{initial}</span>
        <div>
          <h3>{auth.user?.name || t('auth.defaultAdmin')}</h3>
          <span class="mono account-role">
            {auth.user?.isAdmin ? t('settings.account.admin') : t('settings.account.member')}
          </span>
        </div>
      </div>
      <div class="permission-chips" aria-label={t('settings.permissions')}>
        {#each permissions as permission (permission)}
          <span class="chip mono">{permission}</span>
        {/each}
      </div>
      {#if auth.user?.topicPatterns?.length}
        <div class="pattern-block">
          <span class="mono eyebrow">{t('settings.topicScope')}</span>
          <div class="permission-chips">
            {#each auth.user.topicPatterns as pattern (pattern)}
              <span class="chip mono">{pattern}</span>
            {/each}
          </div>
        </div>
      {/if}
      <label class="checkbox-field">
        <input type="checkbox" checked={arrivalNotify} onchange={handleArrivalToggle} />
        {t('settings.notify')}
      </label>
      <div class="account-actions">
        <a href={resolve('/tokens')} class="btn btn-secondary">{t('settings.manageTokens')}</a>
        <button
          type="button"
          class="btn btn-secondary"
          onclick={() => (confirmRotate = true)}
          disabled={rotating}
        >
          <Icon name="Key" size={16} />
          {t('settings.rotate')}
        </button>
        <button type="button" class="btn btn-danger-ghost" onclick={() => void auth.logout()}>
          <Icon name="LogOut" size={16} />
          {t('settings.logout')}
        </button>
      </div>
    </section>

    <section class="panel mcp-panel">
      <div class="panel-heading">
        <span class="mono eyebrow">{t('settings.mcp')}</span>
        <h2>{t('settings.mcp.title')}</h2>
        <p>{t('settings.mcp.body')}</p>
      </div>
      <dl class="runtime-facts">
        <div>
          <dt>{t('settings.mcp.endpoint')}</dt>
          <dd class="mono">{mcpEndpoint}</dd>
        </div>
        <div>
          <dt>{t('settings.mcp.stdio')}</dt>
          <dd class="mono">chuanyan mcp --url {origin}</dd>
        </div>
        <div>
          <dt>{t('settings.mcp.permissions')}</dt>
          <dd>{t('settings.mcp.permissionsValue')}</dd>
        </div>
      </dl>
      <div class="account-actions">
        <button
          type="button"
          class="btn btn-secondary"
          onclick={() => {
            void navigator.clipboard.writeText(mcpEndpoint).then(
              () => push(t('settings.mcp.copied'), 'success'),
              () => push(t('settings.mcp.copyFailed'), 'danger')
            );
          }}
        >
          <Icon name="Check" size={16} />
          {t('settings.mcp.copy')}
        </button>
        <a href={resolve('/tokens')} class="btn btn-secondary">{t('settings.mcp.tokens')}</a>
      </div>
      <p class="field-hint">{t('settings.mcp.hint')}</p>
    </section>

    <section class="panel connection-panel">
      <div class="panel-heading">
        <span class="mono eyebrow">{t('settings.connection')}</span>
        <h2>{t('settings.connection.title')}</h2>
      </div>
      <div class="health-card is-{health}">
        <span class="health-icon">
          {#if health === 'offline'}
            <Icon name="WifiOff" size={20} />
          {:else}
            <Icon name="Wifi" size={20} />
          {/if}
        </span>
        <div>
          <h3>{t(healthInfo.labelKey)}</h3>
          <p>{t(healthInfo.detailKey)}</p>
        </div>
        <span class="status-dot"></span>
      </div>
      <dl class="connection-stats">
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
      <button type="button" class="btn btn-secondary" onclick={() => void workspace.refresh(false)}>
        <Icon name="Refresh" size={16} />
        {t('settings.connection.refresh')}
      </button>
    </section>

    <section class="panel runtime-panel">
      <div class="panel-heading">
        <span class="mono eyebrow">{t('settings.runtime')}</span>
        <h2>{t('settings.runtime.title')}</h2>
        <p>{t('settings.runtime.body')}</p>
      </div>

      {#if runtimeError}
        <div class="inline-error" role="alert">
          <span>{runtimeError}</span>
          <button type="button" class="text-button" onclick={() => void loadRuntime()}>
            {t('common.retry')}
          </button>
        </div>
      {/if}

      <div class="runtime-grid">
        <div class="retention-editor">
          <div class="retention-editor-head">
            <div>
              <span class="mono eyebrow">{t('settings.runtime.globalRetention')}</span>
              <h3>{t('settings.runtime.globalRetentionTitle')}</h3>
            </div>
          </div>
          <div class="segmented" role="tablist" aria-label={t('settings.runtime.modeAria')}>
            <button
              type="button"
              role="tab"
              aria-selected={retentionMode === 'forever'}
              class="segment{retentionMode === 'forever' ? ' is-active' : ''}"
              onclick={() => {
                retentionMode = 'forever';
                retentionTouched = true;
              }}
            >
              {t('settings.runtime.forever')}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={retentionMode === 'duration'}
              class="segment{retentionMode === 'duration' ? ' is-active' : ''}"
              onclick={() => {
                retentionMode = 'duration';
                retentionTouched = true;
              }}
            >
              {t('settings.runtime.duration')}
            </button>
          </div>
          {#if retentionMode === 'duration'}
            <div class="form-row">
              <label class="field">
                <span class="field-label">{t('settings.runtime.durationLabel')}</span>
                <input
                  class="input"
                  type="number"
                  min="1"
                  value={retentionValue}
                  oninput={(event) => {
                    retentionValue = Number((event.target as HTMLInputElement).value);
                    retentionTouched = true;
                  }}
                />
              </label>
              <label class="field">
                <span class="field-label">{t('settings.runtime.unit')}</span>
                <select
                  class="input"
                  value={retentionUnit}
                  onchange={(event) => {
                    retentionUnit = (event.target as HTMLSelectElement).value as DurationUnit;
                    retentionTouched = true;
                  }}
                >
                  <option value="minute">{t('unit.minute')}</option>
                  <option value="hour">{t('unit.hour')}</option>
                  <option value="day">{t('unit.day')}</option>
                </select>
              </label>
            </div>
          {/if}
          <p class="field-hint">
            {t('settings.runtime.current', {
              value: settings ? formatDuration(settings.retention_seconds) : '—'
            })}
          </p>
          <button
            type="button"
            class="btn btn-primary"
            onclick={() => (confirmRetention = true)}
            disabled={saving || !settings || !retentionTouched}
          >
            <Icon name="Check" size={16} />
            {saving ? t('settings.runtime.saving') : t('settings.runtime.save')}
          </button>
        </div>

        <div class="env-list">
          <div class="env-list-head">
            <span class="mono eyebrow">{t('settings.runtime.environment')}</span>
          </div>
          {#if runtimeLoading && !settings}
            <p class="field-hint">{t('settings.runtime.loadingEnv')}</p>
          {:else}
            {#each envItems as item (item.key)}
              <div class="env-item">
                <div class="env-item-copy">
                  <strong>{item.label}</strong>
                  <span class="mono env-name">{item.env}</span>
                </div>
                <div class="env-item-value">
                  <span>{item.value}</span>
                </div>
              </div>
            {/each}
          {/if}
          <p class="field-hint">{t('settings.runtime.envHint')}</p>
        </div>
      </div>
    </section>

    <section class="panel maintenance-panel">
      <div class="panel-heading maintenance-head">
        <div>
          <span class="mono eyebrow">{t('settings.maintenance')}</span>
          <h2>{t('settings.maintenance.title')}</h2>
          <p>{t('settings.maintenance.body')}</p>
        </div>
        <button
          type="button"
          class="btn btn-secondary"
          onclick={() => void loadRuntime()}
          disabled={runtimeLoading}
        >
          <Icon name="Refresh" size={16} />
          {t('settings.maintenance.refresh')}
        </button>
      </div>

      <div class="maintenance-grid">
        <div class="maintenance-card">
          <div class="maintenance-card-head">
            <Icon name="Clock" size={16} />
            <span>{t('settings.maintenance.lastCleanup')}</span>
          </div>
          {#if maintenance?.last_cleanup}
            <p class="maintenance-time">
              {formatAbsolute(maintenance.last_cleanup.at)}<span class="meta-inline">
                · {formatRelative(maintenance.last_cleanup.at)}
              </span>
            </p>
            <div class="cleanup-counts">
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
          {:else}
            <p class="maintenance-empty">{t('settings.maintenance.noCleanup')}</p>
          {/if}
        </div>

        <div class="maintenance-card">
          <div class="maintenance-card-head">
            <Icon name="Send" size={16} />
            <span>{t('settings.maintenance.usageTitle')}</span>
          </div>
          <p class="maintenance-time">
            {t('settings.maintenance.attachmentCount', {
              count: formatNumber(maintenance?.attachment_count ?? 0),
              size: formatBytes(maintenance?.attachment_bytes ?? 0)
            })}
          </p>
          <div class="usage-bar" aria-hidden="true">
            <span style="width: {usagePercent ?? 0}%"></span>
          </div>
          <p class="field-hint">
            {usagePercent === null
              ? t('settings.maintenance.noQuota')
              : t('settings.maintenance.usage', {
                  percent: usagePercent,
                  limit: formatBytes(maintenance?.max_total_attachment_bytes ?? 0)
                })}
          </p>
        </div>

        <div class="maintenance-card">
          <div class="maintenance-card-head">
            {#if health === 'offline'}
              <Icon name="WifiOff" size={16} />
            {:else}
              <Icon name="Wifi" size={16} />
            {/if}
            <span>{t('settings.maintenance.healthTitle')}</span>
          </div>
          <dl class="runtime-facts">
            <div>
              <dt>{t('settings.maintenance.healthStatus')}</dt>
              <dd class="health-inline is-{health}">{t(healthInfo.labelKey)}</dd>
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
          <p class="field-hint">{t('settings.maintenance.privacy')}</p>
        </div>
      </div>
    </section>

    <section class="panel quick-panel">
      <div class="panel-heading">
        <span class="mono eyebrow">{t('settings.shortcuts')}</span>
        <h2>{t('settings.shortcuts.title')}</h2>
      </div>
      <a href={resolve('/tokens')} class="quick-link">
        <span class="quick-icon"><Icon name="Key" size={18} /></span>
        <span>
          <strong>{t('settings.shortcuts.tokens')}</strong>
          <small>{t('settings.shortcuts.tokensHint')}</small>
        </span>
        <Icon name="ArrowRight" size={16} />
      </a>
      <a href={resolve('/rules')} class="quick-link">
        <span class="quick-icon"><Icon name="Branch" size={18} /></span>
        <span>
          <strong>{t('settings.shortcuts.rules')}</strong>
          <small>{t('settings.shortcuts.rulesHint')}</small>
        </span>
        <Icon name="ArrowRight" size={16} />
      </a>
      <a href={resolve('/deliveries')} class="quick-link">
        <span class="quick-icon"><Icon name="Send" size={18} /></span>
        <span>
          <strong>{t('settings.shortcuts.deliveries')}</strong>
          <small>{t('settings.shortcuts.deliveriesHint')}</small>
        </span>
        <Icon name="ArrowRight" size={16} />
      </a>
    </section>
  </div>

  <ConfirmDialog
    open={confirmRetention}
    title={t('settings.retentionConfirm.title')}
    description={t('settings.retentionConfirm.body')}
    confirmLabel={t('settings.retentionConfirm.confirm')}
    busy={saving}
    onCancel={() => (confirmRetention = false)}
    onConfirm={() => {
      confirmRetention = false;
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
    onCancel={() => (confirmRotate = false)}
    onConfirm={() => {
      confirmRotate = false;
      rotating = true;
      void rotateAdminToken()
        .then((result) => (rotatedToken = result.token))
        .catch((err) =>
          push(err instanceof Error ? err.message : t('settings.rotateFailed'), 'danger')
        )
        .finally(() => (rotating = false));
    }}
  />

  <Dialog
    open={Boolean(rotatedToken)}
    eyebrow={t('settings.rotateDialog.eyebrow')}
    title={t('settings.rotateDialog.title')}
    description={t('settings.rotateDialog.description')}
    onClose={() => {}}
  >
    <div class="secret-body">
      <div class="secret-value">
        <code class="mono">{rotatedToken}</code>
        <button type="button" class="btn btn-secondary" onclick={copyRotatedToken}>
          {t('settings.rotateDialog.copy')}
        </button>
      </div>
      <p class="form-notice">{t('settings.rotateDialog.notice')}</p>
      <button
        type="button"
        class="btn btn-primary"
        onclick={() => {
          rotatedToken = null;
          void auth.logout();
        }}
      >
        {t('settings.rotateDialog.done')}
      </button>
    </div>
  </Dialog>

  <ToastViewport toast={toasts.item} />
</div>
