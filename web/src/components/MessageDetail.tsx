import { useCallback, useEffect, useRef, useState } from "react";

import { ApiError } from "../api/client";
import { executeAction, getMessage } from "../api/messages";
import type { ActionExecution, MessageAction, MessageDetail as MessageDetailData, MessageItem } from "../api/types";
import {
  attachmentPath,
  emojiList,
  formatAbsolute,
  formatBytes,
  formatDuration,
  formatRelative,
  isImageType,
  isMarkdownType,
  unmatchedTags,
} from "../lib/format";
import { ConfirmDialog } from "./Dialog";
import {
  CheckIcon,
  CloseIcon,
  CopyIcon,
  ExternalIcon,
  FileIcon,
  PinIcon,
  SendIcon,
  TrashIcon,
} from "./Icons";
import { Markdown } from "./Markdown";
import type { ToastTone } from "./Toast";

const retentionLabels: Record<string, string> = {
  inherit: "继承全局",
  forever: "永久保留",
  duration: "自定义时长",
};

const previewTextLimit = 256 * 1024;

function isTextualAttachment(type: string | undefined): boolean {
  if (!type) return false;
  const media = type.split(";")[0].trim().toLowerCase();
  return media.startsWith("text/") || media === "application/json" || media === "application/xml";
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
    if (parsed.protocol === "http:" || parsed.protocol === "https:" || parsed.protocol === "mailto:") {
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
      const area = document.createElement("textarea");
      area.value = value;
      area.setAttribute("readonly", "true");
      area.style.position = "fixed";
      area.style.opacity = "0";
      document.body.appendChild(area);
      area.select();
      const copied = document.execCommand("copy");
      document.body.removeChild(area);
      return copied;
    } catch {
      return false;
    }
  }
}

interface MessageDetailProps {
  id: string;
  refreshToken: number;
  onClose: () => void;
  onMissing: () => void;
  onToast: (message: string, tone?: ToastTone) => void;
  onMarkRead: (id: string, read: boolean) => Promise<void>;
  onTogglePin: (item: MessageItem) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
}

