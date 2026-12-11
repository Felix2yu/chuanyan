import React, { useEffect, useState } from "react";
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  Boxes,
  CheckCircle2,
  ChevronRight,
  Clock3,
  Code2,
  GitBranch,
  Inbox,
  Pencil,
  Play,
  Plug,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  Search,
  Send,
  ShieldCheck,
  Trash2,
  Webhook,
  XCircle,
} from "lucide-react";
import type { BridgeOverview, Delivery, DiscoveredApp, Route, Source } from "./types";
import {
  bridgeOverview,
  createRoute,
  createSource,
  deleteRoute,
  deleteSource,
  discoverApps,
  registerApp,
  retryDelivery,
  updateRoute,
  updateSource,
} from "./api";
import { relativeTime } from "./format";
import { Badge, Button, CopyButton, EmptyState, Field, IconButton, Modal, Select, Spinner, Toggle } from "./components";

type Tab = "apps" | "routes" | "deliveries" | "discover";

export function BridgePage({
  notify,
  baseUrl,
  onOpenTopic,
}: {
  notify: (message: string, tone?: "info" | "success" | "error") => void;
  baseUrl: string;
  onOpenTopic: (topic: string) => void;
}) {
  const [data, setData] = useState<BridgeOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [tab, setTab] = useState<Tab>("apps");
  const [sourceModal, setSourceModal] = useState(false);
  const [routeModal, setRouteModal] = useState<Route | null>(null);
  const [connect, setConnect] = useState<Source | null>(null);
  const [discover, setDiscover] = useState<DiscoveredApp[] | null>(null);
  const [discoverLoading, setDiscoverLoading] = useState(false);
  const [discoverRoot, setDiscoverRoot] = useState("");

  const load = async (quiet = false) => {
    if (!quiet) setLoading(true);
    try {
      const res = await bridgeOverview();
      setData(res);
    } catch (err) {
      if (!quiet) notify(err instanceof Error ? err.message : "桥接数据加载失败", "error");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => void load(true), 12000);
    return () => window.clearInterval(timer);
  }, []);

  const refresh = () => void load();

  const openDiscover = async () => {
    setTab("discover");
    if (discover) return;
    setDiscoverLoading(true);
    try {
      const res = await discoverApps();
      setDiscover(res.apps);
      setDiscoverRoot(res.root);
    } catch (err) {
      notify(err instanceof Error ? err.message : "无法扫描应用目录", "error");
    } finally {
      setDiscoverLoading(false);
    }
  };

  const stats = data?.stats;
  return (
    <div className="page bridge-page">
      <header className="page-head">
        <div>
          <div className="eyebrow"><Activity size={14} /> MESSAGE BRIDGE</div>
          <h1>桥接网络</h1>
          <p>每个应用一个主题，一条路由就是一次跨应用投递。应用继续用 Apprise 发送，传言负责收件、留存和转发。</p>
        </div>
        <div className="page-head-actions">
          <Button variant="secondary" onClick={refresh} disabled={loading}>
            <RefreshCw size={15} className={loading ? "spin" : ""} /> 刷新
          </Button>
          <Button variant="primary" onClick={() => setSourceModal(true)}>
            <Plus size={15} /> 接入应用
          </Button>
        </div>
      </header>

      <div className="bridge-stats">
        <MiniStat icon={<Boxes size={18} />} label="已接入应用" value={stats?.sources ?? 0} tone="accent" />
        <MiniStat icon={<GitBranch size={18} />} label="路由" value={stats?.routes ?? 0} />
        <MiniStat icon={<Activity size={18} />} label="待投递" value={stats?.pending_deliveries ?? 0} tone={stats?.pending_deliveries ? "warning" : "default"} />
        <MiniStat icon={<AlertTriangle size={18} />} label="失败投递" value={stats?.failed_deliveries ?? 0} tone={stats?.failed_deliveries ? "danger" : "default"} />
      </div>

      <div className="bridge-tabs" role="tablist">
        <button className={tab === "apps" ? "active" : ""} onClick={() => setTab("apps")}>应用 <span>{data?.sources.length ?? 0}</span></button>
        <button className={tab === "routes" ? "active" : ""} onClick={() => setTab("routes")}>路由 <span>{data?.routes.length ?? 0}</span></button>
        <button className={tab === "deliveries" ? "active" : ""} onClick={() => setTab("deliveries")}>投递日志 <span>{data?.deliveries.length ?? 0}</span></button>
        <button className={tab === "discover" ? "active" : ""} onClick={() => void openDiscover()}>发现本机应用</button>
      </div>

      {loading && !data ? (
        <div className="page-loading"><Spinner label="加载桥接网络" /></div>
      ) : tab === "apps" ? (
        <AppsTab data={data} onConnect={setConnect} onRefresh={refresh} notify={notify} onAdd={() => setSourceModal(true)} onOpenTopic={onOpenTopic} />
      ) : tab === "routes" ? (
        <RoutesTab routes={data?.routes || []} onEdit={setRouteModal} onRefresh={refresh} notify={notify} onAdd={() => setRouteModal({} as Route)} />
      ) : tab === "deliveries" ? (
        <DeliveriesTab deliveries={data?.deliveries || []} notify={notify} onRefresh={refresh} />
      ) : (
        <DiscoverTab
          apps={discover}
          loading={discoverLoading}
          root={discoverRoot}
          notify={notify}
          onRegistered={() => {
            setDiscover(null);
            void openDiscover();
            refresh();
          }}
        />
      )}

      <CreateSourceModal
        open={sourceModal}
        onClose={() => setSourceModal(false)}
        notify={notify}
        onCreated={(src) => {
          setSourceModal(false);
          setConnect(src);
          refresh();
        }}
      />
      <RouteModal
        open={!!routeModal}
        route={routeModal}
        onClose={() => setRouteModal(null)}
        notify={notify}
        onSaved={() => {
          setRouteModal(null);
          refresh();
        }}
      />
      <ConnectModal source={connect} baseUrl={baseUrl} onClose={() => setConnect(null)} notify={notify} />
    </div>
  );
}

