<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { listDeliveries, listRules, retryDelivery } from '../../api/admin';
  import type { Delivery, DeliveryStatus, Rule } from '../../api/types';
  import { EventStream } from '../../lib/event-stream.svelte';
  import { formatAbsolute, formatNumber, formatRelative } from '../../lib/format';
  import { t } from '../../lib/i18n.svelte';
  import type { MessageKey } from '../../i18n/messages';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import InlineError from '../../lib/components/InlineError.svelte';
  import PageHeader from '../../lib/components/PageHeader.svelte';
  import Skeleton from '../../lib/components/Skeleton.svelte';
  import ToastViewport from '../../lib/components/ToastViewport.svelte';
  import { createToast } from '../../lib/toast.svelte';

  const toasts = createToast();
  const push = toasts.push;

  const statusOptions: Array<{ value: DeliveryStatus | ''; labelKey: MessageKey }> = [
    { value: '', labelKey: 'deliveries.filter.all' },
    { value: 'pending', labelKey: 'deliveries.filter.pending' },
    { value: 'retry', labelKey: 'deliveries.filter.retry' },
    { value: 'success', labelKey: 'deliveries.filter.success' },
    { value: 'dead', labelKey: 'deliveries.filter.dead' }
  ];

  const statusLabels: Record<DeliveryStatus, MessageKey> = {
    pending: 'deliveries.status.pending',
    retry: 'deliveries.status.retry',
    success: 'deliveries.status.success',
    dead: 'deliveries.status.dead'
  };

  let deliveries = $state<Delivery[]>([]);
  let rules = $state<Rule[]>([]);
  let status = $state<'loading' | 'ready' | 'error'>('loading');
  let error = $state('');
  let filter = $state<DeliveryStatus | ''>('');
  let ruleFilter = $state<number | ''>('');
  let selected = $state<Delivery | null>(null);
  let retrying = $state<number | null>(null);
  let pendingRetry = $state<Delivery | null>(null);
  // 卸载后放弃在途回写（原 alive ref；Svelte 下写已销毁组件的状态无副作用，保留语义一致）。
  let alive = true;

  const counts = $derived.by(() => {
    const summary: Record<string, number> = { all: deliveries.length };
    for (const delivery of deliveries) {
      summary[delivery.status] = (summary[delivery.status] ?? 0) + 1;
    }
    return summary;
  });

  async function load(silent = false): Promise<void> {
    // status 只作展示态，不是重取依赖（原 React 函数式 setState 语义），用 untrack 读。
    if (!silent && untrack(() => status) !== 'ready') status = 'loading';
    try {
      const data = await listDeliveries({
        status: filter,
        rule_id: ruleFilter === '' ? undefined : ruleFilter,
        limit: 100
      });
      if (!alive) return;
      deliveries = data.deliveries;
      status = 'ready';
      error = '';
    } catch (err) {
      if (!alive) return;
      error = err instanceof Error ? err.message : t('deliveries.loadFailed');
      status = 'error';
    }
  }

  // 筛选变化时重取（原 useEffect [load]；load 同步读 filter/ruleFilter 即依赖）。
  $effect(() => {
    void load();
  });

  $effect(() => {
    void listRules()
      .then((data) => (rules = data.rules))
      .catch(() => {
        // 规则筛选是辅助信息，失败时保留空列表。
      });
  });

  onMount(() => {
    const stream = new EventStream({
      onEvent: () => void load(true)
    });
    return () => {
      alive = false;
      stream.destroy();
    };
  });

  async function handleRetry(target: Delivery): Promise<void> {
    retrying = target.id;
    try {
      await retryDelivery(target.id);
      push(t('deliveries.toast.requeued'), 'success');
      selected =
        selected && selected.id === target.id
          ? { ...selected, status: 'pending', attempts: 0, last_error: undefined }
          : selected;
      await load(true);
    } catch (err) {
      push(err instanceof Error ? err.message : t('deliveries.toast.retryFailed'), 'danger');
    } finally {
      retrying = null;
    }
  }
</script>

