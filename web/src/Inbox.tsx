import React, { useMemo, useState } from "react";
import {
  Archive,
  ArrowUpRight,
  Bell,
  CalendarClock,
  Check,
  CheckCheck,
  Clock3,
  ExternalLink,
  Inbox,
  Link2,
  Mail,
  Paperclip,
  Pin,
  PinOff,
  Send,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";
import type { Action, AdminMessage, Topic } from "./types";
import { absoluteTime, dayLabel, emojiList, expiryLabel, formatBytes, priorityLabel, tagLabel, topicColor, unmatchedTags, withEmojis } from "./format";
import { Button, EmptyState, Field, IconButton, Modal, Segmented, Select, Spinner } from "./components";
import { Markdown } from "./Markdown";
import { clearTopic, createTopic, deleteTopic, fileURL, publish, updateTopic } from "./api";

function priorityClass(p?: number) {
  return `priority-${p || 3}`;
}

function bodyText(message: AdminMessage): string {
  if (!message.message) return "";
  const legacy = /^You received a file:\s*(.+)$/.exec(message.message);
  if (legacy && message.attachment) {
    return `附件：${message.attachment.name || legacy[1]}`;
  }
  return message.message;
}

export function MessageCard({
  message,
  selected,
  selectable = false,
  checked = false,
  onSelect,
}: {
  message: AdminMessage;
  selected: boolean;
  selectable?: boolean;
  checked?: boolean;
  onSelect: () => void;
}) {
  const rawPreview = message.message ? bodyText(message) : message.attachment ? `附件 · ${message.attachment.name}` : "（空消息）";
  const preview = message.title ? rawPreview : withEmojis(rawPreview, message.tags);
  const fallbackTitle = message.attachment ? message.attachment.name : "无标题消息";
  const title = message.title ? withEmojis(message.title, message.tags) : fallbackTitle;
  const otherTags = unmatchedTags(message.tags);
  return (
    <button
      className={`message-card ${selected ? "selected" : ""} ${message.read || message.scheduled ? "" : "unread"} ${priorityClass(message.priority)} ${selectable ? "selectable" : ""} ${checked ? "checked" : ""}`}
      onClick={onSelect}
      aria-current={selected}
      aria-pressed={selectable ? checked : undefined}
    >
      <span className="unread-bar" />
      {selectable && (
        <span className={`select-box ${checked ? "on" : ""}`} aria-hidden>
          {checked && <Check size={11} />}
        </span>
      )}
      <div className="message-card-top">
        <span className="topic-chip" style={{ ["--topic" as string]: topicColor(message.topic) }}>
          <span className="topic-dot" />
          {message.topic}
        </span>
        <span className="message-time">
          {message.scheduled ? <CalendarClock size={12} /> : null}
          {message.scheduled ? `计划 ${absoluteTime(message.time)}` : relativeShort(message.time)}
        </span>
      </div>
      <div className="message-card-title" title={message.title || fallbackTitle}>
        {title}
      </div>
      <div className="message-card-preview">{preview}</div>
      <div className="message-card-foot">
        <span className="message-tags">
          {otherTags.slice(0, 3).map((tag) => (
            <span className="tag" key={tag} title={tag}>
              {tagLabel(tag)}
            </span>
          ))}
        </span>
        <span className="message-card-icons">
          {message.attachment && <Paperclip size={12} />}
          {message.pinned && <Pin size={12} />}
          {message.priority && message.priority !== 3 && <span className={`priority-dot ${priorityClass(message.priority)}`} title={`优先级：${priorityLabel(message.priority)}`} />}
        </span>
      </div>
    </button>
  );
}

function relativeShort(unix: number) {
  const diff = Math.floor(Date.now() / 1000) - unix;
  if (diff < 60) return "刚刚";
  if (diff < 3600) return `${Math.floor(diff / 60)}m`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h`;
  return new Date(unix * 1000).toLocaleDateString("zh-CN", { month: "numeric", day: "numeric" });
}

function localInputValue(date: Date) {
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60000);
  return local.toISOString().slice(0, 16);
}

export function MessageList({
  messages,
  selectedId,
  selectable,
  selectedIds,
  loading,
  hasMore,
  onSelect,
  onLoadMore,
  totalHint,
}: {
  messages: AdminMessage[];
  selectedId: string | null;
  selectable?: boolean;
  selectedIds?: Set<string>;
  loading: boolean;
  hasMore: boolean;
  onSelect: (message: AdminMessage) => void;
  onLoadMore: () => void;
  totalHint?: string;
}) {
  const groups = useMemo(() => {
    const out: { label: string; items: AdminMessage[] }[] = [];
    for (const m of messages) {
      const label = m.scheduled ? "计划中" : dayLabel(m.time);
      const last = out[out.length - 1];
      if (last && last.label === label) last.items.push(m);
      else out.push({ label, items: [m] });
    }
    return out;
  }, [messages]);

  if (loading && messages.length === 0) {
    return (
      <div className="message-list">
        {[0, 1, 2, 3].map((i) => (
          <div className="message-skeleton" key={i}>
            <div className="skeleton-line short" />
            <div className="skeleton-line" />
            <div className="skeleton-line medium" />
          </div>
        ))}
      </div>
    );
  }

  if (messages.length === 0) {
    return (
      <div className="message-list">
        <EmptyState
          icon={<Inbox size={26} />}
          title="这里很安静"
          description="Apprise、curl 或桥接应用都可以把消息送进来；也可以从左侧栏手动发布一条测试消息。"
        />
      </div>
    );
  }

  return (
    <div className="message-list">
      {totalHint && <div className="list-hint">{totalHint}</div>}
      {groups.map((group) => (
        <section className="message-group" key={group.label}>
          <div className="group-label">
            <span>{group.label}</span>
            <span>{group.items.length}</span>
          </div>
          {group.items.map((m) => (
            <MessageCard
              key={m.id}
              message={m}
              selected={!selectable && m.id === selectedId}
              selectable={selectable}
              checked={selectedIds?.has(m.id) ?? false}
              onSelect={() => onSelect(m)}
            />
          ))}
        </section>
      ))}
      {hasMore && (
        <button className="load-more" onClick={onLoadMore} disabled={loading}>
          {loading ? <Spinner label="加载中" /> : "加载更早的消息"}
        </button>
      )}
    </div>
  );
}

export function MessageDetail({
  message,
  onPatch,
  onDelete,
  onClose,
  onNotify,
  onOpenTopic,
}: {
  message: AdminMessage | null;
  onPatch: (id: string, patch: { read?: boolean; pinned?: boolean }) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
  onClose: () => void;
  onNotify: (message: string, tone?: "info" | "success" | "error") => void;
  onOpenTopic: (topic: string) => void;
}) {
  if (!message) {
    return (
      <div className="detail-panel detail-empty">
        <div className="detail-watermark">
          <Sparkles size={20} />
          <span>你的私人信号台</span>
        </div>
        <h2>选择一条消息</h2>
        <p>消息会在这里展开。左侧栏的「新消息」可以手动发布，也支持从 Apprise 或任意桥接应用进入。</p>
        <div className="quick-code">
          <code>apprise -t "标题" -b "正文" ntfys://你的域名/主题</code>
        </div>
        <div className="empty-stats">
          <div>
            <Bell size={16} />
            <span>实时流入</span>
          </div>
          <div>
            <Pin size={16} />
            <span>长期固定</span>
          </div>
          <div>
            <Link2 size={16} />
            <span>跨应用桥接</span>
          </div>
        </div>
      </div>
    );
  }
  const isMarkdown = message.content_type === "text/markdown";
  const titleEmojis = emojiList(message.tags).join(" ");
  const link = `${window.location.origin}${window.location.pathname}#/message/${message.id}`;
  return (
    <div className="detail-panel">
      <header className="detail-head">
        <div className="detail-topline">
          <button
            className="topic-chip topic-chip-button"
            style={{ ["--topic" as string]: topicColor(message.topic) }}
            onClick={() => onOpenTopic(message.topic)}
          >
            <span className="topic-dot" />
            {message.topic}
          </button>
          <div className="detail-head-actions">
            <IconButton label={message.pinned ? "取消固定" : "固定消息"} onClick={() => void onPatch(message.id, { pinned: !message.pinned })}>
              {message.pinned ? <PinOff size={17} /> : <Pin size={17} />}
            </IconButton>
            <IconButton label={message.read ? "标为未读" : "标为已读"} onClick={() => void onPatch(message.id, { read: !message.read })}>
              {message.read ? <Mail size={17} /> : <CheckCheck size={17} />}
            </IconButton>
            <IconButton
              label="复制消息链接"
              onClick={async () => {
                try {
                  await navigator.clipboard.writeText(link);
                  onNotify("消息链接已复制", "success");
                } catch {
                  onNotify("无法写入剪贴板", "error");
                }
              }}
            >
              <Link2 size={17} />
            </IconButton>
            <IconButton
              label="删除消息"
              className="danger-hover"
              onClick={async () => {
                if (!window.confirm("删除这条消息？此操作不可撤销。")) return;
                await onDelete(message.id);
                onNotify("消息已删除", "success");
              }}
            >
              <Trash2 size={17} />
            </IconButton>
            <IconButton label="关闭" className="mobile-only" onClick={onClose}>
              <X size={18} />
            </IconButton>
          </div>
        </div>
        <div className="detail-title-row">
          <div>
            <div className="detail-kicker">
              <span className={`priority-pill ${priorityClass(message.priority)}`}>
                <Bell size={11} /> {priorityLabel(message.priority)}
              </span>
              <span>{absoluteTime(message.time)}</span>
              {message.scheduled && <span className="scheduled-pill">计划投递</span>}
            </div>
            <h1 title={message.title || "无标题消息"}>
              {message.title ? (
                <>
                  {titleEmojis && <span className="title-emojis">{titleEmojis}</span>}
                  {message.title}
                </>
              ) : (
                "无标题消息"
              )}
            </h1>
          </div>
        </div>
        {unmatchedTags(message.tags).length > 0 && (
          <div className="detail-tags">
            {unmatchedTags(message.tags).map((tag) => (
              <span className="tag tag-lg" key={tag} title={tag}>
                {tagLabel(tag)}
              </span>
            ))}
          </div>
        )}
      </header>
      <div className="detail-scroll">
        {message.scheduled && (
          <div className="scheduled-banner">
            <Clock3 size={16} />
            <span>这条消息将在 {absoluteTime(message.time)} 自动投递到订阅端。</span>
          </div>
        )}
        <article className="message-body">
          {isMarkdown ? (
            <Markdown text={message.title ? message.message || "" : withEmojis(message.message || "", message.tags)} />
          ) : (
            <div className="plain-body">{message.title ? bodyText(message) : withEmojis(bodyText(message), message.tags)}</div>
          )}
        </article>
        {message.attachment && (
          <div className="attachment-card">
            <div className="attachment-icon">
              <Paperclip size={19} />
            </div>
            <div className="attachment-meta">
              <strong>{message.attachment.name}</strong>
              <span>
                {formatBytes(message.attachment.size)}
                {message.attachment.type ? ` · ${message.attachment.type.split(";")[0]}` : ""}
              </span>
            </div>
            <a className="btn btn-secondary btn-sm" href={fileURL(message.id)} target="_blank" rel="noreferrer">
              预览 <ArrowUpRight size={14} />
            </a>
            <a className="btn btn-soft btn-sm" href={fileURL(message.id)} download={message.attachment.name}>
              下载
            </a>
          </div>
        )}
        {(message.click || (message.actions || []).length > 0) && (
          <div className="action-row">
            {message.click && (
              <a className="btn btn-primary btn-sm" href={message.click} target="_blank" rel="noreferrer">
                打开链接 <ExternalLink size={14} />
              </a>
            )}
            {(message.actions || []).map((action, idx) => (
              <ActionButton key={`${action.label}-${idx}`} action={action} onNotify={onNotify} />
            ))}
          </div>
        )}
        <div className="detail-meta">
          <div>
            <span>消息 ID</span>
            <code>{message.id}</code>
          </div>
          <div>
            <span>来源</span>
            <strong>{message.source || "手动 / ntfy 兼容接口"}</strong>
          </div>
          <div>
            <span>保留</span>
            <strong>{message.pinned ? "已固定 · 永久" : expiryLabel(message.expires)}</strong>
          </div>
          <div>
            <span>接入</span>
            <strong>{message.source_kind || "api"}</strong>
          </div>
        </div>
      </div>
    </div>
  );
}

function ActionButton({
  action,
  onNotify,
}: {
  action: Action;
  onNotify: (message: string, tone?: "info" | "success" | "error") => void;
}) {
  if (action.action === "view" && action.url) {
    return (
      <a className="btn btn-secondary btn-sm" href={action.url} target="_blank" rel="noreferrer">
        {action.label} <ArrowUpRight size={14} />
      </a>
    );
  }
  if (action.action === "copy") {
    return (
      <Button
        variant="secondary"
        size="sm"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(action.value || action.url || "");
            onNotify("已复制", "success");
          } catch {
            onNotify("复制失败", "error");
          }
        }}
      >
        {action.label}
      </Button>
    );
  }
  if (action.action === "http" && action.url) {
    return (
      <Button
        variant="secondary"
        size="sm"
        onClick={async () => {
          try {
            const res = await fetch(action.url!, {
              method: action.method || "POST",
              headers: { "Content-Type": "application/json", ...(action.headers || {}) },
              body: action.body || undefined,
            });
            onNotify(res.ok ? `${action.label} 已执行` : `操作失败 · HTTP ${res.status}`, res.ok ? "success" : "error");
          } catch {
            onNotify("操作请求失败", "error");
          }
        }}
      >
        {action.label}
      </Button>
    );
  }
  return null;
}

