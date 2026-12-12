import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";

import {
  batchMessages,
  clearTopic,
  exportMessagesUrl,
  listTopics,
  markAllRead,
  type BatchAction,
} from "../api/messages";
import type { MessageItem, TopicSummary } from "../api/types";
import { ConfirmDialog } from "../components/Dialog";
import { InlineError } from "../components/Feedback";
import {
  CheckIcon,
  CloseIcon,
  PinIcon,
  RefreshIcon,
  SearchIcon,
  SendIcon,
  SignalMark,
  TrashIcon,
} from "../components/Icons";
import { MessageDetail } from "../components/MessageDetail";
import { MessageRow } from "../components/MessageRow";
import { TestMessageDialog } from "../components/TestMessageDialog";
import { ToastViewport, useToast } from "../components/Toast";
import { useArrivalNotify } from "../hooks/useArrivalNotify";
import { notifyWorkspace, useEventStream, useTabSync } from "../hooks/useEventStream";
import { useInbox, type InboxFilters } from "../hooks/useInbox";
import { useWorkspace } from "../hooks/useWorkspace";
import { formatNumber } from "../lib/format";

const statusOptions: Array<{ value: InboxFilters["status"]; label: string }> = [
  { value: "", label: "全部" },
  { value: "unread", label: "未读" },
  { value: "read", label: "已读" },
  { value: "archived", label: "已归档" },
];

