import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';

import {
  batchMessages,
  clearTopic,
  exportMessagesUrl,
  listTopics,
  markAllRead,
  type BatchAction
} from '../api/messages';
import type { MessageItem, TopicSummary } from '../api/types';
import { ConfirmDialog } from '../components/Dialog';
import { InlineError } from '../components/Feedback';
import {
  CheckIcon,
  CloseIcon,
  PinIcon,
  RefreshIcon,
  SearchIcon,
  SendIcon,
  SignalMark,
  TrashIcon
} from '../components/Icons';
import { MessageDetail } from '../components/MessageDetail';
import { MessageRow } from '../components/MessageRow';
import { TestMessageDialog } from '../components/TestMessageDialog';
import { ToastViewport, useToast } from '../components/Toast';
import { useArrivalNotify } from '../hooks/useArrivalNotify';
import { notifyWorkspace, useEventStream, useTabSync } from '../hooks/useEventStream';
import { useInbox, type InboxFilters } from '../hooks/useInbox';
import { useWorkspace } from '../hooks/useWorkspace';
import { useI18n } from '../i18n/I18nProvider';
import type { MessageKey } from '../i18n/messages';
import { formatNumber } from '../lib/format';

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

function ListSkeleton() {
  return (
    <div className="message-skeleton" aria-hidden="true">
      {Array.from({ length: 6 }).map((_, index) => (
        <div key={index} className="skeleton-row">
          <span className="skeleton skeleton-line skeleton-short" />
          <span className="skeleton skeleton-line" />
        </div>
      ))}
    </div>
  );
}

