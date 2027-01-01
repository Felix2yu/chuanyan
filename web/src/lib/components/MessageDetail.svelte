<script lang="ts">
  import { ApiError } from '../../api/client';
  import { executeAction, getMessage } from '../../api/messages';
  import type {
    ActionExecution,
    MessageAction,
    MessageDetail as MessageDetailData,
    MessageItem
  } from '../../api/types';
  import {
    attachmentPath,
    emojiList,
    formatAbsolute,
    formatBytes,
    formatDuration,
    formatRelative,
    isImageType,
    isMarkdownType,
    unmatchedTags
  } from '../format';
  import { t } from '../i18n.svelte';
  import type { MessageKey } from '../../i18n/messages';
  import type { ToastTone } from '../toast.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import Icon from './Icon.svelte';
  import Markdown from './Markdown.svelte';

  let {
    id,
    refreshToken,
    onClose,
    onMissing,
    onToast,
    onMarkRead,
    onTogglePin,
    onDelete
  }: {
    id: string;
    refreshToken: number;
    onClose: () => void;
    onMissing: () => void;
    onToast: (message: string, tone?: ToastTone) => void;
    onMarkRead: (id: string, read: boolean) => Promise<void>;
    onTogglePin: (item: MessageItem) => Promise<void>;
    onDelete: (id: string) => Promise<void>;
  } = $props();

  const retentionLabels: Record<string, MessageKey> = {
    inherit: 'message.retention.inherit',
    forever: 'message.retention.forever',
    duration: 'message.retention.duration'
  };

  const previewTextLimit = 256 * 1024;

  function isTextualAttachment(type: string | undefined): boolean {
    if (!type) return false;
    const media = type.split(';')[0].trim().toLowerCase();
    return media.startsWith('text/') || media === 'application/json' || media === 'application/xml';
  }

  function prettyJSON(value: string): string {
    try {
      return JSON.stringify(JSON.parse(value), null, 2);
    } catch {
      return value;
    }
  }

  function safeExternal(url: string | undefined): string | null {
    if (!url) return null;
    try {
      const parsed = new URL(url, window.location.origin);
      if (
        parsed.protocol === 'http:' ||
        parsed.protocol === 'https:' ||
        parsed.protocol === 'mailto:'
      ) {
        return parsed.toString();
      }
      return null;
    } catch {
      return null;
    }
  }

  async function copyText(value: string): Promise<boolean> {
    try {
      await navigator.clipboard.writeText(value);
      return true;
    } catch {
      try {
        const area = document.createElement('textarea');
        area.value = value;
        area.setAttribute('readonly', 'true');
        area.style.position = 'fixed';
        area.style.opacity = '0';
        document.body.appendChild(area);
        area.select();
        const copied = document.execCommand('copy');
        document.body.removeChild(area);
        return copied;
      } catch {
        return false;
      }
    }
  }

  let detail = $state<MessageDetailData | null>(null);
  let status = $state<'loading' | 'ready' | 'error'>('loading');
  let error = $state('');
  let reloadTick = $state(0);
  let busy = $state(false);
  let confirmDelete = $state(false);
  let pendingAction = $state<{ action: MessageAction; index: number } | null>(null);
  let executingIndex = $state<number | null>(null);
  let results = $state<Record<number, ActionExecution>>({});
  let preview = $state<{
    status: 'idle' | 'loading' | 'ready' | 'error';
    text?: string;
    error?: string;
  }>({ status: 'idle' });
  // 打开即标记已读的幂等标记 / 删除中的标记：只在回调里读写，保持普通变量（原 ref 语义）。
  let autoRead = '';
  let deleting = false;

  const detailEmojis = $derived(detail ? emojiList(detail.tags).join(' ') : '');
  const otherTags = $derived(detail ? unmatchedTags(detail.tags) : []);

  // 拉取详情：id / 外部刷新信号 / 手动重载变化时重取。
  $effect(() => {
    const currentId = id;
    const tick = refreshToken + reloadTick;
    void tick;
    let alive = true;
    status = 'loading';
    getMessage(currentId)
      .then((data) => {
        if (!alive) return;
        detail = data;
        status = 'ready';
        error = '';
      })
      .catch((cause: unknown) => {
        if (!alive) return;
        if (cause instanceof ApiError && cause.status === 404) {
          // 主动删除后组件即将关闭，不再提示“已被删除”。
          if (!deleting) onMissing();
          return;
        }
        status = 'error';
        error = cause instanceof Error ? cause.message : t('message.toast.detailFailed');
      });
    return () => {
      alive = false;
    };
  });

  // 打开即标记已读；用户手动改回未读后不再自动覆盖。
  $effect(() => {
    const current = detail;
    if (!current || current.read) return;
    if (autoRead === current.id) return;
    autoRead = current.id;
    onMarkRead(current.id, true)
      .then(() => {
        detail = detail
          ? { ...detail, read: true, read_at: Math.floor(Date.now() / 1000) }
          : detail;
      })
      .catch(() => {
        autoRead = '';
        onToast(t('message.toast.markReadFailed'), 'danger');
      });
  });

  async function handleToggleRead(): Promise<void> {
    const current = detail;
    if (!current || busy) return;
    const next = !current.read;
    busy = true;
    try {
      await onMarkRead(current.id, next);
      detail = detail
        ? { ...detail, read: next, read_at: next ? Math.floor(Date.now() / 1000) : undefined }
        : detail;
    } catch (cause) {
      onToast(cause instanceof Error ? cause.message : t('message.toast.readFailed'), 'danger');
    } finally {
      busy = false;
    }
  }

  async function handleTogglePin(): Promise<void> {
    const current = detail;
    if (!current || busy) return;
    busy = true;
    try {
      await onTogglePin(current);
      detail = detail ? { ...detail, pinned: !current.pinned } : detail;
    } catch (cause) {
      onToast(cause instanceof Error ? cause.message : t('message.toast.pinFailed'), 'danger');
    } finally {
      busy = false;
    }
  }

  async function handleDelete(): Promise<void> {
    const current = detail;
    if (!current) return;
    busy = true;
    deleting = true;
    try {
      await onDelete(current.id);
      confirmDelete = false;
      onToast(t('message.toast.deleted'), 'success');
      onClose();
    } catch (cause) {
      deleting = false;
      onToast(cause instanceof Error ? cause.message : t('message.toast.deleteFailed'), 'danger');
    } finally {
      busy = false;
    }
  }

  function handleView(action: MessageAction): void {
    const target = safeExternal(action.url);
    if (!target) {
      onToast(t('message.toast.unsafeLink'), 'danger');
      return;
    }
    window.open(target, '_blank', 'noopener,noreferrer');
  }

  async function handleCopy(action: MessageAction): Promise<void> {
    const value = action.value || action.url || '';
    if (!value) {
      onToast(t('message.toast.noCopy'), 'danger');
      return;
    }
    const copied = await copyText(value);
    onToast(
      copied ? t('message.toast.copied') : t('message.toast.copyFailed'),
      copied ? 'success' : 'danger'
    );
  }

  async function handleExecute(): Promise<void> {
    const pending = pendingAction;
    const current = detail;
    if (!pending || !current) return;
    const { index } = pending;
    executingIndex = index;
    try {
      const result = await executeAction(current.id, index);
      results = { ...results, [index]: result };
      onToast(
        result.success
          ? t('message.toast.actionOk', { status: result.status_code ?? '—' })
          : t('message.toast.actionFail', { error: result.error || t('message.toast.noResponse') }),
        result.success ? 'success' : 'danger'
      );
    } catch (cause) {
      onToast(cause instanceof Error ? cause.message : t('message.toast.actionError'), 'danger');
    } finally {
      executingIndex = null;
      pendingAction = null;
    }
  }

  async function handlePreviewAttachment(): Promise<void> {
    const current = detail;
    if (!current?.attachment) return;
    preview = { status: 'loading' };
    try {
      const response = await fetch(attachmentPath(current.attachment.url), {
        credentials: 'same-origin'
      });
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }
      const buffer = await response.arrayBuffer();
      if (buffer.byteLength > previewTextLimit) {
        throw new Error(t('message.attachment.tooLarge'));
      }
      const text = new TextDecoder('utf-8', { fatal: false }).decode(buffer);
      preview = { status: 'ready', text };
    } catch (err) {
      preview = {
        status: 'error',
        error: err instanceof Error ? err.message : t('message.preview.failed')
      };
    }
  }