{#snippet detailFooter()}
  {#if selected}
    <button type="button" class="btn btn-secondary" onclick={() => (selected = null)}>
      {t('common.close')}
    </button>
    <button
      type="button"
      class="btn btn-primary"
      onclick={() => (pendingRetry = selected)}
      disabled={selected.status === 'success' || retrying === selected.id}
    >
      <Icon name="Refresh" size={15} />
      {retrying === selected.id
        ? t('deliveries.detail.requeueing')
        : t('deliveries.detail.retryNow')}
    </button>
  {/if}
{/snippet}

<div class="page">
  <PageHeader
    kicker={t('deliveries.eyebrow')}
    title={t('deliveries.title')}
    description={t('deliveries.description')}
  >
    {#snippet actions()}
      <button
        type="button"
        class="btn btn-secondary"
        onclick={() => void load()}
        disabled={status === 'loading'}
      >
        <Icon name="Refresh" size={16} />
        {t('deliveries.refresh')}
      </button>
    {/snippet}
  </PageHeader>

  <div class="stat-grid stat-grid--4">
    <div class="stat-card">
      <span class="mono stat-label">{t('deliveries.filter.all')}</span>
      <span class="stat-value">{formatNumber(counts.all ?? 0)}</span>
      <span class="stat-hint">{t('deliveries.stat.total')}</span>
    </div>
    <div class="stat-card">
      <span class="mono stat-label">{t('deliveries.filter.pending')}</span>
      <span class="stat-value">{formatNumber(counts.pending ?? 0)}</span>
      <span class="stat-hint">{t('deliveries.stat.pending')}</span>
    </div>
    <div class="stat-card">
      <span class="mono stat-label">{t('deliveries.filter.retry')}</span>
      <span class="stat-value">{formatNumber(counts.retry ?? 0)}</span>
      <span class="stat-hint">{t('deliveries.stat.retry')}</span>
    </div>
    <div class="stat-card">
      <span class="mono stat-label">{t('deliveries.filter.dead')}</span>
      <span class="stat-value">{formatNumber((counts.dead ?? 0) + (counts.retry ?? 0))}</span>
      <span class="stat-hint">{t('deliveries.stat.failed')}</span>
    </div>
  </div>

  <section class="panel toolbar-panel">
    <div class="segmented" role="tablist" aria-label={t('deliveries.statusAria')}>
      {#each statusOptions as option (option.value || 'all')}
        <button
          type="button"
          role="tab"
          aria-selected={filter === option.value}
          class="segment{filter === option.value ? ' is-active' : ''}"
          onclick={() => (filter = option.value)}
        >
          {t(option.labelKey)}
        </button>
      {/each}
    </div>
    <label class="field toolbar-field">
      <span class="field-label">{t('deliveries.rule')}</span>
      <select
        class="input"
        value={ruleFilter}
        onchange={(event) => {
          const value = (event.target as HTMLSelectElement).value;
          ruleFilter = value === '' ? '' : Number(value);
        }}
      >
        <option value="">{t('deliveries.allRules')}</option>
        {#each rules as rule (rule.id)}
          <option value={rule.id}>{rule.name}</option>
        {/each}
      </select>
    </label>
  </section>

  {#if status === 'error'}
    <InlineError message={error} onRetry={() => void load()} />
  {:else if status === 'loading'}
    <div class="admin-list" aria-hidden="true">
      {#each Array.from({ length: 4 }) as _, index (index)}
        <div class="admin-row admin-row--skeleton">
          <Skeleton width="34%" />
          <Skeleton width="58%" />
        </div>
      {/each}
    </div>
  {:else if deliveries.length === 0}
    <section class="panel empty-signal">
      <div class="signal-orbit">
        <span class="orbit orbit-a"></span>
        <span class="orbit orbit-b"></span>
        <span class="pending-core"><Icon name="Send" size={24} /></span>
      </div>
      <h2>
        {filter || ruleFilter
          ? t('deliveries.empty.filteredTitle')
          : t('deliveries.empty.noneTitle')}
      </h2>
      <p>
        {filter || ruleFilter ? t('deliveries.empty.filteredBody') : t('deliveries.empty.noneBody')}
      </p>
    </section>
  {:else}
    <div class="admin-list">
      {#each deliveries as delivery (delivery.id)}
        <article class="panel delivery-card">
          <button type="button" class="delivery-main" onclick={() => (selected = delivery)}>
            <span class="status-badge is-{delivery.status}">
              {t(statusLabels[delivery.status])}
            </span>
            <span class="delivery-copy">
              <span class="delivery-title">
                <strong>
                  {delivery.rule_name || t('deliveries.ruleFallback', { id: delivery.rule_id })}
                </strong>
                <span class="mono delivery-message">{delivery.message_id}</span>
              </span>
              <span class="delivery-meta">
                <span class="meta-inline">
                  {t('deliveries.attempts', {
                    attempts: delivery.attempts,
                    max: delivery.max_attempts
                  })}
                </span>
                {#if delivery.last_http_status !== undefined}
                  <span class="meta-inline">HTTP {delivery.last_http_status}</span>
                {/if}
                <span class="meta-inline">
                  {delivery.completed_at
                    ? t('deliveries.completedAt', { time: formatRelative(delivery.completed_at) })
                    : t('deliveries.updatedAt', { time: formatRelative(delivery.updated_at) })}
                </span>
                {#if delivery.last_error}
                  <span class="delivery-error" title={delivery.last_error}>
                    {delivery.last_error}
                  </span>
                {/if}
              </span>
            </span>
          </button>
          <div class="delivery-actions">
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              onclick={() => (pendingRetry = delivery)}
              disabled={delivery.status === 'success' || retrying === delivery.id}
            >
              <Icon name="Refresh" size={14} />
              {retrying === delivery.id ? t('deliveries.retrying') : t('deliveries.retry')}
            </button>
          </div>
        </article>
      {/each}
    </div>
  {/if}

  <Dialog
    open={Boolean(selected)}
    eyebrow={t('deliveries.detail.eyebrow')}
    title={selected
      ? selected.rule_name || t('deliveries.ruleFallback', { id: selected.rule_id })
      : t('deliveries.detail.title')}
    description={t('deliveries.detail.description')}
    onClose={() => (selected = null)}
    footer={detailFooter}
  >
    {#if selected}
      <div class="delivery-detail">
        <div class="delivery-status-row">
          <span class="status-badge is-{selected.status}">{t(statusLabels[selected.status])}</span>
          <span class="mono">{t('deliveries.detail.id', { id: selected.id })}</span>
        </div>
        <dl class="detail-facts delivery-facts">
          <div>
            <dt>{t('deliveries.rule')}</dt>
            <dd>
              {selected.rule_name || '—'}
              <span class="mono"> #{selected.rule_id}</span>
            </dd>
          </div>
          <div>
            <dt>{t('deliveries.detail.messageId')}</dt>
            <dd class="mono break-all">{selected.message_id}</dd>
          </div>
          <div>
            <dt>{t('deliveries.detail.attempts')}</dt>
            <dd>{selected.attempts} / {selected.max_attempts}</dd>
          </div>
          <div>
            <dt>{t('deliveries.detail.httpStatus')}</dt>
            <dd>{selected.last_http_status !== undefined ? selected.last_http_status : '—'}</dd>
          </div>
          <div>
            <dt>{t('deliveries.detail.createdAt')}</dt>
            <dd class="mono">{formatAbsolute(selected.created_at)}</dd>
          </div>
          <div>
            <dt>{t('deliveries.detail.updatedAt')}</dt>
            <dd class="mono">{formatAbsolute(selected.updated_at)}</dd>
          </div>
          {#if selected.next_attempt_at}
            <div>
              <dt>{t('deliveries.detail.nextAttempt')}</dt>
              <dd class="mono">{formatAbsolute(selected.next_attempt_at)}</dd>
            </div>
          {/if}
          {#if selected.completed_at}
            <div>
              <dt>{t('deliveries.detail.completedAt')}</dt>
              <dd class="mono">{formatAbsolute(selected.completed_at)}</dd>
            </div>
          {/if}
        </dl>
        <div class="delivery-error-block">
          <div class="delivery-error-head">
            <Icon name="Alert" size={16} />
            <span>{t('deliveries.detail.errorTitle')}</span>
          </div>
          <p>{selected.last_error || t('deliveries.detail.noError')}</p>
        </div>
        <p class="field-hint">{t('deliveries.detail.errorHint')}</p>
      </div>
    {/if}
  </Dialog>

  <ConfirmDialog
    open={Boolean(pendingRetry)}
    title={t('deliveries.confirm.title')}
    description={t('deliveries.confirm.body')}
    confirmLabel={t('deliveries.confirm.confirm')}
    busy={retrying !== null}
    onCancel={() => (pendingRetry = null)}
    onConfirm={() => {
      const target = pendingRetry;
      pendingRetry = null;
      if (target) void handleRetry(target);
    }}
  />

  <ToastViewport toast={toasts.item} />
</div>
