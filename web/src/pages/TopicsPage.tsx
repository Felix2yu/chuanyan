import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";

import {
  clearTopic,
  createTopic,
  deleteTopic,
  discoverApps,
  listTopics,
  updateTopic,
  type TopicPatch,
} from "../api/admin";
import type { DiscoveredApp, TopicSummary } from "../api/types";
import { ConfirmDialog, Dialog } from "../components/Dialog";
import { InlineError, Skeleton } from "../components/Feedback";
import { HashIcon, RefreshIcon, SearchIcon, TrashIcon } from "../components/Icons";
import { PageHeader } from "../components/PageHeader";
import { ToastViewport, useToast } from "../components/Toast";
import { notifyWorkspace } from "../hooks/useEventStream";
import { formatDuration, formatNumber, formatRelative } from "../lib/format";

type RetentionMode = "inherit" | "forever" | "duration";

const modeLabels: Record<RetentionMode, string> = {
  inherit: "继承全局",
  forever: "永久保留",
  duration: "自定义时长",
};

type DurationUnit = "minute" | "hour" | "day";

const unitSeconds: Record<DurationUnit, number> = {
  minute: 60,
  hour: 3600,
  day: 86400,
};

/** 把秒数折算成尽量整齐的“数值 + 单位”，便于编辑。 */
function splitDuration(seconds: number): { value: number; unit: DurationUnit } {
  if (seconds > 0 && seconds % 86400 === 0) return { value: seconds / 86400, unit: "day" };
  if (seconds > 0 && seconds % 3600 === 0) return { value: seconds / 3600, unit: "hour" };
  return { value: Math.max(1, Math.round(seconds / 60)), unit: "minute" };
}

function retentionText(topic: TopicSummary): string {
  if (topic.retention_mode === "forever") return "永久保留，不自动清理";
  if (topic.retention_mode === "inherit") {
    return `继承全局 · ${formatDuration(topic.effective_retention_seconds)}`;
  }
  return `${formatDuration(topic.effective_retention_seconds)}后清理`;
}

interface EditorState {
  topic: TopicSummary;
  displayName: string;
  description: string;
  mode: RetentionMode;
  durationValue: number;
  durationUnit: DurationUnit;
}

