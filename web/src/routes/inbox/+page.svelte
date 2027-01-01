<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { resolve } from '$app/paths';
  import { onMount } from 'svelte';
  import { SvelteSet, SvelteURLSearchParams } from 'svelte/reactivity';
  import {
    batchMessages,
    clearTopic,
    exportMessagesUrl,
    listTopics,
    markAllRead,
    type BatchAction
  } from '../../api/messages';
  import type { MessageItem, TopicSummary } from '../../api/types';
  import { notifyArrival } from '../../lib/arrival-notify';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import InlineError from '../../lib/components/InlineError.svelte';
  import MessageDetail from '../../lib/components/MessageDetail.svelte';
  import MessageRow from '../../lib/components/MessageRow.svelte';
  import SignalMark from '../../lib/components/SignalMark.svelte';
  import TestMessageDialog from '../../lib/components/TestMessageDialog.svelte';
  import ToastViewport from '../../lib/components/ToastViewport.svelte';
  import {
    EventStream,
    TabSync,
    notifyWorkspace,
    type StreamStatus
  } from '../../lib/event-stream.svelte';
  import { formatNumber } from '../../lib/format';
  import { inbox, type InboxFilters } from '../../lib/inbox.svelte';
  import { t } from '../../lib/i18n.svelte';
  import type { MessageKey } from '../../i18n/messages';
  import { createToast } from '../../lib/toast.svelte';
  import { workspace } from '../../lib/workspace.svelte';

  const toasts = createToast();
  const push = toasts.push;

  const statusOptions: Array<{ value: InboxFilters['status']; labelKey: MessageKey }> = [
    { value: '', labelKey: 'common.all' },
    { value: 'unread', labelKey: 'common.unread' },
    { value: 'read', labelKey: 'common.read' },
    { value: 'archived', labelKey: 'common.archived' }
  ];

  const streamLabels: Record<string, MessageKey> = {
    connecting: 'inbox.stream.connecting',
    open: 'inbox.stream.open',
    reconnecting: 'inbox.stream.reconnecting',
    closed: 'inbox.stream.closed'
  };

  // URL 即筛选状态（原 useSearchParams + useMemo）。
  const params = $derived(page.url.searchParams);
  const filters = $derived.by<InboxFilters>(() => {
    const status = params.get('status');
    const priority = Number(params.get('priority'));
    return {
      topic: params.get('topic') ?? '',
      q: params.get('q') ?? '',
      status: status === 'unread' || status === 'read' || status === 'archived' ? status : '',
      priority: Number.isInteger(priority) && priority >= 1 && priority <= 5 ? priority : null,
      tag: params.get('tag') ?? '',
      pinned: params.get('pinned') === '1' ? true : null
    };
  });
  const selectedId = $derived(params.get('id') ?? '');

  let selectMode = $state(false);
  let selected = $state<Set<string>>(new Set());
  let bulkDeleteOpen = $state(false);
  let search = $state('');
  let topics = $state<TopicSummary[]>([]);
  let detailVersion = $state(0);
  let testOpen = $state(false);
  let confirmClear = $state(false);
  let clearing = $state(false);
  let markingAll = $state(false);
  let sentinel = $state<HTMLDivElement | null>(null);

  // 挂载期对象：只在回调里读写，普通变量即可（原 ref + hook 返回值）。
  let tab: TabSync | null = null;
  let stream = $state.raw<EventStream | null>(null);
  let eventTimer: number | null = null;
  let pendingNewMessage = false;

  const streamStatus = $derived<StreamStatus>(stream?.status ?? 'connecting');
  const unread = $derived(workspace.overview.data?.unread ?? 0);
  const total = $derived(workspace.overview.data?.messages ?? 0);
  const exportHref = $derived(exportMessagesUrl(filters, 'csv'));
  const hasFilters = $derived(
    Boolean(
      filters.topic ||
      filters.q ||
      filters.status ||
      filters.priority ||
      filters.tag ||
      filters.pinned
    )
  );
  const topicCount = $derived(topics.length);
  const currentTopic = $derived(topics.find((item) => item.name === filters.topic));
  const nextCursor = $derived(inbox.state.nextCursor);

  /** 更新查询串（原 setParams(updates, {replace:true})）；任何筛选变化都关闭详情并清空选择。 */
  function applyParams(updates: Record<string, string | null>): void {
    const next = new SvelteURLSearchParams(page.url.search);
    for (const [key, value] of Object.entries(updates)) {
      if (!value) next.delete(key);
      else next.set(key, value);
    }
    // 任何筛选变化都关闭详情，避免展示与列表不一致的消息。
    if (!('id' in updates)) next.delete('id');
    const query = next.toString();
    const target = `${page.url.pathname}${query ? `?${query}` : ''}`;
    void goto(resolve(target), { replace: true, reset: false });
    // 筛选变化后保留旧选择会操作到已不可见的消息，直接清空。
    selected = new Set();
    selectMode = false;
  }

  // 输入框 ← URL 同步（原 useEffect [filters.q]）。
  $effect(() => {
    search = filters.q;
  });

  // 搜索防抖 320ms 提交（原 useEffect [search, filters.q, applyParams]）。
  $effect(() => {
    const current = search;
    const fromUrl = filters.q;
    if (current === fromUrl) return;
    const timer = window.setTimeout(() => {
      if (search !== filters.q) applyParams({ q: search || null });
    }, 320);
    return () => window.clearTimeout(timer);
  });

  async function loadTopics(): Promise<void> {
    try {
      const data = await listTopics();
      topics = data.topics;
    } catch {
      // 主题导航是辅助信息，失败时保留上一次结果，由列表错误提示兜底。
    }
  }

  $effect(() => {
    void loadTopics();
  });

  // 列表筛选变化时重新拉取（原 useInbox 的 filterKey effect）。
  $effect(() => {
    inbox.setFilters(filters);
  });

  // 无限滚动哨兵（原 IntersectionObserver effect）。
  $effect(() => {
    const node = sentinel;
    if (!node || !nextCursor) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting) void inbox.loadMore();
      },
      { rootMargin: '240px' }
    );
    observer.observe(node);
    return () => observer.disconnect();
  });

  onMount(() => {
    // 多标签页同步：本页写操作广播，其它标签页静默刷新（原 useTabSync）。
    const tabSync = new TabSync(() => {
      inbox.refresh();
      void loadTopics();
      detailVersion += 1;
    });
    tab = tabSync;
    inbox.attachBroadcast((type) => tabSync.post(type));

    // 管理端事件流：批量操作会逐条广播，合并到一次刷新，避免事件风暴。
    const eventStream = new EventStream({
      onEvent: (event) => {
        if (event.event === 'message') {
          notifyArrival(event.id);
          pendingNewMessage = true;
        }
        if (eventTimer !== null) return;
        eventTimer = window.setTimeout(() => {
          eventTimer = null;
          inbox.handleSignal(pendingNewMessage);
          pendingNewMessage = false;
          void loadTopics();
          detailVersion += 1;
        }, 150);
      },
      onOpen: (reconnected) => {
        if (!reconnected) return;
        inbox.refresh();
        void loadTopics();
        detailVersion += 1;
      }
    });
    stream = eventStream;

    return () => {
      eventStream.destroy();
      tabSync.destroy();
      inbox.detachBroadcast();
      tab = null;
      if (eventTimer !== null) window.clearTimeout(eventTimer);
      eventTimer = null;
    };
  });

  async function handleMarkRead(id: string, read: boolean): Promise<void> {
    await inbox.markRead(id, read);
    void loadTopics();
  }

  async function handleTogglePin(item: MessageItem): Promise<void> {
    await inbox.togglePin(item);
    void loadTopics();
  }

  async function handleDelete(id: string): Promise<void> {
    await inbox.deleteItem(id);
    void loadTopics();
  }

  function toggleSelected(id: string): void {
    const next = new SvelteSet(selected);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    selected = next;
  }

  function toggleSelectMode(): void {
    selectMode = !selectMode;
    selected = new Set();
  }

  async function handleBatch(action: BatchAction): Promise<void> {
    if (selected.size === 0) return;
    try {
      const result = await batchMessages([...selected], action);
      push(
        result.failed > 0
          ? t('inbox.toast.batchFailed', { updated: result.updated, failed: result.failed })
          : t('inbox.toast.batch', { updated: result.updated }),
        result.failed > 0 ? 'danger' : 'success'
      );
      selected = new Set();
      selectMode = false;
      inbox.refresh();
      notifyWorkspace();
      void loadTopics();
    } catch (cause) {
      push(cause instanceof Error ? cause.message : t('inbox.toast.batchError'), 'danger');
    }
  }

  function handleDetailMissing(): void {
    applyParams({ id: null });
    inbox.refresh();
    push(t('inbox.toast.detailMissing'), 'danger');
  }

  async function handleMarkAll(): Promise<void> {
    markingAll = true;
    try {
      const result = await markAllRead(filters.topic || undefined);
      push(
        result.marked > 0
          ? t('inbox.toast.markedAll', { count: result.marked })
          : t('inbox.toast.noUnread'),
        'success'
      );
      inbox.refresh();
      notifyWorkspace();
      void loadTopics();
      tab?.post('read-all');
    } catch (cause) {
      push(cause instanceof Error ? cause.message : t('inbox.toast.markAllFailed'), 'danger');
    } finally {
      markingAll = false;
    }
  }

  async function handleClearTopic(): Promise<void> {
    if (!filters.topic) return;
    clearing = true;
    try {
      const result = await clearTopic(filters.topic);
      push(t('inbox.toast.cleared', { topic: filters.topic, count: result.cleared }), 'success');
      confirmClear = false;
      if (selectedId) applyParams({ id: null });
      inbox.refresh();
      notifyWorkspace();
      void loadTopics();
      tab?.post('clear-topic');
    } catch (cause) {
      push(cause instanceof Error ? cause.message : t('inbox.toast.clearFailed'), 'danger');
    } finally {
      clearing = false;
    }
  }