</script>

{#snippet runDescription()}
  <span class="mono break-all">
    {(pendingAction?.action.method || 'POST').toUpperCase()}
    {pendingAction?.action.url}
  </span>
{/snippet}

<aside class="detail-pane" aria-label={t('message.eyebrow')}>
  <header class="detail-head">
    <div class="detail-head-copy">
      <span class="mono eyebrow">{t('message.eyebrow')}</span>
      <span class="mono detail-topic">{detail ? `#${detail.topic}` : '—'}</span>
    </div>
    <div class="detail-head-actions">
      <button
        type="button"
        class="icon-button"
        onclick={() => void handleToggleRead()}
        disabled={!detail || busy}
        title={detail?.read ? t('message.markUnread') : t('message.markRead')}
        aria-label={detail?.read ? t('message.markUnread') : t('message.markRead')}
      >
        <Icon name="Check" size={17} class={detail?.read ? 'icon-active' : ''} />
      </button>
      <button
        type="button"
        class="icon-button"
        onclick={() => void handleTogglePin()}
        disabled={!detail || busy}
        title={detail?.pinned ? t('message.unpin') : t('message.pin')}
        aria-label={detail?.pinned ? t('message.unpin') : t('message.pin')}
      >
        <Icon name="Pin" size={17} class={detail?.pinned ? 'icon-active' : ''} />
      </button>
      <button
        type="button"
        class="icon-button icon-danger"
        onclick={() => (confirmDelete = true)}
        disabled={!detail || busy}
        title={t('message.delete')}
        aria-label={t('message.delete')}
      >
        <Icon name="Trash" size={17} />
      </button>
      <button type="button" class="icon-button" onclick={onClose} aria-label={t('message.close')}>
        <Icon name="Close" size={18} />
      </button>
    </div>
  </header>

  <div class="detail-body">
    {#if status === 'loading' && !detail}
      <div class="detail-loading" aria-live="polite">
        <span class="skeleton skeleton-line"></span>
        <span class="skeleton skeleton-line skeleton-short"></span>
        <span class="skeleton skeleton-block"></span>
      </div>
    {/if}

    {#if status === 'error' && !detail}
      <div class="detail-error" role="alert">
        <p>{error}</p>
        <button type="button" class="btn btn-secondary" onclick={() => (reloadTick += 1)}>
          {t('message.reload')}
        </button>
      </div>
    {/if}

    {#if detail}
      <h2 class="detail-title">
        {#if detailEmojis}
          <span class="title-emojis" aria-hidden="true">{detailEmojis}</span>
        {/if}
        {detail.title.trim() || t('common.noTitle')}
      </h2>

      <div class="detail-meta">
        <span class="priority-badge prio-{detail.priority}">P{detail.priority}</span>
        <span class="meta-inline" title={formatAbsolute(detail.time)}>
          {formatRelative(detail.time)} · {formatAbsolute(detail.time)}
        </span>
        <span class="meta-inline">{detail.read ? t('common.read') : t('common.unread')}</span>
        {#if detail.kind && detail.kind !== 'event'}
          <span class="chip mono">{detail.kind.toUpperCase()}</span>
        {/if}
        {#if detail.correlation_id}
          <span class="meta-inline mono">{t('message.corr', { id: detail.correlation_id })}</span>
        {/if}
        {#if detail.origin}
          <span class="meta-inline">{t('message.origin', { name: detail.origin.name })}</span>
        {/if}
      </div>

      {#if otherTags.length > 0}
        <div class="detail-tags">
          {#each otherTags as tag (tag)}
            <span class="tag-chip" title={tag}>{tag}</span>
          {/each}
        </div>
      {/if}

      <div class="detail-content">
        {#if detail.content_type === 'application/json' && detail.message}
          <pre class="attachment-preview">{prettyJSON(detail.message)}</pre>
        {:else if isMarkdownType(detail.content_type)}
          <Markdown text={detail.message} />
        {:else if detail.message}
          <p class="detail-text">{detail.message}</p>
        {:else}
          <p class="detail-text is-muted">{t('common.noContent')}</p>
        {/if}
      </div>

      {#if detail.click}
        <!-- 外部链接经 safeExternal 收敛为 http(s)/mailto，不是 Kit 路由 -->
        <!-- eslint-disable svelte/no-navigation-without-resolve -->
        <a
          class="detail-link"
          href={safeExternal(detail.click) ?? '#'}
          target="_blank"
          rel="noopener noreferrer"
          onclick={(event) => {
            const current = detail;
            if (current && !safeExternal(current.click)) event.preventDefault();
          }}
        >
          <Icon name="External" size={15} />
          {t('message.openLink')}
        </a><!-- eslint-enable svelte/no-navigation-without-resolve -->
      {/if}

      {#if detail.attachment}
        <section class="detail-section" aria-label={t('message.attachmentAria')}>
          <span class="mono eyebrow">{t('message.attachment')}</span>
          {#if isImageType(detail.attachment.type)}
            <figure class="attachment-image">
              <!-- 附件走 Go 后端 /file/ 路由，不是 Kit 路由 -->
              <!-- eslint-disable svelte/no-navigation-without-resolve -->
              <a
                href={attachmentPath(detail.attachment.url)}
                target="_blank"
                rel="noopener noreferrer"
              >
                <img
                  src={attachmentPath(detail.attachment.url)}
                  alt={detail.attachment.name}
                  loading="lazy"
                  referrerpolicy="no-referrer"
                />
              </a><!-- eslint-enable svelte/no-navigation-without-resolve -->
              <figcaption>
                <span>{detail.attachment.name}</span>
                <span class="mono">{formatBytes(detail.attachment.size)}</span>
                <!-- 附件走 Go 后端 /file/ 路由，不是 Kit 路由 -->
                <!-- eslint-disable svelte/no-navigation-without-resolve -->
                <a
                  class="text-link"
                  href={attachmentPath(detail.attachment.url)}
                  download={detail.attachment.name}
                >
                  {t('message.download')}
                </a><!-- eslint-enable svelte/no-navigation-without-resolve -->
              </figcaption>
            </figure>
          {:else}
            <div class="attachment-file">
              <span class="attachment-icon"><Icon name="File" size={20} /></span>
              <span class="attachment-copy">
                <strong>{detail.attachment.name}</strong>
                <small class="mono">
                  {formatBytes(detail.attachment.size)}{detail.attachment.type
                    ? ` · ${detail.attachment.type}`
                    : ''}
                </small>
              </span>
              <div class="attachment-actions">
                {#if isTextualAttachment(detail.attachment.type) && (detail.attachment.size ?? 0) <= previewTextLimit}
                  <button
                    type="button"
                    class="btn btn-secondary"
                    onclick={() => {
                      if (preview.status === 'ready') {
                        preview = { status: 'idle' };
                        return;
                      }
                      void handlePreviewAttachment();
                    }}
                    disabled={preview.status === 'loading'}
                  >
                    {#if preview.status === 'loading'}
                      {t('message.reading')}
                    {:else if preview.status === 'ready'}
                      {t('message.collapse')}
                    {:else}
                      {t('message.preview')}
                    {/if}
                  </button>
                {/if}
                <!-- 附件走 Go 后端 /file/ 路由，不是 Kit 路由 -->
                <!-- eslint-disable svelte/no-navigation-without-resolve -->
                <a
                  class="btn btn-secondary"
                  href={attachmentPath(detail.attachment.url)}
                  download={detail.attachment.name}
                >
                  {t('message.download')}
                </a><!-- eslint-enable svelte/no-navigation-without-resolve -->
              </div>
            </div>
          {/if}
          {#if preview.status === 'ready' && preview.text !== undefined}
            <pre class="attachment-preview">{preview.text}</pre>
          {/if}
          {#if preview.status === 'error'}
            <p class="form-error">{preview.error}</p>
          {/if}
        </section>
      {/if}

      {#if detail.actions && detail.actions.length > 0}
        <section class="detail-section" aria-label={t('message.actionsAria')}>
          <span class="mono eyebrow">{t('message.actions')}</span>
          <div class="action-list">
            {#each detail.actions as action, index (action.id + '-' + index)}
              {#if action.action?.toLowerCase() === 'view'}
                <button type="button" class="action-button" onclick={() => handleView(action)}>
                  <Icon name="External" size={15} />
                  <span>{action.label || t('message.open')}</span>
                  <span class="mono action-kind">{t('message.kind.view')}</span>
                </button>
              {:else if action.action?.toLowerCase() === 'copy'}
                <button type="button" class="action-button" onclick={() => void handleCopy(action)}>
                  <Icon name="Copy" size={15} />
                  <span>{action.label || t('common.copy')}</span>
                  <span class="mono action-kind">{t('message.kind.copy')}</span>
                </button>
              {:else if action.action?.toLowerCase() === 'http'}
                <button
                  type="button"
                  class="action-button is-http"
                  onclick={() => (pendingAction = { action, index })}
                  disabled={executingIndex === index}
                >
                  <Icon name="Send" size={15} />
                  <span>{action.label || t('message.run.title')}</span>
                  <span class="mono action-kind">
                    {executingIndex === index
                      ? t('message.kind.running')
                      : (action.method || 'POST').toUpperCase()}
                  </span>
                </button>
              {/if}
            {/each}
          </div>
          {#each Object.entries(results) as [index, result] (index)}
            <div class="action-result{result.success ? ' is-success' : ' is-error'}">
              <div class="action-result-head">
                <span class="mono">
                  {result.success ? t('message.result.ok') : t('message.result.fail')} · HTTP
                  {result.status_code ?? '—'} · {result.duration_ms} ms
                </span>
              </div>
              {#if result.response_preview || result.error}
                <pre class="action-result-body">{result.response_preview || result.error}</pre>
              {/if}
            </div>
          {/each}
        </section>
      {/if}

      <dl class="detail-facts">
        <div>
          <dt>{t('message.fact.id')}</dt>
          <dd class="mono">{detail.id}</dd>
        </div>
        {#if detail.sequence_id}
          <div>
            <dt>{t('message.fact.sequence')}</dt>
            <dd class="mono">{detail.sequence_id}</dd>
          </div>
        {/if}
        <div>
          <dt>{t('message.fact.retention')}</dt>
          <dd>
            {t(retentionLabels[detail.retention.mode] ?? 'message.retention.duration')}{detail
              .retention.mode === 'duration'
              ? ` · ${formatDuration(detail.retention.seconds)}`
              : ''}
          </dd>
        </div>
        <div>
          <dt>{t('message.fact.expiry')}</dt>
          <dd>
            {#if detail.expires_at}
              {formatAbsolute(detail.expires_at)}
            {:else if detail.retention.mode === 'forever'}
              {t('message.expiry.never')}
            {:else if detail.retention.effective_seconds > 0}
              {t('message.expiry.in', {
                duration: formatDuration(detail.retention.effective_seconds)
              })}
            {:else}
              {t('message.expiry.global')}
            {/if}
          </dd>
        </div>
        {#if detail.content_type}
          <div>
            <dt>{t('message.fact.type')}</dt>
            <dd class="mono">{detail.content_type}</dd>
          </div>
        {/if}
      </dl>
    {/if}
  </div>

  <ConfirmDialog
    open={confirmDelete}
    eyebrow={t('message.delete.eyebrow')}
    title={t('message.delete.title')}
    description={t('message.delete.body')}
    confirmLabel={t('common.delete')}
    danger
    {busy}
    onCancel={() => (confirmDelete = false)}
    onConfirm={() => void handleDelete()}
  />

  <ConfirmDialog
    open={Boolean(pendingAction)}
    eyebrow={t('message.run.eyebrow')}
    title={pendingAction?.action.label || t('message.run.title')}
    description={pendingAction ? runDescription : ''}
    confirmLabel={t('message.run.confirm')}
    busy={executingIndex !== null}
    onCancel={() => (pendingAction = null)}
    onConfirm={() => void handleExecute()}
  />
</aside>