export function InboxPage() {
  const [params, setParams] = useSearchParams();
  const { overview } = useWorkspace();
  const { toast, push } = useToast();
  const { t } = useI18n();

  const filters = useMemo<InboxFilters>(() => {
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
  }, [params]);

  const selectedId = params.get('id') ?? '';
  const [selectMode, setSelectMode] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [bulkDeleteOpen, setBulkDeleteOpen] = useState(false);

  const applyParams = useCallback(
    (updates: Record<string, string | null>) => {
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous);
          for (const [key, value] of Object.entries(updates)) {
            if (!value) next.delete(key);
            else next.set(key, value);
          }
          // 任何筛选变化都关闭详情，避免展示与列表不一致的消息。
          if (!('id' in updates)) next.delete('id');
          return next;
        },
        { replace: true }
      );
      // 筛选变化后保留旧选择会操作到已不可见的消息，直接清空。
      setSelected(new Set());
      setSelectMode(false);
    },
    [setParams]
  );

  const [search, setSearch] = useState(filters.q);
  useEffect(() => {
    setSearch(filters.q);
  }, [filters.q]);
  useEffect(() => {
    const timer = window.setTimeout(() => {
      if (search !== filters.q) applyParams({ q: search || null });
    }, 320);
    return () => window.clearTimeout(timer);
  }, [search, filters.q, applyParams]);

  const [topics, setTopics] = useState<TopicSummary[]>([]);
  const [detailVersion, setDetailVersion] = useState(0);
  const [testOpen, setTestOpen] = useState(false);
  const [confirmClear, setConfirmClear] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [markingAll, setMarkingAll] = useState(false);

  const loadTopics = useCallback(async () => {
    try {
      const data = await listTopics();
      setTopics(data.topics);
    } catch {
      // 主题导航是辅助信息，失败时保留上一次结果，由列表错误提示兜底。
    }
  }, []);

  useEffect(() => {
    void loadTopics();
  }, [loadTopics]);

  const eventTimer = useRef<number | null>(null);
  const pendingNewMessage = useRef(false);
  const syncRef = useRef<() => void>(() => {});
  const broadcast = useTabSync(() => syncRef.current());
  const inbox = useInbox(filters, broadcast);
  // ref 写入放在 effect 中（react-hooks/refs）；广播与 SSE 回调都在提交后触发。
  useEffect(() => {
    syncRef.current = () => {
      inbox.refresh();
      void loadTopics();
      setDetailVersion((value) => value + 1);
    };
  });

  const notifyArrival = useArrivalNotify();
  const stream = useEventStream({
    onEvent: (event) => {
      if (event.event === 'message') {
        notifyArrival(event.id);
        pendingNewMessage.current = true;
      }
      // 批量操作会逐条广播；合并到一次刷新，避免事件风暴。
      if (eventTimer.current !== null) return;
      eventTimer.current = window.setTimeout(() => {
        eventTimer.current = null;
        inbox.handleSignal(pendingNewMessage.current);
        pendingNewMessage.current = false;
        void loadTopics();
        setDetailVersion((value) => value + 1);
      }, 150);
    },
    onOpen: (reconnected) => {
      if (!reconnected) return;
      inbox.refresh();
      void loadTopics();
      setDetailVersion((value) => value + 1);
    }
  });

  const handleMarkRead = useCallback(
    async (id: string, read: boolean) => {
      await inbox.markRead(id, read);
      void loadTopics();
    },
    [inbox, loadTopics]
  );

  const handleTogglePin = useCallback(
    async (item: MessageItem) => {
      await inbox.togglePin(item);
      void loadTopics();
    },
    [inbox, loadTopics]
  );

  const handleDelete = useCallback(
    async (id: string) => {
      await inbox.deleteItem(id);
      void loadTopics();
    },
    [inbox, loadTopics]
  );

  const toggleSelected = useCallback((id: string) => {
    setSelected((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }, []);

  const toggleSelectMode = useCallback(() => {
    setSelectMode((current) => !current);
    setSelected(new Set());
  }, []);

  const handleBatch = useCallback(
    async (action: BatchAction) => {
      if (selected.size === 0) return;
      try {
        const result = await batchMessages([...selected], action);
        push(
          result.failed > 0
            ? t('inbox.toast.batchFailed', { updated: result.updated, failed: result.failed })
            : t('inbox.toast.batch', { updated: result.updated }),
          result.failed > 0 ? 'danger' : 'success'
        );
        setSelected(new Set());
        setSelectMode(false);
        inbox.refresh();
        notifyWorkspace();
        void loadTopics();
      } catch (cause) {
        push(cause instanceof Error ? cause.message : t('inbox.toast.batchError'), 'danger');
      }
    },
    [selected, push, inbox, loadTopics, t]
  );

  const handleDetailMissing = useCallback(() => {
    applyParams({ id: null });
    inbox.refresh();
    push(t('inbox.toast.detailMissing'), 'danger');
  }, [applyParams, inbox, push, t]);

  const handleMarkAll = async () => {
    setMarkingAll(true);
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
      broadcast('read-all');
    } catch (cause) {
      push(cause instanceof Error ? cause.message : t('inbox.toast.markAllFailed'), 'danger');
    } finally {
      setMarkingAll(false);
    }
  };

  const handleClearTopic = async () => {
    if (!filters.topic) return;
    setClearing(true);
    try {
      const result = await clearTopic(filters.topic);
      push(t('inbox.toast.cleared', { topic: filters.topic, count: result.cleared }), 'success');
      setConfirmClear(false);
      if (selectedId) applyParams({ id: null });
      inbox.refresh();
      notifyWorkspace();
      void loadTopics();
      broadcast('clear-topic');
    } catch (cause) {
      push(cause instanceof Error ? cause.message : t('inbox.toast.clearFailed'), 'danger');
    } finally {
      setClearing(false);
    }
  };

  const sentinelRef = useRef<HTMLDivElement | null>(null);
  const { nextCursor } = inbox.state;
  const { loadMore } = inbox;
  useEffect(() => {
    const node = sentinelRef.current;
    if (!node || !nextCursor) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting) void loadMore();
      },
      { rootMargin: '240px' }
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [nextCursor, loadMore]);

  const hasFilters = Boolean(
    filters.topic ||
    filters.q ||
    filters.status ||
    filters.priority ||
    filters.tag ||
    filters.pinned
  );
  const unread = overview.data?.unread ?? 0;
  const total = overview.data?.messages ?? 0;
  const exportHref = useMemo(() => exportMessagesUrl(filters, 'csv'), [filters]);
  const topicCount = topics.length;
  const currentTopic = topics.find((item) => item.name === filters.topic);

  return (
    <div className="page inbox-page">
      <header className="inbox-head">
        <div className="inbox-head-main">
          <span className="mono eyebrow">{t('inbox.eyebrow')}</span>
          <h1>{t('inbox.title')}</h1>
          <p>
            {currentTopic
              ? t('inbox.desc.topic', {
                  topic: currentTopic.name,
                  count: formatNumber(currentTopic.message_count)
                })
              : t('inbox.desc.all')}
          </p>
        </div>
        <div className="inbox-head-side">
          <div className="inbox-stats">
            <span className="meter">
              <strong>{formatNumber(unread)}</strong>
              <small>{t('inbox.stat.unread')}</small>
            </span>
            <span className="meter">
              <strong>{formatNumber(total)}</strong>
              <small>{t('inbox.stat.messages')}</small>
            </span>
            <span className="meter">
              <strong>{formatNumber(topicCount)}</strong>
              <small>{t('inbox.stat.topics')}</small>
            </span>
            <span className={`stream-chip is-${stream}`} title={t('inbox.stream.aria')}>
              <span className="status-dot" />
              {t(streamLabels[stream])}
            </span>
          </div>
          <div className="inbox-actions">
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => void handleMarkAll()}
              disabled={markingAll || unread === 0}
            >
              <CheckIcon size={16} />
              {filters.topic ? t('inbox.markAll.topic') : t('inbox.markAll.all')}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setConfirmClear(true)}
              disabled={!filters.topic}
              title={
                filters.topic
                  ? t('inbox.clearTopic.title', { topic: filters.topic })
                  : t('inbox.clearTopic.disabled')
              }
            >
              <TrashIcon size={16} />
              {t('inbox.clearTopic')}
            </button>
            <button type="button" className="btn btn-primary" onClick={() => setTestOpen(true)}>
              <SendIcon size={16} />
              {t('inbox.test')}
            </button>
            <button
              type="button"
              className="icon-button"
              onClick={() => {
                inbox.refresh();
                void loadTopics();
              }}
              title={t('inbox.refresh')}
              aria-label={t('inbox.refresh')}
            >
              <RefreshIcon size={17} />
            </button>
          </div>
        </div>
      </header>

      <div className={`inbox-body${selectedId ? ' has-detail' : ''}`}>
        <nav className="topic-rail" aria-label={t('inbox.rail.aria')}>
          <div className="topic-rail-head">
            <span className="mono eyebrow">{t('inbox.rail.title')}</span>
            <span className="mono topic-rail-count">{topics.length}</span>
          </div>
          <div className="topic-list">
            <button
              type="button"
              className={`topic-item${filters.topic ? '' : ' is-active'}`}
              onClick={() => applyParams({ topic: null })}
            >
              <span className="topic-copy">
                <span className="topic-name">{t('inbox.rail.all')}</span>
                <span className="mono topic-slug">{t('common.all')}</span>
              </span>
              <span className="mono topic-count">{formatNumber(total)}</span>
            </button>
            {topics.map((topic) => (
              <button
                key={topic.name}
                type="button"
                className={`topic-item${filters.topic === topic.name ? ' is-active' : ''}`}
                onClick={() => applyParams({ topic: topic.name })}
              >
                <span className="topic-copy">
                  <span className="topic-name">{topic.display_name || topic.name}</span>
                  <span className="mono topic-slug">#{topic.name}</span>
                </span>
                {topic.unread_count > 0 ? (
                  <span className="mono topic-unread">{topic.unread_count}</span>
                ) : (
                  <span className="mono topic-count">{topic.message_count}</span>
                )}
              </button>
            ))}
            {topics.length === 0 && <p className="topic-rail-empty">{t('inbox.rail.empty')}</p>}
          </div>
        </nav>

        <section className="message-pane" aria-label={t('inbox.list.aria')}>
          <div className="filter-bar">
            <div className="search-box">
              <SearchIcon size={16} />
              <input
                className="search-input"
                type="search"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder={t('inbox.search.placeholder')}
                aria-label={t('inbox.search.aria')}
              />
              {search && (
                <button
                  type="button"
                  className="search-clear"
                  onClick={() => setSearch('')}
                  aria-label={t('inbox.search.clear')}
                >
                  <CloseIcon size={14} />
                </button>
              )}
            </div>

            <div className="segmented" role="group" aria-label={t('inbox.status.aria')}>
              {statusOptions.map((option) => (
                <button
                  key={option.value || 'all'}
                  type="button"
                  className={`segment${filters.status === option.value ? ' is-active' : ''}`}
                  aria-pressed={filters.status === option.value}
                  onClick={() => applyParams({ status: option.value || null })}
                >
                  {t(option.labelKey)}
                </button>
              ))}
            </div>

            <select
              className="input filter-select"
              value={filters.priority ? String(filters.priority) : ''}
              onChange={(event) => applyParams({ priority: event.target.value || null })}
              aria-label={t('inbox.priority.aria')}
            >
              <option value="">{t('inbox.priority.all')}</option>
              {[5, 4, 3, 2, 1].map((value) => (
                <option key={value} value={value}>
                  P{value}
                </option>
              ))}
            </select>

            <input
              className="input filter-tag mono"
              value={filters.tag}
              onChange={(event) => applyParams({ tag: event.target.value || null })}
              placeholder={t('inbox.tag.placeholder')}
              aria-label={t('inbox.tag.aria')}
            />

            <button
              type="button"
              className={`icon-button pin-filter${filters.pinned ? ' is-active' : ''}`}
              aria-pressed={filters.pinned === true}
              title={filters.pinned ? t('inbox.pinned.all') : t('inbox.pinned.only')}
              aria-label={filters.pinned ? t('inbox.pinned.all') : t('inbox.pinned.only')}
              onClick={() => applyParams({ pinned: filters.pinned ? null : '1' })}
            >
              <PinIcon size={16} />
            </button>

            <button
              type="button"
              className="text-button"
              onClick={toggleSelectMode}
              aria-pressed={selectMode}
            >
              {selectMode ? t('inbox.select.exit') : t('inbox.select.enter')}
            </button>
            <a className="text-button" href={exportHref}>
              {t('inbox.export')}
            </a>

            {hasFilters && (
              <button
                type="button"
                className="text-button filter-reset"
                onClick={() =>
                  applyParams({
                    topic: null,
                    q: null,
                    status: null,
                    priority: null,
                    tag: null,
                    pinned: null
                  })
                }
              >
                {t('inbox.filters.clear')}
              </button>
            )}
          </div>

          {selectMode && (
            <div className="bulk-bar" role="toolbar" aria-label={t('inbox.bulk.aria')}>
              <span className="mono">{t('inbox.bulk.selected', { count: selected.size })}</span>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                disabled={selected.size === 0}
                onClick={() => void handleBatch('read')}
              >
                {t('inbox.bulk.read')}
              </button>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                disabled={selected.size === 0}
                onClick={() => void handleBatch('unread')}
              >
                {t('inbox.bulk.unread')}
              </button>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                disabled={selected.size === 0}
                onClick={() => void handleBatch('pin')}
              >
                {t('inbox.bulk.pin')}
              </button>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                disabled={selected.size === 0}
                onClick={() => void handleBatch('archive')}
              >
                {t('inbox.bulk.archive')}
              </button>
              <button
                type="button"
                className="btn btn-danger-ghost btn-sm"
                disabled={selected.size === 0}
                onClick={() => setBulkDeleteOpen(true)}
              >
                {t('inbox.bulk.delete')}
              </button>
              <button
                type="button"
                className="text-button"
                onClick={() => setSelected(new Set(inbox.state.items.map((item) => item.id)))}
              >
                {t('inbox.bulk.selectPage')}
              </button>
            </div>
          )}

          {inbox.state.error && inbox.state.status === 'ready' && (
            <div className="list-inline-error">
              <InlineError message={inbox.state.error} onRetry={inbox.refresh} />
            </div>
          )}

          <div className="message-scroll">
            {inbox.pendingSignal > 0 && (
              <button
                type="button"
                className="new-signal-banner"
                onClick={() => {
                  inbox.refresh();
                  void loadTopics();
                }}
              >
                <span className="signal-pulse" aria-hidden="true" />
                {t('inbox.newSignal', { count: inbox.pendingSignal })}
              </button>
            )}

            {inbox.state.status === 'loading' && <ListSkeleton />}

            {inbox.state.status === 'error' && (
              <div className="list-fallback">
                <InlineError message={inbox.state.error} onRetry={() => inbox.refresh()} />
              </div>
            )}

            {inbox.state.status === 'ready' &&
              inbox.state.items.length === 0 &&
              (hasFilters ? (
                <div className="list-empty">
                  <span className="mono eyebrow">{t('inbox.noMatches.eyebrow')}</span>
                  <h2>{t('inbox.noMatches.title')}</h2>
                  <p>{t('inbox.noMatches.body')}</p>
                  <button
                    type="button"
                    className="btn btn-secondary"
                    onClick={() =>
                      applyParams({
                        topic: null,
                        q: null,
                        status: null,
                        priority: null,
                        tag: null,
                        pinned: null
                      })
                    }
                  >
                    {t('inbox.filters.clear')}
                  </button>
                </div>
              ) : (
                <div className="list-empty">
                  <div className="signal-orbit" aria-hidden="true">
                    <SignalMark className="signal-mark--xl" />
                    <span className="orbit orbit-a" />
                    <span className="orbit orbit-b" />
                  </div>
                  <span className="mono eyebrow">{t('inbox.empty.eyebrow')}</span>
                  <h2>{t('inbox.empty.title')}</h2>
                  <p>{t('inbox.empty.body')}</p>
                  <button
                    type="button"
                    className="btn btn-primary"
                    onClick={() => setTestOpen(true)}
                  >
                    <SendIcon size={16} />
                    {t('inbox.empty.action')}
                  </button>
                </div>
              ))}

            {inbox.state.items.map((item) => (
              <MessageRow
                key={item.id}
                item={item}
                active={item.id === selectedId}
                selectMode={selectMode}
                selected={selected.has(item.id)}
                onSelect={() => toggleSelected(item.id)}
                onOpen={() => applyParams({ id: item.id })}
                onTogglePin={() => void handleTogglePin(item)}
                pinning={false}
              />
            ))}

            {inbox.state.status === 'ready' && inbox.state.items.length > 0 && (
              <div ref={sentinelRef} className="load-sentinel" aria-live="polite">
                {inbox.loadingMore
                  ? t('inbox.loadingMore')
                  : inbox.state.nextCursor
                    ? t('inbox.scrollMore')
                    : t('inbox.end')}
              </div>
            )}
          </div>
        </section>

        {selectedId && (
          <>
            <button
              type="button"
              className="detail-backdrop"
              aria-label={t('inbox.detail.close')}
              onClick={() => applyParams({ id: null })}
            />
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
          </>
        )}
      </div>

      <TestMessageDialog
        open={testOpen}
        topics={topics}
        onClose={() => setTestOpen(false)}
        onSent={(topicName) => {
          push(t('inbox.toast.testSent', { topic: topicName }), 'success');
          inbox.refresh();
          void loadTopics();
          broadcast('test-send');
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
        onCancel={() => setConfirmClear(false)}
        onConfirm={() => void handleClearTopic()}
      />

      <ConfirmDialog
        open={bulkDeleteOpen}
        title={t('inbox.confirm.deleteTitle', { count: selected.size })}
        description={t('inbox.confirm.deleteBody')}
        confirmLabel={t('inbox.confirm.deleteConfirm')}
        danger
        onCancel={() => setBulkDeleteOpen(false)}
        onConfirm={() => {
          setBulkDeleteOpen(false);
          void handleBatch('delete');
        }}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