function MiniStat({ icon, label, value, tone = "default" }: { icon: React.ReactNode; label: string; value: number; tone?: string }) {
  return (
    <div className={`mini-stat tone-${tone}`}>
      <div className="mini-stat-icon">{icon}</div>
      <div>
        <strong>{value}</strong>
        <span>{label}</span>
      </div>
    </div>
  );
}

function AppsTab({
  data,
  onConnect,
  onRefresh,
  notify,
  onAdd,
  onOpenTopic,
}: {
  data: BridgeOverview | null;
  onConnect: (source: Source) => void;
  onRefresh: () => void;
  notify: (message: string, tone?: "info" | "success" | "error") => void;
  onAdd: () => void;
  onOpenTopic: (topic: string) => void;
}) {
  const [search, setSearch] = useState("");
  const sources = (data?.sources || []).filter((s) => !search || `${s.name} ${s.id} ${s.default_topic}`.toLowerCase().includes(search.toLowerCase()));
  return (
    <div className="tab-panel">
      <div className="panel-toolbar">
        <div className="search-box small">
          <Search size={15} />
          <input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="搜索应用或主题" />
        </div>
        <Button variant="secondary" size="sm" onClick={onAdd}><Plus size={14} /> 新应用</Button>
      </div>
      {sources.length === 0 ? (
        <EmptyState
          icon={<Plug size={24} />}
          title="还没有接入应用"
          description="为应用创建一个 source，它会得到独立令牌和默认主题。也可以先去「发现本机应用」看看 ~/Git 里有哪些项目已经在用 Apprise 或 ntfy。"
          action={<Button variant="primary" onClick={onAdd}><Plus size={15} /> 接入第一个应用</Button>}
        />
      ) : (
        <div className="source-grid">
          {sources.map((src) => (
            <div className="source-card" key={src.id}>
              <div className="source-card-head">
                <div className="source-avatar">{src.name.slice(0, 2).toUpperCase()}</div>
                <div className="source-title">
                  <strong>{src.name}</strong>
                  <span>{src.id}</span>
                </div>
                <Badge tone={src.enabled ? "success" : "muted"}>{src.enabled ? "启用" : "停用"}</Badge>
              </div>
              <button type="button" className="source-topic" onClick={() => onOpenTopic(src.default_topic)} title="在收件箱查看该主题">
                <Radio size={13} /> <code>{src.default_topic}</code> <ChevronRight size={12} />
              </button>
              <div className="source-meta">
                <span><Inbox size={13} /> {src.message_count} 条</span>
                <span><Clock3 size={13} /> {src.last_seen_at ? relativeTime(src.last_seen_at) : "尚未活动"}</span>
              </div>
              <div className="source-token">
                <code>{src.token ? `${src.token.slice(0, 10)}…${src.token.slice(-4)}` : "—"}</code>
                {src.token && <CopyButton text={src.token} label="令牌" onCopied={(ok) => notify(ok ? "令牌已复制" : "复制失败", ok ? "success" : "error")} />}
              </div>
              <div className="source-actions">
                <Button variant="soft" size="sm" onClick={() => onConnect(src)}><Code2 size={14} /> 接入方式</Button>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={async () => {
                    try {
                      await updateSource(src.id, { enabled: !src.enabled });
                      notify(src.enabled ? "应用已停用" : "应用已启用", "success");
                      onRefresh();
                    } catch (err) {
                      notify(err instanceof Error ? err.message : "操作失败", "error");
                    }
                  }}
                >
                  {src.enabled ? "停用" : "启用"}
                </Button>
                <IconButton
                  label="轮换令牌"
                  onClick={async () => {
                    if (!window.confirm(`轮换 ${src.name} 的令牌？旧令牌会立即失效。`)) return;
                    try {
                      await updateSource(src.id, { rotate_token: true });
                      notify("令牌已轮换", "success");
                      onRefresh();
                    } catch (err) {
                      notify(err instanceof Error ? err.message : "轮换失败", "error");
                    }
                  }}
                >
                  <RotateCcw size={15} />
                </IconButton>
                <IconButton
                  label="删除应用"
                  className="danger-hover"
                  onClick={async () => {
                    if (!window.confirm(`移除应用 ${src.name}？已收到的消息会保留。`)) return;
                    try {
                      await deleteSource(src.id);
                      notify("应用已移除", "success");
                      onRefresh();
                    } catch (err) {
                      notify(err instanceof Error ? err.message : "删除失败", "error");
                    }
                  }}
                >
                  <Trash2 size={15} />
                </IconButton>
              </div>
            </div>
          ))}
        </div>
      )}
      <div className="bridge-explain">
        <div><Send size={17} /><strong>发送</strong><span>应用沿用 Apprise 的 ntfy 通道，改 host 和 token 即可。</span></div>
        <ArrowRight size={16} />
        <div><Inbox size={17} /><strong>收件</strong><span>消息进入应用专属主题，统一保留、搜索和已读管理。</span></div>
        <ArrowRight size={16} />
        <div><GitBranch size={17} /><strong>转发</strong><span>路由按主题、来源、优先级匹配，推送到其他应用或 ntfy。</span></div>
      </div>
    </div>
  );
}

