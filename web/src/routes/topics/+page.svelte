<script lang="ts">
  import { untrack } from 'svelte';
  import { resolve } from '$app/paths';
  import {
    clearTopic,
    createTopic,
    deleteTopic,
    discoverApps,
    listTopics,
    updateTopic,
    type TopicPatch
  } from '../../api/admin';
  import type { DiscoveredApp, TopicSummary } from '../../api/types';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import InlineError from '../../lib/components/InlineError.svelte';
  import PageHeader from '../../lib/components/PageHeader.svelte';
  import Skeleton from '../../lib/components/Skeleton.svelte';
  import ToastViewport from '../../lib/components/ToastViewport.svelte';
  import { notifyWorkspace } from '../../lib/event-stream.svelte';
  import { formatDuration, formatNumber, formatRelative } from '../../lib/format';
  import { t } from '../../lib/i18n.svelte';
  import type { MessageKey } from '../../i18n/messages';
  import { createToast } from '../../lib/toast.svelte';

  const toasts = createToast();
  const push = toasts.push;

  type RetentionMode = 'inherit' | 'forever' | 'duration';

  const modeLabels: Record<RetentionMode, MessageKey> = {
    inherit: 'message.retention.inherit',
    forever: 'message.retention.forever',
    duration: 'message.retention.duration'
  };

  type DurationUnit = 'minute' | 'hour' | 'day';

  const unitSeconds: Record<DurationUnit, number> = {
    minute: 60,
    hour: 3600,
    day: 86400
  };

  /** 把秒数折算成尽量整齐的“数值 + 单位”，便于编辑。 */
  function splitDuration(seconds: number): { value: number; unit: DurationUnit } {
    if (seconds > 0 && seconds % 86400 === 0) return { value: seconds / 86400, unit: 'day' };
    if (seconds > 0 && seconds % 3600 === 0) return { value: seconds / 3600, unit: 'hour' };
    return { value: Math.max(1, Math.round(seconds / 60)), unit: 'minute' };
  }

  function retentionText(topic: TopicSummary): string {
    if (topic.retention_mode === 'forever') return t('topics.retention.forever');
    if (topic.retention_mode === 'inherit') {
      return t('topics.retention.inherit', {
        duration: formatDuration(topic.effective_retention_seconds)
      });
    }
    return t('topics.retention.after', {
      duration: formatDuration(topic.effective_retention_seconds)
    });
  }

  interface EditorState {
    topic: TopicSummary;
    displayName: string;
    description: string;
    mode: RetentionMode;
    durationValue: number;
    durationUnit: DurationUnit;
  }

  let topics = $state<TopicSummary[]>([]);
  let status = $state<'loading' | 'ready' | 'error'>('loading');
  let error = $state('');
  let editor = $state<EditorState | null>(null);
  let saving = $state(false);
  let formError = $state('');
  let clearTarget = $state<TopicSummary | null>(null);
  let clearing = $state(false);
  let discoverOpen = $state(false);
  let discoverData = $state<{ root: string; apps: DiscoveredApp[] } | null>(null);
  let discoverLoading = $state(false);
  let discoverError = $state('');
  let createOpen = $state(false);
  let createForm = $state({ name: '', displayName: '', description: '' });
  let creating = $state(false);
  let createError = $state('');
  let deleteTarget = $state<TopicSummary | null>(null);
  let deleting = $state(false);

  const totals = $derived.by(() => ({
    topics: topics.length,
    messages: topics.reduce((sum, topic) => sum + topic.message_count, 0),
    unread: topics.reduce((sum, topic) => sum + topic.unread_count, 0),
    shortestRetention:
      topics.length === 0
        ? '—'
        : formatDuration(
            Math.min(
              ...topics.map((topic) => topic.effective_retention_seconds || Number.MAX_SAFE_INTEGER)
            )
          )
  }));

  async function load(silent = false): Promise<void> {
    // status 是展示态而非重取依赖（原 React 函数式 setState），untrack 读。
    if (!silent && untrack(() => status) !== 'ready') status = 'loading';
    try {
      const data = await listTopics();
      topics = data.topics;
      status = 'ready';
      error = '';
    } catch (err) {
      error = err instanceof Error ? err.message : t('topics.loadFailed');
      status = 'error';
    }
  }

  $effect(() => {
    void load();
  });

  function openEditor(topic: TopicSummary): void {
    const duration = splitDuration(topic.retention_seconds);
    editor = {
      topic,
      displayName: topic.display_name,
      description: topic.description,
      mode: (topic.retention_mode as RetentionMode) || 'inherit',
      durationValue: topic.retention_seconds > 0 ? duration.value : 7,
      durationUnit: topic.retention_seconds > 0 ? duration.unit : 'day'
    };
    formError = '';
  }

  function patchEditor(patch: Partial<EditorState>): void {
    if (editor) editor = { ...editor, ...patch };
  }

  async function handleSave(): Promise<void> {
    const current = editor;
    if (!current) return;
    if (
      current.mode === 'duration' &&
      (!Number.isFinite(current.durationValue) || current.durationValue <= 0)
    ) {
      formError = t('topics.toast.durationInvalid');
      return;
    }
    const patch: TopicPatch = {
      display_name: current.displayName.trim(),
      description: current.description.trim(),
      retention_mode: current.mode
    };
    if (current.mode === 'duration') {
      patch.retention_seconds = Math.round(
        current.durationValue * unitSeconds[current.durationUnit]
      );
    } else if (current.mode === 'forever') {
      patch.retention_seconds = 0;
    }
    saving = true;
    formError = '';
    try {
      const updated = await updateTopic(current.topic.name, patch);
      topics = topics.map((item) => (item.name === updated.name ? updated : item));
      editor = null;
      push(t('topics.toast.saved'), 'success');
      notifyWorkspace();
    } catch (err) {
      formError = err instanceof Error ? err.message : t('topics.toast.saveFailed');
    } finally {
      saving = false;
    }
  }

  async function handleCreate(): Promise<void> {
    const name = createForm.name.trim();
    if (!name) {
      createError = t('topics.toast.nameRequired');
      return;
    }
    creating = true;
    createError = '';
    try {
      await createTopic({
        name,
        display_name: createForm.displayName.trim(),
        description: createForm.description.trim()
      });
      createOpen = false;
      createForm = { name: '', displayName: '', description: '' };
      await load(true);
      notifyWorkspace();
      push(t('topics.toast.created', { name }), 'success');
    } catch (err) {
      createError = err instanceof Error ? err.message : t('topics.toast.createFailed');
    } finally {
      creating = false;
    }
  }

  async function handleDelete(): Promise<void> {
    const target = deleteTarget;
    if (!target) return;
    deleting = true;
    try {
      const result = await deleteTopic(target.name);
      push(
        t('topics.toast.deleted', { name: target.name, count: formatNumber(result.messages) }),
        'success'
      );
      deleteTarget = null;
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('topics.toast.deleteFailed'), 'danger');
    } finally {
      deleting = false;
    }
  }

  async function handleClear(): Promise<void> {
    const target = clearTarget;
    if (!target) return;
    clearing = true;
    try {
      const result = await clearTopic(target.name);
      push(t('topics.toast.cleared', { count: formatNumber(result.cleared) }), 'success');
      clearTarget = null;
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('topics.toast.clearFailed'), 'danger');
    } finally {
      clearing = false;
    }
  }

  async function runDiscover(): Promise<void> {
    discoverLoading = true;
    discoverError = '';
    try {
      const data = await discoverApps();
      discoverData = data;
    } catch (err) {
      discoverError = err instanceof Error ? err.message : t('topics.discover.failed');
      discoverData = null;
    } finally {
      discoverLoading = false;
    }
  }

  function openDiscover(): void {
    discoverOpen = true;
    void runDiscover();
  }