export function TopicsPage() {
  const { toast, push } = useToast();
  const [topics, setTopics] = useState<TopicSummary[]>([]);
  const [status, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const [error, setError] = useState("");
  const [editor, setEditor] = useState<EditorState | null>(null);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState("");
  const [clearTarget, setClearTarget] = useState<TopicSummary | null>(null);
  const [clearing, setClearing] = useState(false);
  const [discoverOpen, setDiscoverOpen] = useState(false);
  const [discoverData, setDiscoverData] = useState<{ root: string; apps: DiscoveredApp[] } | null>(null);
  const [discoverLoading, setDiscoverLoading] = useState(false);
  const [discoverError, setDiscoverError] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [createForm, setCreateForm] = useState({ name: "", displayName: "", description: "" });
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<TopicSummary | null>(null);
  const [deleting, setDeleting] = useState(false);

  const load = useCallback(async (silent = false) => {
    if (!silent) setStatus((current) => (current === "ready" ? current : "loading"));
    try {
      const data = await listTopics();
      setTopics(data.topics);
      setStatus("ready");
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "读取主题失败");
      setStatus("error");
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const totals = useMemo(
    () => ({
      topics: topics.length,
      messages: topics.reduce((sum, topic) => sum + topic.message_count, 0),
      unread: topics.reduce((sum, topic) => sum + topic.unread_count, 0),
      shortestRetention:
        topics.length === 0
          ? "—"
          : formatDuration(
              Math.min(
                ...topics.map((topic) => topic.effective_retention_seconds || Number.MAX_SAFE_INTEGER),
              ),
            ),
    }),
    [topics],
  );

  const openEditor = (topic: TopicSummary) => {
    const duration = splitDuration(topic.retention_seconds);
    setEditor({
      topic,
      displayName: topic.display_name,
      description: topic.description,
      mode: (topic.retention_mode as RetentionMode) || "inherit",
      durationValue: topic.retention_seconds > 0 ? duration.value : 7,
      durationUnit: topic.retention_seconds > 0 ? duration.unit : "day",
    });
    setFormError("");
  };

  const handleSave = async () => {
    if (!editor) return;
    if (editor.mode === "duration" && (!Number.isFinite(editor.durationValue) || editor.durationValue <= 0)) {
      setFormError("自定义时长必须大于 0");
      return;
    }
    const patch: TopicPatch = {
      display_name: editor.displayName.trim(),
      description: editor.description.trim(),
      retention_mode: editor.mode,
    };
    if (editor.mode === "duration") {
      patch.retention_seconds = Math.round(editor.durationValue * unitSeconds[editor.durationUnit]);
    } else if (editor.mode === "forever") {
      patch.retention_seconds = 0;
    }
    setSaving(true);
    setFormError("");
    try {
      const updated = await updateTopic(editor.topic.name, patch);
      setTopics((current) => current.map((item) => (item.name === updated.name ? updated : item)));
      setEditor(null);
      push("主题配置已保存", "success");
      notifyWorkspace();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "保存主题失败");
    } finally {
      setSaving(false);
    }
  };

  const handleCreate = async () => {
    const name = createForm.name.trim();
    if (!name) {
      setCreateError("主题名不能为空");
      return;
    }
    setCreating(true);
    setCreateError("");
    try {
      await createTopic({
        name,
        display_name: createForm.displayName.trim(),
        description: createForm.description.trim(),
      });
      setCreateOpen(false);
      setCreateForm({ name: "", displayName: "", description: "" });
      await load(true);
      notifyWorkspace();
      push(`主题 #${name} 已创建`, "success");
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : "创建主题失败");
    } finally {
      setCreating(false);
    }
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const result = await deleteTopic(deleteTarget.name);
      push(`主题 #${deleteTarget.name} 已删除，清理 ${formatNumber(result.messages)} 条消息`, "success");
      setDeleteTarget(null);
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : "删除主题失败", "danger");
    } finally {
      setDeleting(false);
    }
  };

  const handleClear = async () => {
    if (!clearTarget) return;
    setClearing(true);
    try {
      const result = await clearTopic(clearTarget.name);
      push(`已清空 ${formatNumber(result.cleared)} 条消息`, "success");
      setClearTarget(null);
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : "清空主题失败", "danger");
    } finally {
      setClearing(false);
    }
  };

  const runDiscover = useCallback(async () => {
    setDiscoverLoading(true);
    setDiscoverError("");
    try {
      const data = await discoverApps();
      setDiscoverData(data);
    } catch (err) {
      setDiscoverError(err instanceof Error ? err.message : "扫描本机应用失败");
      setDiscoverData(null);
    } finally {
      setDiscoverLoading(false);
    }
  }, []);

  const openDiscover = () => {
    setDiscoverOpen(true);
    void runDiscover();
  };

  return (
    <div className="page">
      <PageHeader
        kicker="TOPICS"
        title="主题"
        description="主题是传言里的频段：消息发布到这里，保留策略、显示名与清理动作也在这里管理。"
        actions={
          <div className="page-actions-group">
            <button type="button" className="btn btn-primary" onClick={() => setCreateOpen(true)}>
              <HashIcon size={16} />
              新建主题
            </button>
            <button type="button" className="btn btn-secondary" onClick={openDiscover}>
              <SearchIcon size={16} />
              发现应用
            </button>
            <button type="button" className="btn btn-secondary" onClick={() => void load()} disabled={status === "loading"}>
              <RefreshIcon size={16} />
              刷新
            </button>
          </div>
        }
      />

      <div className="stat-grid">
        <div className="stat-card">
          <span className="mono stat-label">TOPICS</span>
          <span className="stat-value">{formatNumber(totals.topics)}</span>
          <span className="stat-hint">已创建的主题</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">MESSAGES</span>
          <span className="stat-value">{formatNumber(totals.messages)}</span>
          <span className="stat-hint">当前保留的消息</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">UNREAD</span>
          <span className="stat-value">{formatNumber(totals.unread)}</span>
          <span className="stat-hint">尚未读取</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">CLEANUP</span>
          <span className="stat-value stat-value--text">{totals.shortestRetention}</span>
          <span className="stat-hint">最短生效保留期</span>
        </div>
      </div>

      {status === "error" ? (
        <InlineError message={error} onRetry={() => void load()} />
      ) : status === "loading" ? (
        <div className="admin-list" aria-hidden="true">
          {Array.from({ length: 4 }).map((_, index) => (
            <div key={index} className="admin-row admin-row--skeleton">
              <Skeleton width="34%" />
              <Skeleton width="62%" />
            </div>
          ))}
        </div>
      ) : topics.length === 0 ? (
        <section className="panel empty-signal">
          <div className="signal-orbit">
            <span className="orbit orbit-a" />
            <span className="orbit orbit-b" />
            <span className="pending-core">
              <HashIcon size={24} />
            </span>
          </div>
          <h2>还没有主题</h2>
          <p>向任意主题发布一条消息后，主题会自动出现，并可以在这里调整保留策略。</p>
          <div className="empty-actions">
            <Link className="btn btn-primary" to="/inbox">
              去收件箱
            </Link>
          </div>
        </section>
      ) : (
        <div className="admin-list">
          {topics.map((topic) => (
            <article className="panel topic-admin-card" key={topic.name}>
              <div className="topic-admin-main">
                <span className="topic-admin-icon" aria-hidden="true">
                  <HashIcon size={18} />
                </span>
                <div className="topic-admin-copy">
                  <div className="topic-admin-title">
                    <h2>{topic.display_name || topic.name}</h2>
                    {topic.display_name && <span className="mono topic-admin-slug">{topic.name}</span>}
                  </div>
                  <p className="topic-admin-desc">
                    {topic.description || "暂无说明。显示名与说明会出现在收件箱的主题列表里。"}
                  </p>
                  <div className="topic-admin-meta">
                    <span className="chip mono">{modeLabels[(topic.retention_mode as RetentionMode) || "inherit"]}</span>
                    <span className="meta-inline">{retentionText(topic)}</span>
                    <span className="meta-inline">·</span>
                    <span className="meta-inline">{formatNumber(topic.message_count)} 条消息</span>
                    {topic.unread_count > 0 && (
                      <span className="badge badge-signal">{formatNumber(topic.unread_count)} 未读</span>
                    )}
                    {topic.last_message_at && (
                      <span className="meta-inline">最近 {formatRelative(topic.last_message_at)}</span>
                    )}
                  </div>
                </div>
              </div>
              <div className="topic-admin-actions">
                <button type="button" className="btn btn-secondary" onClick={() => openEditor(topic)}>
                  编辑
                </button>
                <button
                  type="button"
                  className="btn btn-danger-ghost"
                  onClick={() => setClearTarget(topic)}
                  disabled={topic.message_count === 0}
                >
                  <TrashIcon size={15} />
                  清空
                </button>
                <button type="button" className="btn btn-danger-ghost" onClick={() => setDeleteTarget(topic)}>
                  删除
                </button>
              </div>
            </article>
          ))}
        </div>
      )}

      <Dialog
        open={discoverOpen}
        eyebrow="DISCOVERY"
        title="本机应用发现"
        description="扫描开发目录下的项目元数据，找出可能接入传言的应用。已接入状态取自主题表。"
        onClose={() => setDiscoverOpen(false)}
        footer={
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => void runDiscover()}
            disabled={discoverLoading}
          >
            <RefreshIcon size={15} />
            重新扫描
          </button>
        }
      >
        {discoverError && <p className="form-error">{discoverError}</p>}
        {discoverLoading && <p className="discovery-hint">正在扫描…</p>}
        {!discoverLoading && !discoverError && discoverData && (
          <>
            <p className="discovery-hint mono">根目录 {discoverData.root || "未配置"}</p>
            {discoverData.apps.length === 0 ? (
              <p className="discovery-hint">没有发现带通知配置的应用。</p>
            ) : (
              <div className="discovery-list">
                {discoverData.apps.map((app) => (
                  <div className="discovery-item" key={app.id}>
                    <span className="discovery-item-copy">
                      <strong>{app.name}</strong>
                      <small title={app.path}>{app.path}</small>
                      <span className="discovery-item-flags">
                        {app.signals.map((signal) => (
                          <span className="tag-chip" key={signal}>
                            {signal}
                          </span>
                        ))}
                      </span>
                    </span>
                    <span className="discovery-item-tail">
                      <code className="mono">{app.suggested_topic}</code>
                      <span className={app.registered ? "badge is-registered" : "badge"}>
                        {app.registered ? "已接入" : "未接入"}
                      </span>
                    </span>
                  </div>
                ))}
              </div>
            )}
          </>
        )}
      </Dialog>

      <Dialog
        open={Boolean(editor)}
        eyebrow="TOPIC CONFIG"
        title={editor ? `编辑 · ${editor.topic.name}` : "编辑主题"}
        description="显示名与说明只影响管理界面；保留策略会决定消息何时被清理。"
        onClose={() => (saving ? undefined : setEditor(null))}
        footer={
          <>
            <button type="button" className="btn btn-secondary" onClick={() => setEditor(null)} disabled={saving}>
              取消
            </button>
            <button type="button" className="btn btn-primary" onClick={() => void handleSave()} disabled={saving}>
              {saving ? "保存中…" : "保存配置"}
            </button>
          </>
        }
      >
        {editor && (
          <div className="form-grid">
            <label className="field">
              <span className="field-label">显示名称</span>
              <input
                className="input"
                value={editor.displayName}
                maxLength={120}
                placeholder={editor.topic.name}
                onChange={(event) =>
                  setEditor((current) => (current ? { ...current, displayName: event.target.value } : current))
                }
              />
              <span className="field-hint">留空时使用主题名。最多 120 个字符。</span>
            </label>
            <label className="field">
              <span className="field-label">说明</span>
              <textarea
                className="input textarea"
                value={editor.description}
                maxLength={2000}
                placeholder="这个主题用于什么信号？"
                onChange={(event) =>
                  setEditor((current) => (current ? { ...current, description: event.target.value } : current))
                }
              />
            </label>
            <label className="field">
              <span className="field-label">保留策略</span>
              <select
                className="input"
                value={editor.mode}
                onChange={(event) =>
                  setEditor((current) =>
                    current ? { ...current, mode: event.target.value as RetentionMode } : current,
                  )
                }
              >
                <option value="inherit">继承全局</option>
                <option value="forever">永久保留</option>
                <option value="duration">自定义时长</option>
              </select>
              <span className="field-hint">
                当前生效：{formatDuration(editor.topic.effective_retention_seconds)}；钉住的消息不会被清理。
              </span>
            </label>
            {editor.mode === "duration" && (
              <div className="form-row">
                <label className="field">
                  <span className="field-label">时长</span>
                  <input
                    className="input"
                    type="number"
                    min={1}
                    value={editor.durationValue}
                    onChange={(event) =>
                      setEditor((current) =>
                        current ? { ...current, durationValue: Number(event.target.value) } : current,
                      )
                    }
                  />
                </label>
                <label className="field">
                  <span className="field-label">单位</span>
                  <select
                    className="input"
                    value={editor.durationUnit}
                    onChange={(event) =>
                      setEditor((current) =>
                        current ? { ...current, durationUnit: event.target.value as DurationUnit } : current,
                      )
                    }
                  >
                    <option value="minute">分钟</option>
                    <option value="hour">小时</option>
                    <option value="day">天</option>
                  </select>
                </label>
              </div>
            )}
            {formError && <p className="form-error">{formError}</p>}
          </div>
        )}
      </Dialog>

      <ConfirmDialog
        open={Boolean(clearTarget)}
        eyebrow="CLEAR TOPIC"
        title={`清空 ${clearTarget?.display_name || clearTarget?.name || ""}？`}
        description={
          <>
            将删除该主题下的全部消息与附件引用，并写入清理控制事件。此操作不可撤销，但主题配置会保留。
          </>
        }
        confirmLabel="清空主题"
        danger
        busy={clearing}
        onCancel={() => setClearTarget(null)}
        onConfirm={() => void handleClear()}
      />

      <Dialog
        open={createOpen}
        eyebrow="NEW TOPIC"
        title="新建主题"
        description="主题名创建后不可修改；也可以直接向新主题发布一条消息，让它自动出现。"
        onClose={() => (creating ? undefined : setCreateOpen(false))}
        footer={
          <>
            <button type="button" className="btn btn-secondary" onClick={() => setCreateOpen(false)} disabled={creating}>
              取消
            </button>
            <button type="button" className="btn btn-primary" onClick={() => void handleCreate()} disabled={creating}>
              {creating ? "创建中…" : "创建主题"}
            </button>
          </>
        }
      >
        <div className="form-grid">
          <label className="field">
            <span className="field-label">主题名</span>
            <input
              className="input mono"
              value={createForm.name}
              maxLength={64}
              placeholder="例如：home-lab"
              onChange={(event) => setCreateForm((current) => ({ ...current, name: event.target.value }))}
            />
            <span className="field-hint">只允许字母、数字、下划线、点与短横线。</span>
          </label>
          <label className="field">
            <span className="field-label">显示名称（可选）</span>
            <input
              className="input"
              value={createForm.displayName}
              maxLength={120}
              onChange={(event) => setCreateForm((current) => ({ ...current, displayName: event.target.value }))}
            />
          </label>
          <label className="field">
            <span className="field-label">说明（可选）</span>
            <textarea
              className="input"
              rows={3}
              value={createForm.description}
              maxLength={2000}
              onChange={(event) => setCreateForm((current) => ({ ...current, description: event.target.value }))}
            />
          </label>
          {createError && <p className="form-error">{createError}</p>}
        </div>
      </Dialog>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={`删除主题「${deleteTarget?.display_name || deleteTarget?.name || ""}」？`}
        description={`会永久删除该主题的 ${formatNumber(deleteTarget?.message_count ?? 0)} 条消息、附件与投递记录，不可恢复。`}
        confirmLabel="删除主题"
        danger
        busy={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleDelete()}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
