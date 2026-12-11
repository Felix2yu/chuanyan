import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  CalendarClock,
  CheckCheck,
  CircleDot,
  Inbox,
  Layers,
  ListChecks,
  Mail,
  Menu,
  Moon,
  Network,
  Pin,
  PinOff,
  Plus,
  RefreshCw,
  Search,
  Settings,
  Sparkles,
  Sun,
  Trash2,
  Wifi,
  WifiOff,
  X,
} from "lucide-react";
import "./styles.css";
import { BridgePage } from "./Bridge";
import { SettingsPage } from "./Settings";
import { Composer, MessageDetail, MessageList, TopicModal } from "./Inbox";
import { Badge, Button, IconButton, Spinner, Toast } from "./components";
import type { AdminMessage, AuthStatus, Bootstrap, StreamEvent, Topic, View } from "./types";
import {
  ApiError,
  authStatus,
  bootstrap,
  bulkMessages,
  clearToken,
  deleteMessage,
  getMessage,
  getToken,
  listMessages,
  login,
  patchMessage,
  readAdminStream,
  readAll,
  setToken,
} from "./api";
import { topicColor } from "./format";

type AuthState = "loading" | "login" | "ready";
type RouteState = { view: View; topic?: string; messageId?: string; page: "inbox" | "bridge" | "settings" };