</script>

{#snippet discoverFooter()}
  <button
    type="button"
    class="btn btn-secondary"
    onclick={() => void runDiscover()}
    disabled={discoverLoading}
  >
    <Icon name="Refresh" size={15} />
    {t('topics.discover.rescan')}
  </button>
{/snippet}

{#snippet editorFooter()}
  <button type="button" class="btn btn-secondary" onclick={() => (editor = null)} disabled={saving}>
    {t('common.cancel')}
  </button>
  <button type="button" class="btn btn-primary" onclick={() => void handleSave()} disabled={saving}>
    {saving ? t('common.saving') : t('topics.editor.save')}
  </button>
{/snippet}

{#snippet createFooter()}
  <button
    type="button"
    class="btn btn-secondary"
    onclick={() => (createOpen = false)}
    disabled={creating}
  >
    {t('common.cancel')}
  </button>
  <button
    type="button"
    class="btn btn-primary"
    onclick={() => void handleCreate()}
    disabled={creating}
  >
    {creating ? t('common.creating') : t('topics.create.confirm')}
  </button>
{/snippet}

<div class="page">
  <PageHeader
    kicker={t('topics.eyebrow')}
    title={t('topics.title')}
    description={t('topics.description')}
  >
    {#snippet actions()}
      <div class="page-actions-group">
        <button type="button" class="btn btn-primary" onclick={() => (createOpen = true)}>
          <Icon name="Hash" size={16} />
          {t('topics.new')}
        </button>
        <button type="button" class="btn btn-secondary" onclick={openDiscover}>
          <Icon name="Search" size={16} />
          {t('topics.discover')}
        </button>
        <button
          type="button"
          class="btn btn-secondary"
          onclick={() => void load()}
          disabled={status === 'loading'}
        >
          <Icon name="Refresh" size={16} />
          {t('topics.refresh')}
        </button>
      </div>
    {/snippet}
  </PageHeader>

  <div class="stat-grid">
    <div class="stat-card">
      <span class="mono stat-label">{t('topics.stat.topics')}</span>
      <span class="stat-value">{formatNumber(totals.topics)}</span>
      <span class="stat-hint">{t('topics.stat.topicsHint')}</span>
    </div>
    <div class="stat-card">
      <span class="mono stat-label">{t('topics.stat.messages')}</span>
      <span class="stat-value">{formatNumber(totals.messages)}</span>
      <span class="stat-hint">{t('topics.stat.messagesHint')}</span>
    </div>
    <div class="stat-card">
      <span class="mono stat-label">{t('topics.stat.unread')}</span>
      <span class="stat-value">{formatNumber(totals.unread)}</span>
      <span class="stat-hint">{t('topics.stat.unreadHint')}</span>
    </div>
    <div class="stat-card">
      <span class="mono stat-label">{t('topics.stat.cleanup')}</span>
      <span class="stat-value stat-value--text">{totals.shortestRetention}</span>
      <span class="stat-hint">{t('topics.stat.cleanupHint')}</span>
    </div>
  </div>

  {#if status === 'error'}
    <InlineError message={error} onRetry={() => void load()} />
  {:else if status === 'loading'}
    <div class="admin-list" aria-hidden="true">
      {#each Array.from({ length: 4 }) as _, index (index)}
        <div class="admin-row admin-row--skeleton">
          <Skeleton width="34%" />
          <Skeleton width="62%" />
        </div>
      {/each}
    </div>
  {:else if topics.length === 0}
    <section class="panel empty-signal">
      <div class="signal-orbit">
        <span class="orbit orbit-a"></span>
        <span class="orbit orbit-b"></span>
        <span class="pending-core"><Icon name="Hash" size={24} /></span>
      </div>
      <h2>{t('topics.empty.title')}</h2>
      <p>{t('topics.empty.body')}</p>
      <div class="empty-actions">
        <a class="btn btn-primary" href={resolve('/inbox')}>{t('topics.empty.action')}</a>
      </div>
    </section>
  {:else}
    <div class="admin-list">
      {#each topics as topic (topic.name)}
        <article class="panel topic-admin-card">
          <div class="topic-admin-main">
            <span class="topic-admin-icon" aria-hidden="true"><Icon name="Hash" size={18} /></span>
            <div class="topic-admin-copy">
              <div class="topic-admin-title">
                <h2>{topic.display_name || topic.name}</h2>
                {#if topic.display_name}
                  <span class="mono topic-admin-slug">{topic.name}</span>
                {/if}
              </div>
              <p class="topic-admin-desc">{topic.description || t('topics.noDescription')}</p>
              <div class="topic-admin-meta">
                <span class="chip mono">
                  {t(
                    modeLabels[(topic.retention_mode as RetentionMode) || 'inherit'] ??
                      'message.retention.inherit'
                  )}
                </span>
                <span class="meta-inline">{retentionText(topic)}</span>
                <span class="meta-inline">·</span>
                <span class="meta-inline">
                  {t('topics.messageCount', { count: formatNumber(topic.message_count) })}
                </span>
                {#if topic.unread_count > 0}
                  <span class="badge badge-signal">
                    {t('topics.unreadBadge', { count: formatNumber(topic.unread_count) })}
                  </span>
                {/if}
                {#if topic.last_message_at}
                  <span class="meta-inline">
                    {t('topics.lastMessage', { time: formatRelative(topic.last_message_at) })}
                  </span>
                {/if}
              </div>
            </div>
          </div>
          <div class="topic-admin-actions">
            <button type="button" class="btn btn-secondary" onclick={() => openEditor(topic)}>
              {t('common.edit')}
            </button>
            <button
              type="button"
              class="btn btn-danger-ghost"
              onclick={() => (clearTarget = topic)}
              disabled={topic.message_count === 0}
            >
              <Icon name="Trash" size={15} />
              {t('topics.clear')}
            </button>
            <button
              type="button"
              class="btn btn-danger-ghost"
              onclick={() => (deleteTarget = topic)}
            >
              {t('common.delete')}
            </button>
          </div>
        </article>
      {/each}
    </div>
  {/if}

  <Dialog
    open={discoverOpen}
    eyebrow={t('topics.discover.eyebrow')}
    title={t('topics.discover.title')}
    description={t('topics.discover.description')}
    onClose={() => (discoverOpen = false)}
    footer={discoverFooter}
  >
    {#if discoverError}
      <p class="form-error">{discoverError}</p>
    {/if}
    {#if discoverLoading}
      <p class="discovery-hint">{t('topics.discover.scanning')}</p>
    {/if}
    {#if !discoverLoading && !discoverError && discoverData}
      <p class="discovery-hint mono">
        {t('topics.discover.root', {
          root: discoverData.root || t('topics.discover.notConfigured')
        })}
      </p>
      {#if discoverData.apps.length === 0}
        <p class="discovery-hint">{t('topics.discover.none')}</p>
      {:else}
        <div class="discovery-list">
          {#each discoverData.apps as app (app.id)}
            <div class="discovery-item">
              <span class="discovery-item-copy">
                <strong>{app.name}</strong>
                <small title={app.path}>{app.path}</small>
                <span class="discovery-item-flags">
                  {#each app.signals as signal (signal)}
                    <span class="tag-chip">{signal}</span>
                  {/each}
                </span>
              </span>
              <span class="discovery-item-tail">
                <code class="mono">{app.suggested_topic}</code>
                <span class={app.registered ? 'badge is-registered' : 'badge'}>
                  {app.registered
                    ? t('topics.discover.registered')
                    : t('topics.discover.unregistered')}
                </span>
              </span>
            </div>
          {/each}
        </div>
      {/if}
    {/if}
  </Dialog>

  <Dialog
    open={Boolean(editor)}
    eyebrow={t('topics.editor.eyebrow')}
    title={editor ? t('topics.editor.title', { name: editor.topic.name }) : t('common.edit')}
    description={t('topics.editor.description')}
    onClose={() => {
      if (!saving) editor = null;
    }}
    footer={editorFooter}
  >
    {#if editor}
      <div class="form-grid">
        <label class="field">
          <span class="field-label">{t('topics.editor.displayName')}</span>
          <input
            class="input"
            value={editor.displayName}
            maxlength="120"
            placeholder={editor.topic.name}
            oninput={(event) =>
              patchEditor({ displayName: (event.target as HTMLInputElement).value })}
          />
          <span class="field-hint">{t('topics.editor.displayHint')}</span>
        </label>
        <label class="field">
          <span class="field-label">{t('topics.editor.descriptionLabel')}</span>
          <textarea
            class="input textarea"
            value={editor.description}
            maxlength="2000"
            placeholder={t('topics.editor.descriptionPlaceholder')}
            oninput={(event) =>
              patchEditor({ description: (event.target as HTMLTextAreaElement).value })}></textarea>
        </label>
        <label class="field">
          <span class="field-label">{t('topics.editor.retention')}</span>
          <select
            class="input"
            value={editor.mode}
            onchange={(event) =>
              patchEditor({ mode: (event.target as HTMLSelectElement).value as RetentionMode })}
          >
            <option value="inherit">{t('message.retention.inherit')}</option>
            <option value="forever">{t('message.retention.forever')}</option>
            <option value="duration">{t('message.retention.duration')}</option>
          </select>
          <span class="field-hint">
            {t('topics.editor.retentionHint', {
              duration: formatDuration(editor.topic.effective_retention_seconds)
            })}
          </span>
        </label>
        {#if editor.mode === 'duration'}
          <div class="form-row">
            <label class="field">
              <span class="field-label">{t('topics.editor.duration')}</span>
              <input
                class="input"
                type="number"
                min="1"
                value={editor.durationValue}
                oninput={(event) =>
                  patchEditor({ durationValue: Number((event.target as HTMLInputElement).value) })}
              />
            </label>
            <label class="field">
              <span class="field-label">{t('topics.editor.unit')}</span>
              <select
                class="input"
                value={editor.durationUnit}
                onchange={(event) =>
                  patchEditor({
                    durationUnit: (event.target as HTMLSelectElement).value as DurationUnit
                  })}
              >
                <option value="minute">{t('unit.minute')}</option>
                <option value="hour">{t('unit.hour')}</option>
                <option value="day">{t('unit.day')}</option>
              </select>
            </label>
          </div>
        {/if}
        {#if formError}
          <p class="form-error">{formError}</p>
        {/if}
      </div>
    {/if}
  </Dialog>

  <ConfirmDialog
    open={Boolean(clearTarget)}
    eyebrow={t('topics.clear.eyebrow')}
    title={t('topics.clear.title', {
      name: clearTarget?.display_name || clearTarget?.name || ''
    })}
    description={t('topics.clear.body')}
    confirmLabel={t('topics.clear.confirm')}
    danger
    busy={clearing}
    onCancel={() => (clearTarget = null)}
    onConfirm={() => void handleClear()}
  />

  <Dialog
    open={createOpen}
    eyebrow={t('topics.create.eyebrow')}
    title={t('topics.create.title')}
    description={t('topics.create.description')}
    onClose={() => {
      if (!creating) createOpen = false;
    }}
    footer={createFooter}
  >
    <div class="form-grid">
      <label class="field">
        <span class="field-label">{t('topics.create.name')}</span>
        <input
          class="input mono"
          bind:value={createForm.name}
          maxlength="64"
          placeholder={t('topics.create.namePlaceholder')}
        />
        <span class="field-hint">{t('topics.create.nameHint')}</span>
      </label>
      <label class="field">
        <span class="field-label">{t('topics.create.displayName')}</span>
        <input class="input" bind:value={createForm.displayName} maxlength="120" />
      </label>
      <label class="field">
        <span class="field-label">{t('topics.create.descriptionLabel')}</span>
        <textarea
          class="input textarea"
          rows="3"
          bind:value={createForm.description}
          maxlength="2000"></textarea>
      </label>
      {#if createError}
        <p class="form-error">{createError}</p>
      {/if}
    </div>
  </Dialog>

  <ConfirmDialog
    open={Boolean(deleteTarget)}
    title={t('topics.delete.title', {
      name: deleteTarget?.display_name || deleteTarget?.name || ''
    })}
    description={t('topics.delete.body', {
      count: formatNumber(deleteTarget?.message_count ?? 0)
    })}
    confirmLabel={t('topics.delete.confirm')}
    danger
    busy={deleting}
    onCancel={() => (deleteTarget = null)}
    onConfirm={() => void handleDelete()}
  />

  <ToastViewport toast={toasts.item} />
</div>