export function Composer({
  open,
  topics,
  defaultTopic,
  onClose,
  onSent,
  onNotify,
}: {
  open: boolean;
  topics: Topic[];
  defaultTopic?: string;
  onClose: () => void;
  onSent: () => void;
  onNotify: (message: string, tone?: "info" | "success" | "error") => void;
}) {
  const [topic, setTopic] = useState(defaultTopic || "");
  const [title, setTitle] = useState("");
  const [message, setMessage] = useState("");
  const [priority, setPriority] = useState(3);
  const [tags, setTags] = useState("");
  const [markdown, setMarkdown] = useState(false);
  const [retain, setRetain] = useState("");
  const [pin, setPin] = useState(false);
  const [schedule, setSchedule] = useState("");
  const [preview, setPreview] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  React.useEffect(() => {
    if (open) {
      setTopic(defaultTopic || topics[0]?.id || "");
      setTitle("");
      setMessage("");
      setPriority(3);
      setTags("");
      setMarkdown(false);
      setRetain("");
      setPin(false);
      setSchedule("");
      setPreview(false);
      setError("");
    }
  }, [open, defaultTopic, topics]);
  const submit = async () => {
    if (!topic.trim()) {
      setError("请填写主题");
      return;
    }
    if (!message.trim()) {
      setError("消息正文不能为空");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await publish({
        topic: topic.trim(),
        title: title.trim(),
        message,
        priority,
        tags: tags.split(/[,，\s]+/).map((t) => t.trim()).filter(Boolean),
        markdown,
        retain,
        pin,
        delay: schedule ? new Date(schedule).toISOString() : "",
      });
      onNotify("消息已发布", "success");
      onSent();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "发布失败");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="发布新消息"
      subtitle="会立即进入收件箱，并推送给所有在线订阅端。"
      width={680}
      footer={
        <>
          <span className="composer-foot-hint">Ctrl / ⌘ + Enter 发送</span>
          <div className="row">
            <Button variant="ghost" onClick={onClose}>取消</Button>
            <Button variant="primary" onClick={() => void submit()} disabled={busy}>
              <Send size={15} /> {busy ? "发送中…" : "发送消息"}
            </Button>
          </div>
        </>
      }
    >
      <div
        className="composer"
        onKeyDown={(e) => {
          if ((e.metaKey || e.ctrlKey) && e.key === "Enter") void submit();
        }}
      >
        <div className="composer-grid">
          <Field label="主题">
            <input
              list="topic-options"
              value={topic}
              onChange={(e) => setTopic(e.target.value)}
              placeholder="例如 build、alerts、app-feixi"
              autoFocus
            />
            <datalist id="topic-options">
              {topics.map((t) => <option key={t.id} value={t.id} />)}
            </datalist>
          </Field>
          <Field label="优先级">
            <Segmented
              value={priority}
              onChange={setPriority}
              options={[
                { value: 1, label: "最低" },
                { value: 2, label: "低" },
                { value: 3, label: "普通" },
                { value: 4, label: "高" },
                { value: 5, label: "紧急" },
              ]}
            />
          </Field>
        </div>
        <Field label="标题">
          <input value={title} onChange={(e) => setTitle(e.target.value)} placeholder="一句话说明发生了什么（可选）" />
        </Field>
        <div className="composer-message-head">
          <span className="field-label">正文</span>
          <div className="composer-tabs">
            <button type="button" className={!preview ? "active" : ""} onClick={() => setPreview(false)}>编辑</button>
            <button type="button" className={preview ? "active" : ""} onClick={() => setPreview(true)}>预览</button>
          </div>
        </div>
        {preview ? (
          <div className="composer-preview">
            {markdown ? <Markdown text={message || "（空）"} /> : <div className="plain-body">{message || "（空）"}</div>}
          </div>
        ) : (
          <textarea
            value={message}
            onChange={(e) => setMessage(e.target.value)}
            placeholder="写点什么。支持 Markdown、换行和链接。"
            rows={8}
          />
        )}
        <div className="composer-grid">
          <Field label="标签" hint="逗号分隔，常用的 ntfy 标签会显示为图标">
            <input value={tags} onChange={(e) => setTags(e.target.value)} placeholder="warning, build, test" />
          </Field>
          <Field label="保留策略">
            <Select value={retain} onChange={setRetain} ariaLabel="保留策略">
              <option value="">跟随主题 / 全局</option>
              <option value="1h">1 小时</option>
              <option value="1d">1 天</option>
              <option value="7d">7 天</option>
              <option value="30d">30 天</option>
              <option value="forever">永久保留</option>
            </Select>
          </Field>
        </div>
        <div className="composer-grid">
          <Field label="定时投递" hint="留空立即发送；时间按本地时区解释">
            <input
              type="datetime-local"
              value={schedule}
              min={localInputValue(new Date(Date.now() + 60000))}
              onChange={(e) => setSchedule(e.target.value)}
            />
          </Field>
          <div className="composer-toggles">
            <label className="check-row">
              <input type="checkbox" checked={markdown} onChange={(e) => setMarkdown(e.target.checked)} />
              <span>Markdown 渲染</span>
            </label>
            <label className="check-row">
              <input type="checkbox" checked={pin} onChange={(e) => setPin(e.target.checked)} />
              <span>固定消息（永不清理）</span>
            </label>
          </div>
        </div>
        {retain === "forever" && !pin && (
          <div className="inline-note"><Pin size={14} /> 永久保留不会自动清理，但“固定”还会把它放进固定视图。</div>
        )}
        {error && <div className="form-error">{error}</div>}
      </div>
    </Modal>
  );
}