function parseHash(hash: string): RouteState {
  const clean = hash.replace(/^#\/?/, "");
  if (clean === "bridge") return { view: "all", page: "bridge" };
  if (clean === "settings") return { view: "all", page: "settings" };
  if (clean.startsWith("topic/")) return { view: "topic", topic: decodeURIComponent(clean.slice(6)), page: "inbox" };
  if (clean.startsWith("message/")) return { view: "all", messageId: clean.slice(8), page: "inbox" };
  if (clean === "unread") return { view: "unread", page: "inbox" };
  if (clean === "pinned") return { view: "pinned", page: "inbox" };
  if (clean === "scheduled") return { view: "scheduled", page: "inbox" };
  return { view: "all", page: "inbox" };
}

function useHashRoute() {
  const [route, setRoute] = useState<RouteState>(() => parseHash(window.location.hash));
  useEffect(() => {
    const onChange = () => setRoute(parseHash(window.location.hash));
    window.addEventListener("hashchange", onChange);
    return () => window.removeEventListener("hashchange", onChange);
  }, []);
  const navigate = useCallback((hash: string) => {
    if (window.location.hash === hash) {
      setRoute(parseHash(hash));
    } else {
      window.location.hash = hash;
    }
  }, []);
  return { route, navigate };
}

function initialTheme(): "light" | "dark" {
  try {
    const stored = localStorage.getItem("chuanyan.theme");
    if (stored === "light" || stored === "dark") return stored;
  } catch {
    /* ignore */
  }
  return window.matchMedia?.("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

export function App() {
  const { route, navigate } = useHashRoute();
  const [auth, setAuth] = useState<AuthState>("loading");
  const [status, setStatus] = useState<AuthStatus | null>(null);
  const [authError, setAuthError] = useState("");
  const [data, setData] = useState<Bootstrap | null>(null);
  const [messages, setMessages] = useState<AdminMessage[]>([]);
  const [listLoading, setListLoading] = useState(false);
  const [listError, setListError] = useState("");
  const [hasMore, setHasMore] = useState(false);
  const [nextBefore, setNextBefore] = useState(0);
  const [selected, setSelected] = useState<AdminMessage | null>(null);
  const [search, setSearch] = useState("");
  const [debouncedSearch, setDebouncedSearch] = useState("");
  const [composerOpen, setComposerOpen] = useState(false);
  const [topicModalOpen, setTopicModalOpen] = useState(false);
  const [topicModalTopic, setTopicModalTopic] = useState<Topic | null>(null);
  const [toast, setToast] = useState<{ id: number; message: string; tone: "info" | "success" | "error" } | null>(null);
  const [connected, setConnected] = useState(false);
  const [theme, setTheme] = useState<"light" | "dark">(initialTheme);
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [selectMode, setSelectMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const refreshTimer = useRef<number | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);

  const notify = useCallback((message: string, tone: "info" | "success" | "error" = "info") => {
    setToast({ id: Date.now(), message, tone });
  }, []);

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    try {
      localStorage.setItem("chuanyan.theme", theme);
    } catch {
      /* ignore */
    }
  }, [theme]);

  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedSearch(search.trim()), 260);
    return () => window.clearTimeout(t);
  }, [search]);

  const refreshBootstrap = useCallback(async (quiet = true) => {
    try {
      const res = await bootstrap();
      setData(res);
      return res;
    } catch (err) {
      if (!quiet) notify(err instanceof Error ? err.message : "状态刷新失败", "error");
      if (err instanceof ApiError && err.status === 401) {
        clearToken();
        setAuth("login");
      }
      return null;
    }
  }, [notify]);

  useEffect(() => {
    let mounted = true;
    (async () => {
      try {
        const st = await authStatus();
        if (!mounted) return;
        setStatus(st);
        if (!getToken() && !st.local_anonymous) {
          setAuth("login");
          return;
        }
        try {
          const res = await bootstrap();
          if (!mounted) return;
          setData(res);
          setAuth("ready");
        } catch (err) {
          if (err instanceof ApiError && err.status === 401) {
            clearToken();
            setAuth("login");
          } else {
            setAuthError(err instanceof Error ? err.message : "无法连接服务器");
            setAuth("login");
          }
        }
      } catch (err) {
        if (!mounted) return;
        setAuthError(err instanceof Error ? err.message : "无法连接服务器");
        setAuth("login");
      }
    })();
    return () => {
      mounted = false;
    };
  }, []);

  const requestParams = useCallback(() => {
    const params: Record<string, string | number | boolean> = { limit: 80 };
    if (route.view === "unread") params.view = "unread";
    else if (route.view === "pinned") params.view = "pinned";
    else if (route.view === "scheduled") params.view = "scheduled";
    else params.view = "all";
    if (route.topic) params.topic = route.topic;
    if (debouncedSearch) params.q = debouncedSearch;
    return params;
  }, [route.view, route.topic, debouncedSearch]);

  const loadMessages = useCallback(async (reset = true, before?: number) => {
    setListLoading(true);
    setListError("");
    try {
      const params = requestParams();
      if (!reset && before) params.before = before;
      const res = await listMessages(params);
      setMessages((prev) => (reset ? res.messages : [...prev, ...res.messages]));
      setHasMore(res.has_more);
      setNextBefore(res.next_before);
    } catch (err) {
      setListError(err instanceof Error ? err.message : "消息加载失败");
    } finally {
      setListLoading(false);
    }
  }, [requestParams]);

  useEffect(() => {
    if (auth !== "ready") return;
    void loadMessages(true);
  }, [auth, route.view, route.topic, debouncedSearch, loadMessages]);

  useEffect(() => {
    const messageId = route.messageId;
    if (route.page !== "inbox" || !messageId || auth !== "ready") return;
    (async () => {
      try {
        const m = await getMessage(messageId);
        setSelected(m);
      } catch {
        /* the message may have expired */
      }
    })();
  }, [route.page, route.messageId, auth]);

  const scheduleBootstrapRefresh = useCallback(() => {
    if (refreshTimer.current) window.clearTimeout(refreshTimer.current);
    refreshTimer.current = window.setTimeout(() => {
      void refreshBootstrap(true);
    }, 250);
  }, [refreshBootstrap]);

  useEffect(() => {
    if (auth !== "ready") return;
    const controller = new AbortController();
    void readAdminStream(
      controller.signal,
      (ev: StreamEvent) => {
        if (ev.event === "hello") {
          setConnected(true);
          return;
        }
        if (ev.event === "message" && ev.message) {
          const incoming = ev.message;
          if (route.view === "scheduled") {
            setMessages((prev) => prev.filter((m) => m.id !== incoming.id));
            scheduleBootstrapRefresh();
            return;
          }
          setMessages((prev) => {
            if (prev.some((m) => m.id === incoming.id)) return prev;
            if (route.topic && incoming.topic !== route.topic) return prev;
            if (route.view === "unread" && incoming.read) return prev;
            if (route.view === "pinned" && !incoming.pinned) return prev;
            if (route.view === "scheduled" && !incoming.scheduled) return prev;
            if (debouncedSearch) {
              const hay = `${incoming.title || ""} ${incoming.message || ""} ${incoming.topic}`.toLowerCase();
              if (!hay.includes(debouncedSearch.toLowerCase())) return prev;
            }
            return [incoming, ...prev];
          });
          scheduleBootstrapRefresh();
          return;
        }
        if (ev.event === "message_update" && ev.message) {
          const updated = ev.message;
          setMessages((prev) => prev.map((m) => (m.id === updated.id ? updated : m)));
          setSelected((prev) => (prev?.id === updated.id ? updated : prev));
          scheduleBootstrapRefresh();
          return;
        }
        if (ev.event === "message_delete" && ev.id) {
          setMessages((prev) => prev.filter((m) => m.id !== ev.id));
          setSelected((prev) => (prev?.id === ev.id ? null : prev));
          scheduleBootstrapRefresh();
          return;
        }
        if (ev.event === "message_clear") {
          if (!ev.topic) {
            setMessages((prev) => prev.map((m) => ({ ...m, read: true })));
          } else {
            void loadMessages(true);
          }
          scheduleBootstrapRefresh();
          return;
        }
        if (ev.event === "topic_update") {
          scheduleBootstrapRefresh();
          if (!ev.topic_data && route.topic === ev.topic) {
            navigate("#/inbox");
            setSelected(null);
          }
          return;
        }
      },
      (state) => setConnected(state === "open"),
    );
    return () => {
      controller.abort();
      setConnected(false);
    };
  }, [auth, route.view, route.topic, debouncedSearch, scheduleBootstrapRefresh, loadMessages, navigate]);

  useEffect(() => {
    if (!selected || selected.read || selected.scheduled) return;
    const timer = window.setTimeout(async () => {
      try {
        const updated = await patchMessage(selected.id, { read: true });
        setMessages((prev) => prev.map((m) => (m.id === updated.id ? updated : m)));
        setSelected((prev) => (prev?.id === updated.id ? updated : prev));
        scheduleBootstrapRefresh();
      } catch {
        /* ignore */
      }
    }, 550);
    return () => window.clearTimeout(timer);
  }, [selected?.id, selected?.read, selected?.scheduled, scheduleBootstrapRefresh]);

  useEffect(() => {
    setSelectMode(false);
    setSelectedIds(new Set());
  }, [route.view, route.topic, route.page, debouncedSearch]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.isComposing) return;
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT" || target.isContentEditable)) return;
      if (composerOpen || topicModalOpen) return;
      if (e.key === "c" || e.key === "C") {
        e.preventDefault();
        setComposerOpen(true);
        return;
      }
      if (e.key === "/") {
        e.preventDefault();
        searchRef.current?.focus();
        return;
      }
      if (e.key === "Escape") {
        if (selectMode) exitSelect();
        else setSelected(null);
        return;
      }
      if (e.key === "j" || e.key === "k") {
        if (messages.length === 0) return;
        e.preventDefault();
        const idx = selected ? messages.findIndex((m) => m.id === selected.id) : -1;
        const next = e.key === "j" ? Math.min(idx + 1, messages.length - 1) : Math.max(idx - 1, 0);
        setSelected(messages[next]);
        return;
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [messages, selected, composerOpen, topicModalOpen, selectMode]);

  const selectMessage = (m: AdminMessage) => {
    setSelected(m);
    setSidebarOpen(false);
  };

  const handlePatch = async (id: string, patch: { read?: boolean; pinned?: boolean }) => {
    try {
      const updated = await patchMessage(id, patch);
      setMessages((prev) => prev.map((m) => (m.id === id ? updated : m)));
      setSelected((prev) => (prev?.id === id ? updated : prev));
      scheduleBootstrapRefresh();
    } catch (err) {
      notify(err instanceof Error ? err.message : "操作失败", "error");
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await deleteMessage(id);
      setMessages((prev) => prev.filter((m) => m.id !== id));
      setSelected((prev) => (prev?.id === id ? null : prev));
      scheduleBootstrapRefresh();
    } catch (err) {
      notify(err instanceof Error ? err.message : "删除失败", "error");
    }
  };

  const handleMarkAll = async () => {
    try {
      await readAll(route.view === "topic" ? route.topic : undefined);
      setMessages((prev) => prev.map((m) => ({ ...m, read: true })));
      setSelected((prev) => (prev ? { ...prev, read: true } : prev));
      notify("已全部标为已读", "success");
      scheduleBootstrapRefresh();
    } catch (err) {
      notify(err instanceof Error ? err.message : "操作失败", "error");
    }
  };

  const go = (hash: string) => {
    navigate(hash);
    setSearch("");
    setSelected(null);
    setSidebarOpen(false);
  };

  const openTopic = (topic: string) => {
    navigate(`#/topic/${encodeURIComponent(topic)}`);
    setSearch("");
    setSelected(null);
    setSidebarOpen(false);
  };

  const exitSelect = () => {
    setSelectMode(false);
    setSelectedIds(new Set());
  };

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const selectAllVisible = () => {
    setSelectedIds((prev) => (prev.size === messages.length ? new Set() : new Set(messages.map((m) => m.id))));
  };

  const runBulk = async (action: "read" | "unread" | "pin" | "unpin" | "delete") => {
    const ids = [...selectedIds];
    if (ids.length === 0) return;
    if (action === "delete" && !window.confirm(`删除选中的 ${ids.length} 条消息？此操作不可撤销。`)) return;
    setListError("");
    try {
      const res = await bulkMessages(ids, action);
      if (action === "delete") {
        setMessages((prev) => prev.filter((m) => !selectedIds.has(m.id)));
        setSelected((prev) => (prev && selectedIds.has(prev.id) ? null : prev));
      } else if (action === "read" || action === "unread") {
        setMessages((prev) => prev.map((m) => (selectedIds.has(m.id) ? { ...m, read: action === "read" } : m)));
      } else {
        setMessages((prev) => prev.map((m) => (selectedIds.has(m.id) ? { ...m, pinned: action === "pin" } : m)));
      }
      const labels = { read: "已标为已读", unread: "已标为未读", pin: "已固定", unpin: "已取消固定", delete: "已删除" } as const;
      notify(`${labels[action]} ${res.affected} 条`, "success");
      exitSelect();
      scheduleBootstrapRefresh();
    } catch (err) {
      notify(err instanceof Error ? err.message : "批量操作失败", "error");
    }
  };

  const openTopicSettings = (topic?: Topic | null) => {
    setTopicModalTopic(topic ?? (route.topic ? data?.topics.find((t) => t.id === route.topic) || null : null));
    setTopicModalOpen(true);
  };

  const viewMeta = useMemo(() => {
    if (debouncedSearch) return { title: "搜索结果", subtitle: `“${debouncedSearch}”`, icon: <Search size={18} /> };
    if (route.view === "unread") return { title: "未读", subtitle: "还没有读过的消息", icon: <CircleDot size={18} /> };
    if (route.view === "pinned") return { title: "已固定", subtitle: "不会被自动清理的消息", icon: <Pin size={18} /> };
    if (route.view === "scheduled") return { title: "定时投递", subtitle: "等待到达投递时间的消息", icon: <CalendarClock size={18} /> };
    if (route.view === "topic" && route.topic) return { title: route.topic, subtitle: "主题消息", icon: <Layers size={18} /> };
    return { title: "收件箱", subtitle: "所有应用汇入的信号", icon: <Inbox size={18} /> };
  }, [debouncedSearch, route.view, route.topic]);

  if (auth === "loading") {
    return (
      <div className="boot-screen">
        <div className="brand-mark"><span /><span /><span /></div>
        <h1>传言</h1>
        <Spinner label="正在连接信号台" />
      </div>
    );
  }

  if (auth === "login") {
    return <LoginScreen status={status} error={authError} onLogin={async (token) => {
      try {
        await login(token);
        setToken(token);
        const res = await bootstrap();
        setData(res);
        setAuthError("");
        setAuth("ready");
      } catch (err) {
        throw err;
      }
    }} onLocal={() => {
      setAuth("ready");
      void refreshBootstrap(false);
    }} />;
  }

  if (!data) {
    return (
      <div className="boot-screen">
        <Spinner label="加载实例信息" />
      </div>
    );
  }

  const page = route.page;
  return (
    <div className={`app-shell ${selected ? "has-detail" : ""}`}>
      <aside className={`sidebar ${sidebarOpen ? "open" : ""}`}>
        <div className="sidebar-brand" onClick={() => go("#/inbox")}>
          <div className="brand-mark"><span /><span /><span /></div>
          <div>
            <strong>传言</strong>
            <span>chuanyan</span>
          </div>
          <button className="mobile-close" onClick={() => setSidebarOpen(false)} aria-label="关闭菜单"><X size={18} /></button>
        </div>
        <button className="compose-button" onClick={() => { setComposerOpen(true); setSidebarOpen(false); }}>
          <Plus size={17} /> 新消息 <kbd>C</kbd>
        </button>
        <nav className="sidebar-nav">
          <button className={page === "inbox" && route.view === "all" && !debouncedSearch ? "active" : ""} onClick={() => go("#/inbox")}>
            <Inbox size={17} /> 收件箱 {data.stats.unread > 0 && <span className="nav-count">{data.stats.unread}</span>}
          </button>
          <button className={route.view === "unread" ? "active" : ""} onClick={() => go("#/unread")}>
            <CircleDot size={17} /> 未读 {data.stats.unread > 0 && <span className="nav-count">{data.stats.unread}</span>}
          </button>
          <button className={route.view === "pinned" ? "active" : ""} onClick={() => go("#/pinned")}>
            <Pin size={17} /> 已固定 {data.stats.pinned > 0 && <span className="nav-count">{data.stats.pinned}</span>}
          </button>
          <button className={route.view === "scheduled" ? "active" : ""} onClick={() => go("#/scheduled")}>
            <CalendarClock size={17} /> 定时 {data.stats.scheduled > 0 && <span className="nav-count">{data.stats.scheduled}</span>}
          </button>
          <button className={page === "bridge" ? "active" : ""} onClick={() => go("#/bridge")}>
            <Network size={17} /> 桥接网络 {data.stats.sources > 0 && <span className="nav-count subtle">{data.stats.sources}</span>}
          </button>
        </nav>
        <div className="sidebar-section">
          <div className="sidebar-section-head">
            <span>主题</span>
            <IconButton label="新建主题" onClick={() => openTopicSettings(null)}><Plus size={15} /></IconButton>
          </div>
          <div className="topic-nav">
            {data.topics.length === 0 && <div className="sidebar-empty">发布第一条消息后，主题会出现在这里。</div>}
            {data.topics.map((t) => (
              <button
                key={t.id}
                className={route.view === "topic" && route.topic === t.id ? "active" : ""}
                onClick={() => openTopic(t.id)}
                title={t.description || t.id}
              >
                <span className="topic-dot" style={{ background: t.color || topicColor(t.id) }} />
                <span className="topic-name">{t.id}</span>
                {t.unread_count > 0 && <span className="nav-count">{t.unread_count}</span>}
              </button>
            ))}
          </div>
        </div>
        <div className="sidebar-bottom">
          <button className={page === "settings" ? "active" : ""} onClick={() => go("#/settings")}>
            <Settings size={17} /> 设置
          </button>
          <button onClick={() => setTheme(theme === "dark" ? "light" : "dark")}>
            {theme === "dark" ? <Sun size={17} /> : <Moon size={17} />} {theme === "dark" ? "浅色模式" : "深色模式"}
          </button>
          <div className="connection-state">
            <span className={`connection-dot ${connected ? "online" : "offline"}`} />
            {connected ? <Wifi size={13} /> : <WifiOff size={13} />}
            <span>{connected ? "实时连接" : "正在重连"}</span>
          </div>
        </div>
      </aside>
      {sidebarOpen && <div className="sidebar-scrim" onClick={() => setSidebarOpen(false)} />}

      {page === "bridge" ? (
        <BridgePage notify={notify} baseUrl={data.instance.base_url} onOpenTopic={openTopic} />
      ) : page === "settings" ? (
        <SettingsPage data={data} notify={notify} onRefresh={() => void refreshBootstrap(false)} theme={theme} onTheme={setTheme} />
      ) : (
        <main className="workspace">
          <section className="list-column">
            <header className="list-head">
              <div className="list-head-top">
                <button className="menu-button" onClick={() => setSidebarOpen(true)} aria-label="打开菜单"><Menu size={19} /></button>
                <div className="list-title">
                  <span className="list-icon">{viewMeta.icon}</span>
                  <div>
                    <h1>{viewMeta.title}</h1>
                    <p>{viewMeta.subtitle}</p>
                  </div>
                </div>
                <div className="list-head-actions">
                  {route.view === "topic" && (
                    <IconButton label="主题设置" onClick={() => openTopicSettings()}>
                      <Settings size={16} />
                    </IconButton>
                  )}
                  <IconButton
                    label={selectMode ? "退出批量选择" : "批量选择"}
                    className={selectMode ? "is-active" : ""}
                    onClick={() => (selectMode ? exitSelect() : setSelectMode(true))}
                  >
                    <ListChecks size={16} />
                  </IconButton>
                  <IconButton label="标记全部已读" onClick={() => void handleMarkAll()}>
                    <CheckCheck size={16} />
                  </IconButton>
                  <IconButton label="刷新" onClick={() => void loadMessages(true)}>
                    <RefreshCw size={16} className={listLoading ? "spin" : ""} />
                  </IconButton>
                </div>
              </div>
              <div className="search-box">
                <Search size={16} />
                <input
                  ref={searchRef}
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder="搜索标题、正文、主题…"
                  aria-label="搜索消息"
                />
                {search && <button onClick={() => setSearch("")} aria-label="清除搜索"><X size={14} /></button>}
                {!search && <kbd className="search-kbd">/</kbd>}
              </div>
              <div className="list-summary">
                <span>{messages.length} 条消息</span>
                {debouncedSearch && <Badge tone="info">搜索中</Badge>}
                {listError && <span className="error-text">{listError}</span>}
              </div>
              {selectMode && (
                <div className="bulk-bar">
                  <span className="bulk-count">{selectedIds.size} / {messages.length} 已选</span>
                  <div className="bulk-actions">
                    <button type="button" onClick={selectAllVisible}>
                      {selectedIds.size > 0 && selectedIds.size === messages.length ? "取消全选" : "全选"}
                    </button>
                    <button type="button" disabled={selectedIds.size === 0} onClick={() => void runBulk("read")}>
                      <CheckCheck size={13} /> 已读
                    </button>
                    <button type="button" disabled={selectedIds.size === 0} onClick={() => void runBulk("unread")}>
                      <Mail size={13} /> 未读
                    </button>
                    <button type="button" disabled={selectedIds.size === 0} onClick={() => void runBulk("pin")}>
                      <Pin size={13} /> 固定
                    </button>
                    <button type="button" disabled={selectedIds.size === 0} onClick={() => void runBulk("unpin")}>
                      <PinOff size={13} /> 取消固定
                    </button>
                    <button type="button" className="danger" disabled={selectedIds.size === 0} onClick={() => void runBulk("delete")}>
                      <Trash2 size={13} /> 删除
                    </button>
                  </div>
                  <button type="button" className="bulk-done" onClick={exitSelect}>完成</button>
                </div>
              )}
            </header>
            <MessageList
              messages={messages}
              selectedId={selected?.id || null}
              selectable={selectMode}
              selectedIds={selectedIds}
              loading={listLoading}
              hasMore={hasMore}
              onSelect={selectMode ? (m) => toggleSelect(m.id) : selectMessage}
              onLoadMore={() => void loadMessages(false, nextBefore)}
              totalHint={hasMore ? "仅显示最近 80 条，可继续加载" : undefined}
            />
          </section>
          <section className={`detail-column ${selected ? "open" : ""}`}>
            <MessageDetail
              message={selected}
              onPatch={handlePatch}
              onDelete={handleDelete}
              onClose={() => setSelected(null)}
              onNotify={notify}
              onOpenTopic={openTopic}
            />
          </section>
        </main>
      )}

      <Composer
        open={composerOpen}
        topics={data.topics}
        defaultTopic={route.view === "topic" ? route.topic : ""}
        onClose={() => setComposerOpen(false)}
        onSent={() => {
          void loadMessages(true);
          scheduleBootstrapRefresh();
        }}
        onNotify={notify}
      />
      <TopicModal
        open={topicModalOpen}
        topic={topicModalTopic}
        globalRetention={data.settings.default_retention_seconds}
        onClose={() => setTopicModalOpen(false)}
        onSaved={(t) => {
          void refreshBootstrap(false);
          if (!topicModalTopic) openTopic(t.id);
        }}
        onDeleted={() => {
          void refreshBootstrap(false);
          void loadMessages(true);
          if (route.view === "topic") navigate("#/inbox");
          setSelected(null);
        }}
        onNotify={notify}
      />
      <button className="mobile-compose" onClick={() => setComposerOpen(true)} aria-label="发布新消息"><Plus size={22} /></button>
      <Toast toast={toast} onClose={() => setToast(null)} />
    </div>
  );
}