const streamLabels = {
  connecting: "正在连接",
  open: "实时已连接",
  reconnecting: "重连中",
  closed: "实时连接中断",
} as const;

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

  const filters = useMemo<InboxFilters>(() => {
    const status = params.get("status");
    const priority = Number(params.get("priority"));
    return {
      topic: params.get("topic") ?? "",
      q: params.get("q") ?? "",
      status:
        status === "unread" || status === "read" || status === "archived" ? status : "",
      priority:
        Number.isInteger(priority) && priority >= 1 && priority <= 5 ? priority : null,
      tag: params.get("tag") ?? "",
      pinned: params.get("pinned") === "1" ? true : null,
    };
  }, [params]);

  const selectedId = params.get("id") ?? "";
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
          if (!("id" in updates)) next.delete("id");
          return next;
        },
        { replace: true },
      );
      // 筛选变化后保留旧选择会操作到已不可见的消息，直接清空。
      setSelected(new Set());
      setSelectMode(false);
    },
    [setParams],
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
  syncRef.current = () => {
    inbox.refresh();
    void loadTopics();
    setDetailVersion((value) => value + 1);
  };

  const notifyArrival = useArrivalNotify();
  const stream = useEventStream({
    onEvent: (event) => {
      if (event.event === "message") {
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
    },
  });

  const handleMarkRead = useCallback(
    async (id: string, read: boolean) => {
      await inbox.markRead(id, read);
      void loadTopics();
    },
    [inbox, loadTopics],
  );

  const handleTogglePin = useCallback(
    async (item: MessageItem) => {
      await inbox.togglePin(item);
      void loadTopics();
    },
    [inbox, loadTopics],
  );

  const handleDelete = useCallback(
    async (id: string) => {
      await inbox.deleteItem(id);
      void loadTopics();
    },
    [inbox, loadTopics],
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
          result.failed > 0 ? `已处理 ${result.updated} 条，${result.failed} 条失败` : `已处理 ${result.updated} 条`,
          result.failed > 0 ? "danger" : "success",
        );
        setSelected(new Set());
        setSelectMode(false);
        inbox.refresh();
        notifyWorkspace();
        void loadTopics();
      } catch (cause) {
        push(cause instanceof Error ? cause.message : "批量操作失败", "danger");
      }
    },
    [selected, push, inbox, loadTopics],
  );

  const handleDetailMissing = useCallback(() => {
    applyParams({ id: null });
    inbox.refresh();
    push("这条消息已经被删除", "danger");
  }, [applyParams, inbox, push]);

  const handleMarkAll = async () => {
    setMarkingAll(true);
    try {
      const result = await markAllRead(filters.topic || undefined);
      push(result.marked > 0 ? `已标记 ${result.marked} 条为已读` : "当前没有未读消息", "success");
      inbox.refresh();
      notifyWorkspace();
      void loadTopics();
      broadcast("read-all");
    } catch (cause) {
      push(cause instanceof Error ? cause.message : "全部已读失败", "danger");
    } finally {
      setMarkingAll(false);
    }
  };

  const handleClearTopic = async () => {
    if (!filters.topic) return;
    setClearing(true);
    try {
      const result = await clearTopic(filters.topic);
      push(`已清空 #${filters.topic} 的 ${result.cleared} 条消息`, "success");
      setConfirmClear(false);
      if (selectedId) applyParams({ id: null });
      inbox.refresh();
      notifyWorkspace();
      void loadTopics();
      broadcast("clear-topic");
    } catch (cause) {
      push(cause instanceof Error ? cause.message : "清空主题失败", "danger");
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
      { rootMargin: "240px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [nextCursor, loadMore]);

  const hasFilters = Boolean(
    filters.topic || filters.q || filters.status || filters.priority || filters.tag || filters.pinned,
  );
  const unread = overview.data?.unread ?? 0;
  const total = overview.data?.messages ?? 0;
  const exportHref = useMemo(() => exportMessagesUrl(filters, "csv"), [filters]);
  const topicCount = topics.length;
  const currentTopic = topics.find((item) => item.name === filters.topic);

  return (
    <div className="page inbox-page">
      <header className="inbox-head">
        <div className="inbox-head-main">
          <span className="mono eyebrow">INBOX</span>
          <h1>收件箱</h1>
          <p>
            {currentTopic
              ? `正在查看 #${currentTopic.name}，共 ${formatNumber(currentTopic.message_count)} 条消息。`
              : "所有应用经由 Apprise 的 ntfy 地址汇入这里的同一股信号。"}
          </p>
        </div>
        <div className="inbox-head-side">
          <div className="inbox-stats">
            <span className="meter">
              <strong>{formatNumber(unread)}</strong>
              <small>未读</small>
            </span>
            <span className="meter">
              <strong>{formatNumber(total)}</strong>
              <small>消息</small>
            </span>
            <span className="meter">
              <strong>{formatNumber(topicCount)}</strong>
              <small>主题</small>
            </span>
            <span className={`stream-chip is-${stream}`} title="管理端实时事件流">
              <span className="status-dot" />
              {streamLabels[stream]}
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
              {filters.topic ? "本主题全部已读" : "全部已读"}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setConfirmClear(true)}
              disabled={!filters.topic}
              title={filters.topic ? `清空 #${filters.topic}` : "先选择一个主题"}
            >
              <TrashIcon size={16} />
              清空主题
            </button>
            <button type="button" className="btn btn-primary" onClick={() => setTestOpen(true)}>
              <SendIcon size={16} />
              测试发送
            </button>
            <button
              type="button"
              className="icon-button"
              onClick={() => {
                inbox.refresh();
                void loadTopics();
              }}
              title="刷新列表"
              aria-label="刷新列表"
            >
              <RefreshIcon size={17} />
            </button>
          </div>
        </div>
      </header>

      <div className={`inbox-body${selectedId ? " has-detail" : ""}`}>
        <nav className="topic-rail" aria-label="主题筛选">
          <div className="topic-rail-head">
            <span className="mono eyebrow">TOPICS</span>
            <span className="mono topic-rail-count">{topics.length}</span>
          </div>
          <div className="topic-list">
            <button
              type="button"
              className={`topic-item${filters.topic ? "" : " is-active"}`}
              onClick={() => applyParams({ topic: null })}
            >
              <span className="topic-copy">
                <span className="topic-name">全部主题</span>
                <span className="mono topic-slug">ALL</span>
              </span>
              <span className="mono topic-count">{formatNumber(total)}</span>
            </button>
            {topics.map((topic) => (
              <button
                key={topic.name}
                type="button"
                className={`topic-item${filters.topic === topic.name ? " is-active" : ""}`}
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
            {topics.length === 0 && (
              <p className="topic-rail-empty">还没有主题。第一次发布时会自动创建。</p>
            )}
          </div>
        </nav>

        <section className="message-pane" aria-label="消息列表">
          <div className="filter-bar">
            <div className="search-box">
              <SearchIcon size={16} />
              <input
                className="search-input"
                type="search"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder="搜索标题或正文"
                aria-label="搜索消息"
              />
              {search && (
                <button
                  type="button"
                  className="search-clear"
                  onClick={() => setSearch("")}
                  aria-label="清除搜索"
                >
                  <CloseIcon size={14} />
                </button>
              )}
            </div>

            <div className="segmented" role="group" aria-label="已读状态">
              {statusOptions.map((option) => (
                <button
                  key={option.value || "all"}
                  type="button"
                  className={`segment${filters.status === option.value ? " is-active" : ""}`}
                  aria-pressed={filters.status === option.value}
                  onClick={() => applyParams({ status: option.value || null })}
                >
                  {option.label}
                </button>
              ))}
            </div>

            <select
              className="input filter-select"
              value={filters.priority ? String(filters.priority) : ""}
              onChange={(event) => applyParams({ priority: event.target.value || null })}
              aria-label="按优先级筛选"
            >
              <option value="">全部优先级</option>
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
              placeholder="标签"
              aria-label="按标签筛选"
            />

            <button
              type="button"
              className={`icon-button pin-filter${filters.pinned ? " is-active" : ""}`}
              aria-pressed={filters.pinned === true}
              title={filters.pinned ? "显示全部消息" : "只看钉住"}
              aria-label={filters.pinned ? "显示全部消息" : "只看钉住"}
              onClick={() => applyParams({ pinned: filters.pinned ? null : "1" })}
            >
              <PinIcon size={16} />
            </button>

            <button
              type="button"
              className="text-button"
              onClick={toggleSelectMode}
              aria-pressed={selectMode}
            >
              {selectMode ? "退出选择" : "选择"}
            </button>
            <a className="text-button" href={exportHref}>
              导出 CSV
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
                    pinned: null,
                  })
                }
              >
                清除筛选
              </button>
            )}
          </div>

          {selectMode && (
            <div className="bulk-bar" role="toolbar" aria-label="批量操作">
              <span className="mono">{selected.size} 条已选</span>
              <button type="button" className="btn btn-secondary btn-sm" disabled={selected.size === 0} onClick={() => void handleBatch("read")}>
                已读
              </button>
              <button type="button" className="btn btn-secondary btn-sm" disabled={selected.size === 0} onClick={() => void handleBatch("unread")}>
                未读
              </button>
              <button type="button" className="btn btn-secondary btn-sm" disabled={selected.size === 0} onClick={() => void handleBatch("pin")}>
                钉住
              </button>
              <button type="button" className="btn btn-secondary btn-sm" disabled={selected.size === 0} onClick={() => void handleBatch("archive")}>
                归档
              </button>
              <button type="button" className="btn btn-danger-ghost btn-sm" disabled={selected.size === 0} onClick={() => setBulkDeleteOpen(true)}>
                删除
              </button>
              <button
                type="button"
                className="text-button"
                onClick={() => setSelected(new Set(inbox.state.items.map((item) => item.id)))}
              >
                全选本页
              </button>
            </div>
          )}

          {inbox.state.error && inbox.state.status === "ready" && (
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
                {inbox.pendingSignal} 条新信号 · 点击刷新
              </button>
            )}

            {inbox.state.status === "loading" && <ListSkeleton />}

            {inbox.state.status === "error" && (
              <div className="list-fallback">
                <InlineError message={inbox.state.error} onRetry={() => inbox.refresh()} />
              </div>
            )}

            {inbox.state.status === "ready" && inbox.state.items.length === 0 && (
              hasFilters ? (
                <div className="list-empty">
                  <span className="mono eyebrow">NO MATCHES</span>
                  <h2>没有符合条件的信号</h2>
                  <p>尝试调整关键词、状态或优先级，或者切换到别的主题。</p>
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
                        pinned: null,
                      })
                    }
                  >
                    清除筛选
                  </button>
                </div>
              ) : (
                <div className="list-empty">
                  <div className="signal-orbit" aria-hidden="true">
                    <SignalMark className="signal-mark--xl" />
                    <span className="orbit orbit-a" />
                    <span className="orbit orbit-b" />
                  </div>
                  <span className="mono eyebrow">WAITING FOR THE FIRST SIGNAL</span>
                  <h2>还没有第一条传言</h2>
                  <p>
                    从任意配置了 Apprise ntfys:// 地址的应用发送消息，它会立刻出现在这里；也可以先发一条测试消息验证接入。
                  </p>
                  <button type="button" className="btn btn-primary" onClick={() => setTestOpen(true)}>
                    <SendIcon size={16} />
                    发送测试消息
                  </button>
                </div>
              )
            )}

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

            {inbox.state.status === "ready" && inbox.state.items.length > 0 && (
              <div ref={sentinelRef} className="load-sentinel" aria-live="polite">
                {inbox.loadingMore
                  ? "正在加载更多…"
                  : inbox.state.nextCursor
                    ? "继续滚动加载"
                    : "已到最早一条"}
              </div>
            )}
          </div>
        </section>

        {selectedId && (
          <>
            <button
              type="button"
              className="detail-backdrop"
              aria-label="关闭详情"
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
          push(`测试消息已发送到 #${topicName}`, "success");
          inbox.refresh();
          void loadTopics();
          broadcast("test-send");
        }}
      />

      <ConfirmDialog
        open={confirmClear}
        eyebrow="CLEAR TOPIC"
        title={`清空 #${filters.topic || "主题"}？`}
        description="该主题下的全部消息与附件会被删除，且无法恢复。之后的发布不受影响。"
        confirmLabel="清空"
        danger
        busy={clearing}
        onCancel={() => setConfirmClear(false)}
        onConfirm={() => void handleClearTopic()}
      />

      <ConfirmDialog
        open={bulkDeleteOpen}
        title={`删除选中的 ${selected.size} 条消息？`}
        description="删除会同时回收附件，不可恢复。"
        confirmLabel="删除消息"
        danger
        onCancel={() => setBulkDeleteOpen(false)}
        onConfirm={() => {
          setBulkDeleteOpen(false);
          void handleBatch("delete");
        }}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