export function TopicModal({
  open,
  topic,
  globalRetention,
  onClose,
  onSaved,
  onDeleted,
  onNotify,
}: {
  open: boolean;
  topic: Topic | null;
  globalRetention: number;
  onClose: () => void;
  onSaved: (topic: Topic) => void;
  onDeleted: (topic: string) => void;
  onNotify: (message: string, tone?: "info" | "success" | "error") => void;
}) {
  const [id, setId] = useState("");
  const [description, setDescription] = useState("");
  const [color, setColor] = useState("#e4572e");
  const [retention, setRetention] = useState("-1");
  const [customRetention, setCustomRetention] = useState("86400");
  const [maxMessages, setMaxMessages] = useState("0");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  React.useEffect(() => {
    if (!open) return;
    setId(topic?.id || "");
    setDescription(topic?.description || "");
    setColor(topic?.color || "#e4572e");
    const r = topic ? String(topic.retention_seconds) : "-1";
    if (["-1", "0", "3600", "86400", "604800", "2592000"].includes(r)) {
      setRetention(r);
    } else {
      setRetention("custom");
      setCustomRetention(String(topic?.retention_seconds || 86400));
    }
    setMaxMessages(String(topic?.max_messages || 0));
    setError("");
  }, [open, topic]);
  const save = async () => {
    if (!id.trim()) {
      setError("主题名不能为空");
      return;
    }
    const ret = retention === "custom" ? Number(customRetention) : Number(retention);
    if (!Number.isFinite(ret) || ret < -1) {
      setError("保留时间无效");
      return;
    }
    setBusy(true);
    setError("");
    try {
      let saved: Topic;
      if (topic) {
        saved = await updateTopic(id, {
          description,
          color,
          retention_seconds: ret,
          max_messages: Number(maxMessages) || 0,
        });
      } else {
        saved = await createTopic({
          id,
          description,
          color,
          retention_seconds: ret,
          max_messages: Number(maxMessages) || 0,
        });
      }
      onNotify(topic ? "主题设置已保存" : "主题已创建", "success");
      onSaved(saved);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存失败");
    } finally {
      setBusy(false);
    }
  };
  const remove = async () => {
    if (!topic || !window.confirm(`删除主题 ${topic.id} 及其全部消息？`)) return;
    try {
      await deleteTopic(topic.id);
      onNotify("主题已删除", "success");
      onDeleted(topic.id);
      onClose();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "删除失败", "error");
    }
  };
  const clear = async () => {
    if (!topic || !window.confirm(`清空 ${topic.id} 的所有消息？`)) return;
    try {
      await clearTopic(topic.id);
      onNotify("主题消息已清空", "success");
      onDeleted(topic.id);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "清空失败", "error");
    }
  };
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={topic ? `主题 · ${topic.id}` : "新建主题"}
      subtitle="一个主题就是一条专用的信号通道。保留策略可以按主题覆盖全局设置。"
      footer={
        <>
          <div className="row">
            {topic && (
              <>
                <Button variant="ghost" onClick={() => void clear()}><Archive size={14} /> 清空</Button>
                <Button variant="danger" onClick={() => void remove()}><Trash2 size={14} /> 删除</Button>
              </>
            )}
          </div>
          <div className="row">
            <Button variant="ghost" onClick={onClose}>取消</Button>
            <Button variant="primary" onClick={() => void save()} disabled={busy}>{busy ? "保存中…" : "保存"}</Button>
          </div>
        </>
      }
    >
      <div className="topic-form">
        <Field label="主题名" hint="仅支持字母、数字、- 和 _，最长 64 位；创建后作为 ntfy topic 使用">
          <input value={id} onChange={(e) => setId(e.target.value.replace(/[^A-Za-z0-9_-]/g, ""))} disabled={!!topic} placeholder="app-my-project" />
        </Field>
        <Field label="说明">
          <input value={description} onChange={(e) => setDescription(e.target.value)} placeholder="这条通道用来做什么" />
        </Field>
        <div className="color-row">
          <span className="field-label">颜色</span>
          <div className="color-swatches">
            {["#e4572e", "#2a6f6b", "#b07d2b", "#6d5cae", "#3d7ea6", "#a64b6b", "#5f7a3f", "#555"].map((c) => (
              <button
                type="button"
                key={c}
                className={color === c ? "active" : ""}
                style={{ background: c }}
                onClick={() => setColor(c)}
                aria-label={`选择颜色 ${c}`}
              />
            ))}
            <input type="color" value={color} onChange={(e) => setColor(e.target.value)} aria-label="自定义颜色" />
          </div>
        </div>
        <div className="composer-grid">
          <Field label="保留时间" hint={`全局默认：${globalRetention === 0 ? "永久" : `${Math.round(globalRetention / 86400)} 天`}`}>
            <Select value={retention} onChange={setRetention} ariaLabel="主题保留时间">
              <option value="-1">跟随全局</option>
              <option value="0">永久保留</option>
              <option value="3600">1 小时</option>
              <option value="86400">1 天</option>
              <option value="604800">7 天</option>
              <option value="2592000">30 天</option>
              <option value="custom">自定义秒数</option>
            </Select>
          </Field>
          <Field label="最多保留条数" hint="0 表示不限制；固定消息不会被条数清理">
            <input type="number" min={0} value={maxMessages} onChange={(e) => setMaxMessages(e.target.value)} />
          </Field>
        </div>
        {retention === "custom" && (
          <Field label="自定义保留秒数">
            <input type="number" min={1} value={customRetention} onChange={(e) => setCustomRetention(e.target.value)} />
          </Field>
        )}
        <div className="inline-note">
          <Clock3 size={14} /> 修改保留时间会重新计算该主题内未固定消息的到期时间；固定消息始终保持永久。
        </div>
        {error && <div className="form-error">{error}</div>}
      </div>
    </Modal>
  );
}