function LoginScreen({
  status,
  error,
  onLogin,
  onLocal,
}: {
  status: AuthStatus | null;
  error: string;
  onLogin: (token: string) => Promise<void>;
  onLocal: () => void;
}) {
  const [token, setTokenValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState("");
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!token.trim()) {
      setFormError("请输入令牌");
      return;
    }
    setBusy(true);
    setFormError("");
    try {
      await onLogin(token.trim());
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "登录失败");
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="login-page">
      <div className="login-art">
        <div className="login-orbit orbit-one" />
        <div className="login-orbit orbit-two" />
        <div className="login-orbit orbit-three" />
        <div className="login-brand">
          <div className="brand-mark large"><span /><span /><span /></div>
          <h1>传言</h1>
          <p>让每个应用都有一句话可说。</p>
        </div>
        <div className="login-signals">
          <span>feixi · 构建告警</span>
          <span>chaxin · Release</span>
          <span>qbhive · 下载完成</span>
          <span>chuanyan · 桥接网络</span>
        </div>
      </div>
      <div className="login-panel">
        <div className="login-card">
          <div className="eyebrow"><Sparkles size={14} /> PERSONAL SIGNAL HUB</div>
          <h2>进入你的信号台</h2>
          <p>这是单用户实例。使用 <code>data/token</code> 中的管理令牌进入，或直接使用本机匿名访问。</p>
          <form onSubmit={submit}>
            <label className="field">
              <span className="field-label">管理令牌</span>
              <input
                type="password"
                value={token}
                onChange={(e) => setTokenValue(e.target.value)}
                placeholder="tk_…"
                autoFocus
                autoComplete="current-password"
              />
            </label>
            {(formError || error) && <div className="form-error">{formError || error}</div>}
            <Button variant="primary" size="lg" className="login-submit" disabled={busy} type="submit">
              {busy ? "验证中…" : "进入传言"}
            </Button>
          </form>
          {status?.local_anonymous && (
            <button className="local-entry" onClick={onLocal}>
              当前是本机访问，直接进入 <span>→</span>
            </button>
          )}
          <div className="login-hint">
            <span>令牌文件</span>
            <code>data/token</code>
          </div>
          <div className="login-footer">
            <span>v{status?.version || "0.1.0"}</span>
            <span>ntfy-compatible edge</span>
          </div>
        </div>
      </div>
    </div>
  );
}