export function MessageDetail({
  id,
  refreshToken,
  onClose,
  onMissing,
  onToast,
  onMarkRead,
  onTogglePin,
  onDelete,
}: MessageDetailProps) {
  const [detail, setDetail] = useState<MessageDetailData | null>(null);
  const [status, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const [error, setError] = useState("");
  const [reloadTick, setReloadTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [pendingAction, setPendingAction] = useState<{ action: MessageAction; index: number } | null>(
    null,
  );
  const [executingIndex, setExecutingIndex] = useState<number | null>(null);
  const [results, setResults] = useState<Record<number, ActionExecution>>({});
  const [preview, setPreview] = useState<{ status: "idle" | "loading" | "ready" | "error"; text?: string; error?: string }>({
    status: "idle",
  });
  const autoReadRef = useRef<string>("");
  const deletingRef = useRef(false);
  const callbacksRef = useRef({ onMissing, onMarkRead, onTogglePin, onDelete, onToast });
  callbacksRef.current = { onMissing, onMarkRead, onTogglePin, onDelete, onToast };
  const detailEmojis = detail ? emojiList(detail.tags).join(" ") : "";
  const otherTags = detail ? unmatchedTags(detail.tags) : [];

  useEffect(() => {
    let alive = true;
    setStatus((current) => (current === "ready" ? current : "loading"));
    getMessage(id)
      .then((data) => {
        if (!alive) return;
        setDetail(data);
        setStatus("ready");
        setError("");
      })
      .catch((cause: unknown) => {
        if (!alive) return;
        if (cause instanceof ApiError && cause.status === 404) {
          // 主动删除后组件即将关闭，不再提示“已被删除”。
          if (!deletingRef.current) callbacksRef.current.onMissing();
          return;
        }
        setStatus("error");
        setError(cause instanceof Error ? cause.message : "读取消息详情失败");
      });
    return () => {
      alive = false;
    };
  }, [id, refreshToken, reloadTick]);

  // 打开即标记已读；用户手动改回未读后不再自动覆盖。
  useEffect(() => {
    if (!detail || detail.read) return;
    if (autoReadRef.current === detail.id) return;
    autoReadRef.current = detail.id;
    callbacksRef.current
      .onMarkRead(detail.id, true)
      .then(() => {
        setDetail((current) =>
          current ? { ...current, read: true, read_at: Math.floor(Date.now() / 1000) } : current,
        );
      })
      .catch(() => {
        autoReadRef.current = "";
        callbacksRef.current.onToast("标记已读失败，请稍后重试", "danger");
      });
  }, [detail]);

  const handleToggleRead = async () => {
    if (!detail || busy) return;
    const next = !detail.read;
    setBusy(true);
    try {
      await onMarkRead(detail.id, next);
      setDetail((current) =>
        current
          ? {
              ...current,
              read: next,
              read_at: next ? Math.floor(Date.now() / 1000) : undefined,
            }
          : current,
      );
    } catch (cause) {
      onToast(cause instanceof Error ? cause.message : "更新已读状态失败", "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleTogglePin = async () => {
    if (!detail || busy) return;
    setBusy(true);
    try {
      await onTogglePin(detail);
      setDetail((current) => (current ? { ...current, pinned: !current.pinned } : current));
    } catch (cause) {
      onToast(cause instanceof Error ? cause.message : "更新钉住状态失败", "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async () => {
    if (!detail) return;
    setBusy(true);
    deletingRef.current = true;
    try {
      await onDelete(detail.id);
      setConfirmDelete(false);
      onToast("消息已删除", "success");
      onClose();
    } catch (cause) {
      deletingRef.current = false;
      onToast(cause instanceof Error ? cause.message : "删除消息失败", "danger");
    } finally {
      setBusy(false);
    }
  };

  const handleView = (action: MessageAction) => {
    const target = safeExternal(action.url);
    if (!target) {
      onToast("该动作的地址不是安全的 http(s) 链接", "danger");
      return;
    }
    window.open(target, "_blank", "noopener,noreferrer");
  };

  const handleCopy = async (action: MessageAction) => {
    const value = action.value || action.url || "";
    if (!value) {
      onToast("该动作没有可复制的内容", "danger");
      return;
    }
    const copied = await copyText(value);
    onToast(copied ? "已复制到剪贴板" : "复制失败，请手动选择内容", copied ? "success" : "danger");
  };

  const handleExecute = async () => {
    if (!pendingAction || !detail) return;
    const { index } = pendingAction;
    setExecutingIndex(index);
    try {
      const result = await executeAction(detail.id, index);
      setResults((current) => ({ ...current, [index]: result }));
      onToast(
        result.success
          ? `动作已执行 · HTTP ${result.status_code ?? "—"}`
          : `动作失败 · ${result.error || "没有响应"}`,
        result.success ? "success" : "danger",
      );
    } catch (cause) {
      onToast(cause instanceof Error ? cause.message : "动作执行失败", "danger");
    } finally {
      setExecutingIndex(null);
      setPendingAction(null);
    }
  };

  const handlePreviewAttachment = useCallback(async () => {
    if (!detail?.attachment) return;
    setPreview({ status: "loading" });
    try {
      const response = await fetch(attachmentPath(detail.attachment.url), { credentials: "same-origin" });
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }
      const buffer = await response.arrayBuffer();
      if (buffer.byteLength > previewTextLimit) {
        throw new Error("附件过大，请下载后查看");
      }
      const text = new TextDecoder("utf-8", { fatal: false }).decode(buffer);
      setPreview({ status: "ready", text });
    } catch (err) {
      setPreview({ status: "error", error: err instanceof Error ? err.message : "预览失败" });
    }
  }, [detail?.attachment]);

  return (
    <aside className="detail-pane" aria-label="消息详情">
      <header className="detail-head">
        <div className="detail-head-copy">
          <span className="mono eyebrow">MESSAGE</span>
          <span className="mono detail-topic">{detail ? `#${detail.topic}` : "—"}</span>
        </div>
        <div className="detail-head-actions">
          <button
            type="button"
            className="icon-button"
            onClick={() => void handleToggleRead()}
            disabled={!detail || busy}
            title={detail?.read ? "标记为未读" : "标记为已读"}
            aria-label={detail?.read ? "标记为未读" : "标记为已读"}
          >
            <CheckIcon size={17} className={detail?.read ? "icon-active" : undefined} />
          </button>
          <button
            type="button"
            className="icon-button"
            onClick={() => void handleTogglePin()}
            disabled={!detail || busy}
            title={detail?.pinned ? "取消钉住" : "钉住消息"}
            aria-label={detail?.pinned ? "取消钉住" : "钉住消息"}
          >
            <PinIcon size={17} className={detail?.pinned ? "icon-active" : undefined} />
          </button>
          <button
            type="button"
            className="icon-button icon-danger"
            onClick={() => setConfirmDelete(true)}
            disabled={!detail || busy}
            title="删除消息"
            aria-label="删除消息"
          >
            <TrashIcon size={17} />
          </button>
          <button type="button" className="icon-button" onClick={onClose} aria-label="关闭详情">
            <CloseIcon size={18} />
          </button>
        </div>
      </header>

      <div className="detail-body">
        {status === "loading" && !detail && (
          <div className="detail-loading" aria-live="polite">
            <span className="skeleton skeleton-line" />
            <span className="skeleton skeleton-line skeleton-short" />
            <span className="skeleton skeleton-block" />
          </div>
        )}

        {status === "error" && !detail && (
          <div className="detail-error" role="alert">
            <p>{error}</p>
            <button type="button" className="btn btn-secondary" onClick={() => setReloadTick((tick) => tick + 1)}>
              重新加载
            </button>
          </div>
        )}

        {detail && (
          <>
            <h2 className="detail-title">
              {detailEmojis && (
                <span className="title-emojis" aria-hidden="true">
                  {detailEmojis}
                </span>
              )}
              {detail.title.trim() || "（无标题）"}
            </h2>

            <div className="detail-meta">
              <span className={`priority-badge prio-${detail.priority}`}>P{detail.priority}</span>
              <span className="meta-inline" title={formatAbsolute(detail.time)}>
                {formatRelative(detail.time)} · {formatAbsolute(detail.time)}
              </span>
              <span className="meta-inline">{detail.read ? "已读" : "未读"}</span>
              {detail.kind && detail.kind !== "event" && (
                <span className="chip mono">{detail.kind.toUpperCase()}</span>
              )}
              {detail.correlation_id && (
                <span className="meta-inline mono">corr {detail.correlation_id}</span>
              )}
              {detail.origin && <span className="meta-inline">来源 {detail.origin.name}</span>}
            </div>

            {otherTags.length > 0 && (
              <div className="detail-tags">
                {otherTags.map((tag) => (
                  <span key={tag} className="tag-chip" title={tag}>
                    {tag}
                  </span>
                ))}
              </div>
            )}

            <div className="detail-content">
              {detail.content_type === "application/json" && detail.message ? (
                <pre className="attachment-preview">{prettyJSON(detail.message)}</pre>
              ) : isMarkdownType(detail.content_type) ? (
                <Markdown>{detail.message}</Markdown>
              ) : detail.message ? (
                <p className="detail-text">{detail.message}</p>
              ) : (
                <p className="detail-text is-muted">（无正文）</p>
              )}
            </div>

            {detail.click && (
              <a
                className="detail-link"
                href={safeExternal(detail.click) ?? "#"}
                target="_blank"
                rel="noopener noreferrer"
                onClick={(event) => {
                  if (!safeExternal(detail.click)) event.preventDefault();
                }}
              >
                <ExternalIcon size={15} />
                打开消息链接
              </a>
            )}

            {detail.attachment && (
              <section className="detail-section" aria-label="附件">
                <span className="mono eyebrow">ATTACHMENT</span>
                {isImageType(detail.attachment.type) ? (
                  <figure className="attachment-image">
                    <a
                      href={attachmentPath(detail.attachment.url)}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      <img
                        src={attachmentPath(detail.attachment.url)}
                        alt={detail.attachment.name}
                        loading="lazy"
                        referrerPolicy="no-referrer"
                      />
                    </a>
                    <figcaption>
                      <span>{detail.attachment.name}</span>
                      <span className="mono">{formatBytes(detail.attachment.size)}</span>
                      <a
                        className="text-link"
                        href={attachmentPath(detail.attachment.url)}
                        download={detail.attachment.name}
                      >
                        下载
                      </a>
                    </figcaption>
                  </figure>
                ) : (
                  <div className="attachment-file">
                    <span className="attachment-icon">
                      <FileIcon size={20} />
                    </span>
                    <span className="attachment-copy">
                      <strong>{detail.attachment.name}</strong>
                      <small className="mono">
                        {formatBytes(detail.attachment.size)}
                        {detail.attachment.type ? ` · ${detail.attachment.type}` : ""}
                      </small>
                    </span>
                    <div className="attachment-actions">
                      {isTextualAttachment(detail.attachment.type) &&
                        (detail.attachment.size ?? 0) <= previewTextLimit && (
                          <button
                            type="button"
                            className="btn btn-secondary"
                            onClick={() => {
                              if (preview.status === "ready") {
                                setPreview({ status: "idle" });
                                return;
                              }
                              void handlePreviewAttachment();
                            }}
                            disabled={preview.status === "loading"}
                          >
                            {preview.status === "loading" ? "读取中…" : preview.status === "ready" ? "收起预览" : "预览"}
                          </button>
                        )}
                      <a
                        className="btn btn-secondary"
                        href={attachmentPath(detail.attachment.url)}
                        download={detail.attachment.name}
                      >
                        下载
                      </a>
                    </div>
                  </div>
                )}
                {preview.status === "ready" && preview.text !== undefined && (
                  <pre className="attachment-preview">{preview.text}</pre>
                )}
                {preview.status === "error" && <p className="form-error">{preview.error}</p>}
              </section>
            )}

            {detail.actions && detail.actions.length > 0 && (
              <section className="detail-section" aria-label="消息动作">
                <span className="mono eyebrow">ACTIONS</span>
                <div className="action-list">
                  {detail.actions.map((action, index) => {
                    const type = action.action?.toLowerCase();
                    if (type === "view") {
                      return (
                        <button
                          key={`${action.id}-${index}`}
                          type="button"
                          className="action-button"
                          onClick={() => handleView(action)}
                        >
                          <ExternalIcon size={15} />
                          <span>{action.label || "打开"}</span>
                          <span className="mono action-kind">VIEW</span>
                        </button>
                      );
                    }
                    if (type === "copy") {
                      return (
                        <button
                          key={`${action.id}-${index}`}
                          type="button"
                          className="action-button"
                          onClick={() => void handleCopy(action)}
                        >
                          <CopyIcon size={15} />
                          <span>{action.label || "复制"}</span>
                          <span className="mono action-kind">COPY</span>
                        </button>
                      );
                    }
                    if (type === "http") {
                      return (
                        <button
                          key={`${action.id}-${index}`}
                          type="button"
                          className="action-button is-http"
                          onClick={() => setPendingAction({ action, index })}
                          disabled={executingIndex === index}
                        >
                          <SendIcon size={15} />
                          <span>{action.label || "调用 HTTP"}</span>
                          <span className="mono action-kind">
                            {executingIndex === index
                              ? "RUNNING"
                              : (action.method || "POST").toUpperCase()}
                          </span>
                        </button>
                      );
                    }
                    return null;
                  })}
                </div>
                {Object.entries(results).map(([index, result]) => (
                  <div
                    key={index}
                    className={`action-result${result.success ? " is-success" : " is-error"}`}
                  >
                    <div className="action-result-head">
                      <span className="mono">
                        {result.success ? "OK" : "FAIL"} · HTTP {result.status_code ?? "—"} ·{" "}
                        {result.duration_ms} ms
                      </span>
                    </div>
                    {(result.response_preview || result.error) && (
                      <pre className="action-result-body">
                        {result.response_preview || result.error}
                      </pre>
                    )}
                  </div>
                ))}
              </section>
            )}

            <dl className="detail-facts">
              <div>
                <dt>消息 ID</dt>
                <dd className="mono">{detail.id}</dd>
              </div>
              {detail.sequence_id && (
                <div>
                  <dt>序列</dt>
                  <dd className="mono">{detail.sequence_id}</dd>
                </div>
              )}
              <div>
                <dt>保留</dt>
                <dd>
                  {retentionLabels[detail.retention.mode] ?? detail.retention.mode}
                  {detail.retention.mode === "duration"
                    ? ` · ${formatDuration(detail.retention.seconds)}`
                    : ""}
                </dd>
              </div>
              <div>
                <dt>过期</dt>
                <dd>
                  {detail.expires_at
                    ? formatAbsolute(detail.expires_at)
                    : detail.retention.mode === "forever"
                      ? "不会过期"
                      : detail.retention.effective_seconds > 0
                        ? `约 ${formatDuration(detail.retention.effective_seconds)}后`
                        : "跟随全局策略"}
                </dd>
              </div>
              {detail.content_type && (
                <div>
                  <dt>类型</dt>
                  <dd className="mono">{detail.content_type}</dd>
                </div>
              )}
            </dl>
          </>
        )}
      </div>

      <ConfirmDialog
        open={confirmDelete}
        eyebrow="DELETE"
        title="删除这条消息？"
        description="消息会从所有列表与订阅中移除，此操作不可撤销。"
        confirmLabel="删除"
        danger
        busy={busy}
        onCancel={() => setConfirmDelete(false)}
        onConfirm={() => void handleDelete()}
      />

      <ConfirmDialog
        open={Boolean(pendingAction)}
        eyebrow="RUN ACTION"
        title={pendingAction?.action.label || "执行 HTTP 动作"}
        description={
          pendingAction ? (
            <span className="mono break-all">
              {(pendingAction.action.method || "POST").toUpperCase()} {pendingAction.action.url}
            </span>
          ) : (
            ""
          )
        }
        confirmLabel="执行"
        busy={executingIndex !== null}
        onCancel={() => setPendingAction(null)}
        onConfirm={() => void handleExecute()}
      />
    </aside>
  );
}