function RoutesTab({
  routes,
  onEdit,
  onRefresh,
  notify,
  onAdd,
}: {
  routes: Route[];
  onEdit: (route: Route) => void;
  onRefresh: () => void;
  notify: (message: string, tone?: "info" | "success" | "error") => void;
  onAdd: () => void;
}) {
  return (
    <div className="tab-panel">
      <div className="panel-toolbar">
        <div className="muted">路由只对之后到达的消息生效；失败会自动退避重试。</div>
        <Button variant="primary" size="sm" onClick={onAdd}><Plus size={14} /> 新建路由</Button>
      </div>
      {routes.length === 0 ? (
        <EmptyState
          icon={<GitBranch size={24} />}
          title="还没有路由"
          description="例如：把 app-feixi 的告警转发到 app-zhongmiao，或把来源为 demo 的高优先级消息 POST 到另一个应用的 webhook。"
          action={<Button variant="primary" onClick={onAdd}><Plus size={15} /> 创建路由</Button>}
        />
      ) : (
        <div className="route-list">
          {routes.map((route) => (
            <div className="route-row" key={route.id}>
              <div className="route-icon"><GitBranch size={17} /></div>
              <div className="route-main">
                <div className="route-title"><strong>{route.name}</strong><Badge tone={route.enabled ? "success" : "muted"}>{route.enabled ? "运行中" : "已停用"}</Badge></div>
                <div className="route-desc">
                  <span>来源 <code>{route.match_source || "任意"}</code></span>
                  <ChevronRight size={12} />
                  <span>主题 <code>{route.match_topic || "*"}</code></span>
                  <ChevronRight size={12} />
                  <span>{route.target_type === "webhook" ? <Webhook size={13} /> : <Radio size={13} />} <code>{route.target_url}</code></span>
                </div>
              </div>
              <div className="route-extra">
                {route.min_priority > 0 && <Badge tone="warning">≥ P{route.min_priority}</Badge>}
                {route.secret && <Badge tone="info"><ShieldCheck size={11} /> 签名</Badge>}
              </div>
              <Toggle
                checked={route.enabled}
                label="启用路由"
                onChange={async (next) => {
                  try {
                    await updateRoute(route.id, { ...route, enabled: next });
                    notify(next ? "路由已启用" : "路由已停用", "success");
                    onRefresh();
                  } catch (err) {
                    notify(err instanceof Error ? err.message : "操作失败", "error");
                  }
                }}
              />
              <IconButton label="编辑路由" onClick={() => onEdit(route)}><Pencil size={15} /></IconButton>
              <IconButton
                label="删除路由"
                className="danger-hover"
                onClick={async () => {
                  if (!window.confirm(`删除路由 ${route.name}？`)) return;
                  try {
                    await deleteRoute(route.id);
                    notify("路由已删除", "success");
                    onRefresh();
                  } catch (err) {
                    notify(err instanceof Error ? err.message : "删除失败", "error");
                  }
                }}
              >
                <Trash2 size={15} />
              </IconButton>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function DeliveriesTab({
  deliveries,
  notify,
  onRefresh,
}: {
  deliveries: Delivery[];
  notify: (message: string, tone?: "info" | "success" | "error") => void;
  onRefresh: () => void;
}) {
  return (
    <div className="tab-panel">
      <div className="delivery-list">
        {deliveries.length === 0 ? (
          <EmptyState icon={<Activity size={24} />} title="还没有投递记录" description="路由命中后，每次出站投递都会记录在这里。" />
        ) : (
          deliveries.map((d) => (
            <div className={`delivery-row delivery-${d.status}`} key={d.id}>
              <div className="delivery-status">
                {d.status === "sent" ? <CheckCircle2 size={17} /> : d.status === "failed" ? <XCircle size={17} /> : <Clock3 size={17} />}
              </div>
              <div className="delivery-main">
                <div><strong>{d.route_name || d.route_id}</strong><span className="delivery-topic">{d.topic || "主题已删除"}</span></div>
                <span className="delivery-sub">
                  #{d.id} · 消息 {d.message_id} · 尝试 {d.attempts} 次
                  {d.response_code ? ` · HTTP ${d.response_code}` : ""}
                  {d.last_error ? ` · ${d.last_error}` : ""}
                </span>
              </div>
              <span className="delivery-time">{relativeTime(d.updated_at)}</span>
              {(d.status === "failed" || d.status === "pending") && (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={async () => {
                    try {
                      await retryDelivery(d.id);
                      notify("已重新排队", "success");
                      onRefresh();
                    } catch (err) {
                      notify(err instanceof Error ? err.message : "重试失败", "error");
                    }
                  }}
                >
                  <Play size={13} /> 重试
                </Button>
              )}
            </div>
          ))
        )}
      </div>
    </div>
  );
}

function DiscoverTab({
  apps,
  loading,
  root,
  notify,
  onRegistered,
}: {
  apps: DiscoveredApp[] | null;
  loading: boolean;
  root: string;
  notify: (message: string, tone?: "info" | "success" | "error") => void;
  onRegistered: () => void;
}) {
  const [busy, setBusy] = useState<string | null>(null);
  return (
    <div className="tab-panel">
      <div className="discover-head">
        <div>
          <h3>本机应用扫描</h3>
          <p>只读取指定目录下的 README、go.mod、compose、配置文件等元数据，不修改任何项目。当前根目录：<code>{root || "未配置"}</code></p>
        </div>
      </div>
      {loading ? (
        <div className="page-loading"><Spinner label="扫描中" /></div>
      ) : !apps ? (
        <EmptyState icon={<Search size={24} />} title="尚未扫描" description="点击上方“发现本机应用”开始扫描。" />
      ) : apps.length === 0 ? (
        <EmptyState icon={<Search size={24} />} title="没有发现带通知配置的应用" description="请确认 CHUANYAN_APPS_ROOT 指向你的开发目录。" />
      ) : (
        <div className="discover-list">
          {apps.map((app) => (
            <div className="discover-row" key={app.id}>
              <div className="discover-icon"><Boxes size={17} /></div>
              <div className="discover-main">
                <strong>{app.name}</strong>
                <span>{app.path}</span>
                <div className="signal-row">{app.signals.map((s) => <Badge key={s} tone="info">{s}</Badge>)}</div>
              </div>
              <div className="discover-tail">
                <code className="discover-topic">{app.suggested_topic}</code>
                {app.registered ? (
                  <Badge tone="success"><CheckCircle2 size={11} /> 已接入</Badge>
                ) : (
                  <Button
                    variant="soft"
                    size="sm"
                    disabled={busy === app.id}
                    onClick={async () => {
                      setBusy(app.id);
                      try {
                        await registerApp({ id: app.id, name: app.name, path: app.path, default_topic: app.suggested_topic });
                        notify(`${app.name} 已接入`, "success");
                        onRegistered();
                      } catch (err) {
                        notify(err instanceof Error ? err.message : "接入失败", "error");
                      } finally {
                        setBusy(null);
                      }
                    }}
                  >
                    {busy === app.id ? "接入中…" : "接入"}
                  </Button>
                )}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function CreateSourceModal({
  open,
  onClose,
  notify,
  onCreated,
}: {
  open: boolean;
  onClose: () => void;
  notify: (message: string, tone?: "info" | "success" | "error") => void;
  onCreated: (source: Source) => void;
}) {
  const [name, setName] = useState("");
  const [id, setId] = useState("");
  const [description, setDescription] = useState("");
  const [topic, setTopic] = useState("");
  const [touchedId, setTouchedId] = useState(false);
  const [touchedTopic, setTouchedTopic] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  React.useEffect(() => {
    if (open) {
      setName("");
      setId("");
      setDescription("");
      setTopic("");
      setTouchedId(false);
      setTouchedTopic(false);
      setError("");
    }
  }, [open]);
  const slugify = (value: string) =>
    value
      .toLowerCase()
      .trim()
      .replace(/[^a-z0-9_-]+/g, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 40);
  const changeName = (v: string) => {
    setName(v);
    if (!touchedId) setId(slugify(v));
    if (!touchedTopic) setTopic(slugify(v) ? `app-${slugify(v)}` : "");
  };
  const save = async () => {
    if (!name.trim()) {
      setError("请填写应用名称");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const src = await createSource({ id: id || undefined, name: name.trim(), description, default_topic: topic || undefined });
      notify(`${src.name} 已接入`, "success");
      onCreated(src);
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建失败");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="接入一个新应用"
      subtitle="创建 source 后，应用会得到独立令牌和默认主题。令牌只用于这个应用，不会影响管理权限。"
      footer={
        <>
          <span className="composer-foot-hint">应用仍可继续使用 Apprise 的 ntfy 协议</span>
          <div className="row">
            <Button variant="ghost" onClick={onClose}>取消</Button>
            <Button variant="primary" onClick={() => void save()} disabled={busy}>{busy ? "创建中…" : "创建并查看接入方式"}</Button>
          </div>
        </>
      }
    >
      <div className="stack">
        <Field label="应用名称">
          <input value={name} onChange={(e) => changeName(e.target.value)} placeholder="例如 飞檄 / feixi" autoFocus />
        </Field>
        <div className="composer-grid">
          <Field label="source ID" hint="用于 API 路径和默认主题，小写字母、数字、-、_">
            <input
              value={id}
              onChange={(e) => {
                setTouchedId(true);
                setId(e.target.value.replace(/[^a-z0-9_-]/g, ""));
              }}
              placeholder="feixi"
            />
          </Field>
          <Field label="默认主题" hint="Apprise 发送到这个 topic 时，消息会自动归到这个应用">
            <input
              value={topic}
              onChange={(e) => {
                setTouchedTopic(true);
                setTopic(e.target.value.replace(/[^A-Za-z0-9_-]/g, ""));
              }}
              placeholder="app-feixi"
            />
          </Field>
        </div>
        <Field label="说明">
          <input value={description} onChange={(e) => setDescription(e.target.value)} placeholder="这个应用会发什么消息" />
        </Field>
        {error && <div className="form-error">{error}</div>}
      </div>
    </Modal>
  );
}

function RouteModal({
  open,
  route,
  onClose,
  notify,
  onSaved,
}: {
  open: boolean;
  route: Route | null;
  onClose: () => void;
  notify: (message: string, tone?: "info" | "success" | "error") => void;
  onSaved: () => void;
}) {
  const isNew = !route?.id;
  const [name, setName] = useState("");
  const [matchSource, setMatchSource] = useState("");
  const [matchTopic, setMatchTopic] = useState("*");
  const [minPriority, setMinPriority] = useState("0");
  const [targetType, setTargetType] = useState("webhook");
  const [targetUrl, setTargetUrl] = useState("");
  const [secret, setSecret] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  React.useEffect(() => {
    if (!open) return;
    setName(route?.name || "");
    setMatchSource(route?.match_source || "");
    setMatchTopic(route?.match_topic || "*");
    setMinPriority(String(route?.min_priority || 0));
    setTargetType(route?.target_type || "webhook");
    setTargetUrl(route?.target_url || "");
    setSecret(route?.secret || "");
    setEnabled(route?.enabled ?? true);
    setError("");
  }, [open, route]);
  const save = async () => {
    if (!name.trim()) {
      setError("请填写路由名称");
      return;
    }
    if (!targetUrl.startsWith("http://") && !targetUrl.startsWith("https://")) {
      setError("目标地址必须以 http:// 或 https:// 开头");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const body = {
        name: name.trim(),
        match_source: matchSource.trim(),
        match_topic: matchTopic.trim() || "*",
        min_priority: Number(minPriority) || 0,
        target_type: targetType as "webhook" | "ntfy",
        target_url: targetUrl.trim(),
        secret: secret.trim(),
        enabled,
      };
      if (isNew) await createRoute(body);
      else await updateRoute(route!.id, body);
      notify(isNew ? "路由已创建" : "路由已保存", "success");
      onSaved();
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存失败");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={isNew ? "新建桥接路由" : `编辑路由 · ${route?.name}`}
      subtitle="来源、主题、优先级三个条件同时满足时才会转发。"
      width={640}
      footer={
        <>
          <label className="check-row"><input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> 启用路由</label>
          <div className="row">
            <Button variant="ghost" onClick={onClose}>取消</Button>
            <Button variant="primary" onClick={() => void save()} disabled={busy}>{busy ? "保存中…" : "保存路由"}</Button>
          </div>
        </>
      }
    >
      <div className="stack">
        <Field label="路由名称">
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="例如 飞檄告警 → 中庙" autoFocus />
        </Field>
        <div className="composer-grid">
          <Field label="来源 source" hint="留空表示任意来源">
            <input value={matchSource} onChange={(e) => setMatchSource(e.target.value)} placeholder="feixi" />
          </Field>
          <Field label="主题匹配" hint="支持 * 通配，例如 app-*；留空等同 *">
            <input value={matchTopic} onChange={(e) => setMatchTopic(e.target.value)} placeholder="app-feixi" />
          </Field>
        </div>
        <div className="composer-grid">
          <Field label="最低优先级" hint="0 表示不过滤；4 表示只转发高和紧急">
            <Select value={minPriority} onChange={setMinPriority} ariaLabel="最低优先级">
              <option value="0">不过滤</option>
              <option value="2">低及以上</option>
              <option value="3">普通及以上</option>
              <option value="4">高及以上</option>
              <option value="5">仅紧急</option>
            </Select>
          </Field>
          <Field label="目标类型">
            <Select value={targetType} onChange={setTargetType} ariaLabel="目标类型">
              <option value="webhook">Webhook（JSON + HMAC）</option>
              <option value="ntfy">ntfy 主题（原始文本）</option>
            </Select>
          </Field>
        </div>
        <Field
          label="目标地址"
          hint={targetType === "ntfy" ? "填完整的 ntfy 主题 URL，例如 https://ntfy.sh/another-topic" : "应用接收消息的 HTTP 地址，会收到标准 JSON 事件"}
        >
          <input value={targetUrl} onChange={(e) => setTargetUrl(e.target.value)} placeholder={targetType === "ntfy" ? "https://ntfy.sh/target-topic" : "http://127.0.0.1:9000/hooks/chuanyan"} />
        </Field>
        <Field label="签名密钥 / 目标令牌" hint="Webhook 用它计算 X-Chuanyan-Signature；ntfy 目标以 tk_ 开头时作为 Bearer 令牌">
          <input type="password" value={secret} onChange={(e) => setSecret(e.target.value)} placeholder="可选" />
        </Field>
        <div className="inline-note">
          <ShieldCheck size={14} /> Webhook 请求头包含 X-Chuanyan-Timestamp 与 sha256 HMAC，签名内容为 `timestamp.body`；失败会按 10s 起指数退避，最多 6 次。
        </div>
        {error && <div className="form-error">{error}</div>}
      </div>
    </Modal>
  );
}

function ConnectModal({
  source,
  baseUrl,
  onClose,
  notify,
}: {
  source: Source | null;
  baseUrl: string;
  onClose: () => void;
  notify: (message: string, tone?: "info" | "success" | "error") => void;
}) {
  if (!source) return null;
  let host = baseUrl.replace(/^https?:\/\//, "").replace(/\/$/, "");
  let scheme = "ntfy";
  try {
    const u = new URL(baseUrl);
    host = u.host;
    scheme = u.protocol === "https:" ? "ntfys" : "ntfy";
  } catch {
    /* keep defaults */
  }
  const apprise = `${scheme}://${host}/${source.default_topic}?token=${source.token}&auth=token`;
  const base = baseUrl.replace(/\/$/, "");
  const curl = `curl -d "hello from ${source.id}" -H "X-Title: 来自 ${source.name}" \\\n  -H "X-Tags: bridge,${source.id}" \\\n  ${base}/${source.default_topic}`;
  const inbound = `curl -X POST ${base}/api/v1/bridge/${source.id} \\\n  -H "Authorization: Bearer ${source.token}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"title":"事件","message":"内容","priority":3}'`;
  const pull = `GET ${base}/api/v1/bridge/${source.id}/events?since=0&limit=100`;
  return (
    <Modal open={!!source} onClose={onClose} title={`接入 · ${source.name}`} subtitle="四种方式任选：Apprise、curl、结构化桥接、拉取收件箱。" width={720}>
      <div className="connect-stack">
        <div className="connect-block">
          <div className="connect-label"><span>1</span> Apprise（无需改代码）</div>
          <p>把现有 ntfy URL 的 host 换成传言，加上 token 与 auth 参数即可。</p>
          <div className="code-box"><code>{apprise}</code><CopyButton text={apprise} label="复制" onCopied={(ok) => notify(ok ? "Apprise URL 已复制" : "复制失败", ok ? "success" : "error")} /></div>
        </div>
        <div className="connect-block">
          <div className="connect-label"><span>2</span> curl 兼容发送</div>
          <div className="code-box"><code>{curl}</code><CopyButton text={curl} label="复制" onCopied={(ok) => notify(ok ? "curl 已复制" : "复制失败", ok ? "success" : "error")} /></div>
        </div>
        <div className="connect-block">
          <div className="connect-label"><span>3</span> 结构化桥接入站</div>
          <p>应用主动推送 JSON，支持 title、message、priority、tags、click、delay、retain、pin。</p>
          <div className="code-box"><code>{inbound}</code><CopyButton text={inbound} label="复制" onCopied={(ok) => notify(ok ? "请求已复制" : "复制失败", ok ? "success" : "error")} /></div>
        </div>
        <div className="connect-block">
          <div className="connect-label"><span>4</span> 拉取应用收件箱</div>
          <p>没有公网回调地址的应用可以按游标拉取；返回 messages 与 next_cursor。</p>
          <div className="code-box"><code>{pull}</code><CopyButton text={pull} label="复制" onCopied={(ok) => notify(ok ? "接口已复制" : "复制失败", ok ? "success" : "error")} /></div>
        </div>
        <div className="inline-note">
          <Webhook size={14} /> 令牌只允许发布到 <code>{source.default_topic}</code> 并拉取该主题；管理接口仍需要管理员令牌。
        </div>
      </div>
    </Modal>
  );
}