</script>

{#snippet listSkeleton()}
  <div class="message-skeleton" aria-hidden="true">
    {#each Array.from({ length: 6 }) as _, index (index)}
      <div class="skeleton-row">
        <span class="skeleton skeleton-line skeleton-short"></span>
        <span class="skeleton skeleton-line"></span>
      </div>
    {/each}
  </div>
{/snippet}

<div class="page inbox-page">
  <header class="inbox-head">
    <div class="inbox-head-main">
      <span class="mono eyebrow">{t('inbox.eyebrow')}</span>
      <h1>{t('inbox.title')}</h1>
      <p>
        {#if currentTopic}
          {t('inbox.desc.topic', {
            topic: currentTopic.name,
            count: formatNumber(currentTopic.message_count)
          })}
        {:else}
          {t('inbox.desc.all')}
        {/if}
      </p>
    </div>
    <div class="inbox-head-side">
      <div class="inbox-stats">
        <span class="meter">
          <strong>{formatNumber(unread)}</strong>
          <small>{t('inbox.stat.unread')}</small>
        </span>
        <span class="meter">
          <strong>{formatNumber(total)}</strong>
          <small>{t('inbox.stat.messages')}</small>
        </span>
        <span class="meter">
          <strong>{formatNumber(topicCount)}</strong>
          <small>{t('inbox.stat.topics')}</small>
        </span>
        <span class="stream-chip is-{streamStatus}" title={t('inbox.stream.aria')}>
          <span class="status-dot"></span>
          {t(streamLabels[streamStatus])}
        </span>
      </div>
      <div class="inbox-actions">
        <button
          type="button"
          class="btn btn-secondary"
          onclick={() => void handleMarkAll()}
          disabled={markingAll || unread === 0}
        >
          <Icon name="Check" size={16} />
          {filters.topic ? t('inbox.markAll.topic') : t('inbox.markAll.all')}
        </button>
        <button
          type="button"
          class="btn btn-secondary"
          onclick={() => (confirmClear = true)}
          disabled={!filters.topic}
          title={filters.topic
            ? t('inbox.clearTopic.title', { topic: filters.topic })
            : t('inbox.clearTopic.disabled')}
        >
          <Icon name="Trash" size={16} />
          {t('inbox.clearTopic')}
        </button>
        <button type="button" class="btn btn-primary" onclick={() => (testOpen = true)}>
          <Icon name="Send" size={16} />
          {t('inbox.test')}
        </button>
        <button
          type="button"
          class="icon-button"
          onclick={() => {
            inbox.refresh();
            void loadTopics();
          }}
          title={t('inbox.refresh')}
          aria-label={t('inbox.refresh')}
        >
          <Icon name="Refresh" size={17} />
        </button>
      </div>
    </div>
  </header>

  <div class="inbox-body{selectedId ? ' has-detail' : ''}">
    <nav class="topic-rail" aria-label={t('inbox.rail.aria')}>
      <div class="topic-rail-head">
        <span class="mono eyebrow">{t('inbox.rail.title')}</span>
        <span class="mono topic-rail-count">{topics.length}</span>
      </div>
      <div class="topic-list">
        <button
          type="button"
          class="topic-item{filters.topic ? '' : ' is-active'}"
          onclick={() => applyParams({ topic: null })}
        >
          <span class="topic-copy">
            <span class="topic-name">{t('inbox.rail.all')}</span>
            <span class="mono topic-slug">{t('common.all')}</span>
          </span>
          <span class="mono topic-count">{formatNumber(total)}</span>
        </button>
        {#each topics as topic (topic.name)}
          <button
            type="button"
            class="topic-item{filters.topic === topic.name ? ' is-active' : ''}"
            onclick={() => applyParams({ topic: topic.name })}
          >
            <span class="topic-copy">
              <span class="topic-name">{topic.display_name || topic.name}</span>
              <span class="mono topic-slug">#{topic.name}</span>
            </span>
            {#if topic.unread_count > 0}
              <span class="mono topic-unread">{topic.unread_count}</span>
            {:else}
              <span class="mono topic-count">{topic.message_count}</span>
            {/if}
          </button>
        {/each}
        {#if topics.length === 0}
          <p class="topic-rail-empty">{t('inbox.rail.empty')}</p>
        {/if}
      </div>
    </nav>

    <section class="message-pane" aria-label={t('inbox.list.aria')}>
      <div class="filter-bar">
        <div class="search-box">
          <Icon name="Search" size={16} />
          <input
            class="search-input"
            type="search"
            bind:value={search}
            placeholder={t('inbox.search.placeholder')}
            aria-label={t('inbox.search.aria')}
          />
          {#if search}
            <button
              type="button"
              class="search-clear"
              onclick={() => (search = '')}
              aria-label={t('inbox.search.clear')}
            >
              <Icon name="Close" size={14} />
            </button>
          {/if}
        </div>

        <div class="segmented" role="group" aria-label={t('inbox.status.aria')}>
          {#each statusOptions as option (option.value || 'all')}
            <button
              type="button"
              class="segment{filters.status === option.value ? ' is-active' : ''}"
              aria-pressed={filters.status === option.value}
              onclick={() => applyParams({ status: option.value || null })}
            >
              {t(option.labelKey)}
            </button>
          {/each}
        </div>

        <select
          class="input filter-select"
          value={filters.priority ? String(filters.priority) : ''}
          onchange={(event) =>
            applyParams({ priority: (event.target as HTMLSelectElement).value || null })}
          aria-label={t('inbox.priority.aria')}
        >
          <option value="">{t('inbox.priority.all')}</option>
          {#each [5, 4, 3, 2, 1] as value (value)}
            <option {value}>P{value}</option>
          {/each}
        </select>

        <input
          class="input filter-tag mono"
          value={filters.tag}
          onchange={(event) =>
            applyParams({ tag: (event.target as HTMLInputElement).value || null })}
          placeholder={t('inbox.tag.placeholder')}
          aria-label={t('inbox.tag.aria')}
        />

        <button
          type="button"
          class="icon-button pin-filter{filters.pinned ? ' is-active' : ''}"
          aria-pressed={filters.pinned === true}
          title={filters.pinned ? t('inbox.pinned.all') : t('inbox.pinned.only')}
          aria-label={filters.pinned ? t('inbox.pinned.all') : t('inbox.pinned.only')}
          onclick={() => applyParams({ pinned: filters.pinned ? null : '1' })}
        >
          <Icon name="Pin" size={16} />
        </button>

        <button
          type="button"
          class="text-button"
          onclick={toggleSelectMode}
          aria-pressed={selectMode}
        >
          {selectMode ? t('inbox.select.exit') : t('inbox.select.enter')}
        </button>
        <!-- 导出走 Go 后端 /api 接口，不是 Kit 路由；data-sveltekit-reload 强制整页下载 -->
        <!-- eslint-disable svelte/no-navigation-without-resolve -->
        <a class="text-button" href={exportHref} data-sveltekit-reload>{t('inbox.export')}</a>
        <!-- eslint-enable svelte/no-navigation-without-resolve -->

        {#if hasFilters}
          <button
            type="button"
            class="text-button filter-reset"
            onclick={() =>
              applyParams({
                topic: null,
                q: null,
                status: null,
                priority: null,
                tag: null,
                pinned: null
              })}
          >
            {t('inbox.filters.clear')}
          </button>
        {/if}
      </div>

      {#if selectMode}
        <div class="bulk-bar" role="toolbar" aria-label={t('inbox.bulk.aria')}>
          <span class="mono">{t('inbox.bulk.selected', { count: selected.size })}</span>
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            disabled={selected.size === 0}
            onclick={() => void handleBatch('read')}
          >
            {t('inbox.bulk.read')}
          </button>
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            disabled={selected.size === 0}
            onclick={() => void handleBatch('unread')}
          >
            {t('inbox.bulk.unread')}
          </button>
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            disabled={selected.size === 0}
            onclick={() => void handleBatch('pin')}
          >
            {t('inbox.bulk.pin')}
          </button>
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            disabled={selected.size === 0}
            onclick={() => void handleBatch('archive')}
          >
            {t('inbox.bulk.archive')}
          </button>
          <button
            type="button"
            class="btn btn-danger-ghost btn-sm"
            disabled={selected.size === 0}
            onclick={() => (bulkDeleteOpen = true)}
          >
            {t('inbox.bulk.delete')}
          </button>
          <button
            type="button"
            class="text-button"
            onclick={() => (selected = new Set(inbox.state.items.map((item) => item.id)))}
          >
            {t('inbox.bulk.selectPage')}
          </button>
        </div>
      {/if}

      {#if inbox.state.error && inbox.state.status === 'ready'}
        <div class="list-inline-error">
          <InlineError message={inbox.state.error} onRetry={inbox.refresh} />
        </div>
      {/if}

      <div class="message-scroll">
        {#if inbox.pendingSignal > 0}
          <button
            type="button"
            class="new-signal-banner"
            onclick={() => {
              inbox.refresh();
              void loadTopics();
            }}
          >
            <span class="signal-pulse" aria-hidden="true"></span>
            {t('inbox.newSignal', { count: inbox.pendingSignal })}
          </button>
        {/if}

        {#if inbox.state.status === 'loading'}
          {@render listSkeleton()}
        {/if}

        {#if inbox.state.status === 'error'}
          <div class="list-fallback">
            <InlineError message={inbox.state.error} onRetry={inbox.refresh} />
          </div>
        {/if}

        {#if inbox.state.status === 'ready' && inbox.state.items.length === 0}
          {#if hasFilters}
            <div class="list-empty">
              <span class="mono eyebrow">{t('inbox.noMatches.eyebrow')}</span>
              <h2>{t('inbox.noMatches.title')}</h2>
              <p>{t('inbox.noMatches.body')}</p>
              <button
                type="button"
                class="btn btn-secondary"
                onclick={() =>
                  applyParams({
                    topic: null,
                    q: null,
                    status: null,
                    priority: null,
                    tag: null,
                    pinned: null
                  })}
              >
                {t('inbox.filters.clear')}
              </button>
            </div>
          {:else}
            <div class="list-empty">
              <div class="signal-orbit" aria-hidden="true">
                <SignalMark className="signal-mark--xl" />
                <span class="orbit orbit-a"></span>
                <span class="orbit orbit-b"></span>
              </div>
              <span class="mono eyebrow">{t('inbox.empty.eyebrow')}</span>
              <h2>{t('inbox.empty.title')}</h2>
              <p>{t('inbox.empty.body')}</p>
              <button type="button" class="btn btn-primary" onclick={() => (testOpen = true)}>
                <Icon name="Send" size={16} />
                {t('inbox.empty.action')}
              </button>
            </div>
          {/if}
        {/if}

        {#each inbox.state.items as item (item.id)}
          <MessageRow
            {item}
            active={item.id === selectedId}
            {selectMode}
            selected={selected.has(item.id)}
            onSelect={() => toggleSelected(item.id)}
            onOpen={() => applyParams({ id: item.id })}
            onTogglePin={() => void handleTogglePin(item)}
            pinning={false}
          />
        {/each}

        {#if inbox.state.status === 'ready' && inbox.state.items.length > 0}
          <div bind:this={sentinel} class="load-sentinel" aria-live="polite">
            {#if inbox.loadingMore}
              {t('inbox.loadingMore')}
            {:else if inbox.state.nextCursor}
              {t('inbox.scrollMore')}
            {:else}
              {t('inbox.end')}
            {/if}
          </div>
        {/if}
      </div>
    </section>

    {#if selectedId}
      <button
        type="button"
        class="detail-backdrop"
        aria-label={t('inbox.detail.close')}
        onclick={() => applyParams({ id: null })}
      ></button>
      <MessageDetail
        id={selectedId}
        refreshToken={detailVersion}
        onClose={() => applyParams({ id: null })}
        onMissing={handleDetailMissing}
        onToast={push}
        onMarkRead={handleMarkRead}
        onTogglePin={handleTogglePin}
        onDelete={handleDelete}
      />
    {/if}
  </div>

  <TestMessageDialog
    open={testOpen}
    {topics}
    onClose={() => (testOpen = false)}
    onSent={(topicName) => {
      push(t('inbox.toast.testSent', { topic: topicName }), 'success');
      inbox.refresh();
      void loadTopics();
      tab?.post('test-send');
    }}
  />

  <ConfirmDialog
    open={confirmClear}
    eyebrow={t('inbox.confirm.clearEyebrow')}
    title={t('inbox.confirm.clearTitle', { topic: filters.topic || t('nav.topics') })}
    description={t('inbox.confirm.clearBody')}
    confirmLabel={t('inbox.confirm.clearConfirm')}
    danger
    busy={clearing}
    onCancel={() => (confirmClear = false)}
    onConfirm={() => void handleClearTopic()}
  />

  <ConfirmDialog
    open={bulkDeleteOpen}
    title={t('inbox.confirm.deleteTitle', { count: selected.size })}
    description={t('inbox.confirm.deleteBody')}
    confirmLabel={t('inbox.confirm.deleteConfirm')}
    danger
    onCancel={() => (bulkDeleteOpen = false)}
    onConfirm={() => {
      bulkDeleteOpen = false;
      void handleBatch('delete');
    }}
  />

  <ToastViewport toast={toasts.item} />
</div>
