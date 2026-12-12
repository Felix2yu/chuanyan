import { useCallback, useEffect, useMemo, useState } from "react";

import { createToken, listTokens, listTopics, revokeToken } from "../api/admin";
import type { TokenCreated, TokenMeta, TopicSummary } from "../api/types";
import { ConfirmDialog, Dialog } from "../components/Dialog";
import { InlineError, Skeleton } from "../components/Feedback";
import { CopyIcon, KeyIcon, RefreshIcon, ShieldIcon, TrashIcon } from "../components/Icons";
import { PageHeader } from "../components/PageHeader";
import { ToastViewport, useToast } from "../components/Toast";
import { notifyWorkspace } from "../hooks/useEventStream";
import { formatAbsolute, formatRelative } from "../lib/format";

const permissionOptions = [
  { value: "publish", label: "发布", hint: "向主题发送消息" },
  { value: "subscribe", label: "订阅", hint: "读取消息与实时事件" },
];

type SampleKind = "curl" | "apprise" | "json";

const sampleTabs: Array<{ value: SampleKind; label: string; hint: string }> = [
  { value: "curl", label: "curl 投递", hint: "最常见的一条命令" },
  { value: "apprise", label: "Apprise", hint: "chuanyan:// 协议（旧版 Apprise 用 ntfy://）" },
  { value: "json", label: "JSON 请求体", hint: "接入自己的脚本" },
];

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

function buildSamples(token: string, topic: string): Record<SampleKind, string> {
  const base = window.location.origin;
  const host = window.location.host;
  const appriseScheme = window.location.protocol === "https:" ? "chuanyans" : "chuanyan";
  const jsonBody = JSON.stringify(
    {
      topic,
      title: "来自传言的测试",
      message: "如果看到这条消息，说明令牌与主题配置可用。",
    },
    null,
    2,
  );
  return {
    curl: [
      `curl -X POST '${base}/' \\`,
      `  -H 'Authorization: Bearer ${token}' \\`,
      `  -H 'Content-Type: application/json' \\`,
      `  -H 'X-Priority: high' \\`,
      `  -H 'X-Tags: chuanyan' \\`,
      `  -d '${jsonBody.replace(/\n/g, "")}'`,
    ].join("\n"),
    apprise: [
      `apprise -t "来自传言的测试" \\`,
      `  -b "如果看到这条消息，说明令牌与主题配置可用。" \\`,
      `  "${appriseScheme}://${host}/${topic}?token=${token}"`,
    ].join("\n"),
    json: `POST ${base}/  ·  Authorization: Bearer ${token}\nX-Priority: high  ·  X-Tags: chuanyan\n\n${jsonBody}`,
  };
}

interface CreateState {
  name: string;
  permissions: string[];
  patterns: string;
  exampleTopic: string;
}

function emptyCreate(exampleTopic: string): CreateState {
  return { name: "", permissions: ["publish"], patterns: exampleTopic || "*", exampleTopic };
}

export function TokensPage() {
  const { toast, push } = useToast();
  const [tokens, setTokens] = useState<TokenMeta[]>([]);
  const [topics, setTopics] = useState<TopicSummary[]>([]);
  const [status, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const [error, setError] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [form, setForm] = useState<CreateState>(() => emptyCreate(""));
  const [creating, setCreating] = useState(false);
  const [formError, setFormError] = useState("");
  const [secret, setSecret] = useState<TokenCreated | null>(null);
  const [confirmCloseSecret, setConfirmCloseSecret] = useState(false);
  const [sampleTopic, setSampleTopic] = useState("");
  const [sampleTab, setSampleTab] = useState<SampleKind>("curl");
  const [revokeTarget, setRevokeTarget] = useState<TokenMeta | null>(null);
  const [revoking, setRevoking] = useState(false);

  const load = useCallback(async (silent = false) => {
    if (!silent) setStatus((current) => (current === "ready" ? current : "loading"));
    try {
      const [tokenData, topicData] = await Promise.all([listTokens(), listTopics()]);
      setTokens(tokenData.tokens);
      setTopics(topicData.topics);
      setStatus("ready");
      setError("");
      return topicData.topics;
    } catch (err) {
      setError(err instanceof Error ? err.message : "读取令牌失败");
      setStatus("error");
      return [];
    }
  }, []);

  useEffect(() => {
    void load().then((items) => {
      if (items.length > 0) {
        setForm((current) => (current.exampleTopic ? current : emptyCreate(items[0].name)));
      }
    });
  }, [load]);

  const activeTokens = useMemo(() => tokens.filter((token) => !token.revoked_at), [tokens]);

  const openCreate = () => {
    const preferred = topics[0]?.name ?? "";
    setForm(emptyCreate(preferred));
    setFormError("");
    setCreateOpen(true);
  };

  const togglePermission = (value: string) => {
    setForm((current) => {
      const has = current.permissions.includes(value);
      return {
        ...current,
        permissions: has
          ? current.permissions.filter((item) => item !== value)
          : [...current.permissions, value],
      };
    });
  };

  const handleCreate = async () => {
    const name = form.name.trim();
    const patterns = form.patterns
      .split(/[\s,，]+/)
      .map((item) => item.trim())
      .filter(Boolean);
    if (!name) {
      setFormError("请填写应用名称，便于日后辨认令牌来源");
      return;
    }
    if (form.permissions.length === 0) {
      setFormError("至少选择一个权限");
      return;
    }
    if (patterns.length === 0) {
      setFormError("至少填写一个主题范围");
      return;
    }
    setCreating(true);
    setFormError("");
    try {
      const created = await createToken({
        name,
        permissions: form.permissions,
        topic_patterns: patterns,
      });
      setCreateOpen(false);
      setSecret(created);
      setSampleTopic(form.exampleTopic || patterns[0].replace(/\*$/, "") || "demo");
      setSampleTab("curl");
      await load(true);
      push("令牌已创建，请立刻保存秘密", "success");
      notifyWorkspace();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "创建令牌失败");
    } finally {
      setCreating(false);
    }
  };

  const handleCopy = async (value: string, label: string) => {
    const ok = await copyText(value);
    if (ok) push(`${label}已复制`, "success");
    else push("复制失败，请手动选择文本", "danger");
  };

  const handleRevoke = async () => {
    if (!revokeTarget) return;
    setRevoking(true);
    try {
      await revokeToken(revokeTarget.id);
      push(`已撤销「${revokeTarget.name}」`, "success");
      setRevokeTarget(null);
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : "撤销令牌失败", "danger");
    } finally {
      setRevoking(false);
    }
  };

  const samples = useMemo(
    () => (secret ? buildSamples(secret.token, sampleTopic || "demo") : null),
    [secret, sampleTopic],
  );

  return (
    <div className="page">
      <PageHeader
        kicker="TOKENS"
        title="令牌"
        description="为每个应用发放独立令牌，限定它能访问的主题与操作。秘密只在创建时展示一次。"
        actions={
          <>
            <button type="button" className="btn btn-secondary" onClick={() => void load()} disabled={status === "loading"}>
              <RefreshIcon size={16} />
              刷新
            </button>
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              <KeyIcon size={16} />
              创建令牌
            </button>
          </>
        }
      />

      <section className="panel access-guide">
        <div className="access-guide-head">
          <span className="mono eyebrow">QUICK START</span>
          <h2>三步接入一个应用</h2>
          <p>按应用命名令牌，只授予它需要的权限与主题范围，然后复制示例直接运行。</p>
        </div>
        <ol className="access-steps">
          <li>
            <span className="mono">01</span>
            <div>
              <strong>命名应用</strong>
              <p>例如「CI 构建通知」「家庭服务器告警」，便于在最近使用时间里追溯来源。</p>
            </div>
          </li>
          <li>
            <span className="mono">02</span>
            <div>
              <strong>限制权限与主题</strong>
              <p>发布令牌通常只需要 publish；主题范围支持精确名称与末尾通配符，如 alerts-*。</p>
            </div>
          </li>
          <li>
            <span className="mono">03</span>
            <div>
              <strong>复制示例并撤销旧令牌</strong>
              <p>创建后立刻复制 Apprise 或 curl 配置；应用下线时可随时撤销，撤销即刻生效。</p>
            </div>
          </li>
        </ol>
      </section>

      {status === "error" ? (
        <InlineError message={error} onRetry={() => void load()} />
      ) : status === "loading" ? (
        <div className="admin-list" aria-hidden="true">
          {Array.from({ length: 3 }).map((_, index) => (
            <div key={index} className="admin-row admin-row--skeleton">
              <Skeleton width="30%" />
              <Skeleton width="58%" />
            </div>
          ))}
        </div>
      ) : tokens.length === 0 ? (
        <section className="panel empty-signal">
          <div className="signal-orbit">
            <span className="orbit orbit-a" />
            <span className="orbit orbit-b" />
            <span className="pending-core">
              <KeyIcon size={24} />
            </span>
          </div>
          <h2>还没有应用令牌</h2>
          <p>创建一个令牌后，可以用 Apprise、curl 或自己的脚本向传言发布消息。</p>
          <div className="empty-actions">
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              创建第一个令牌
            </button>
          </div>
        </section>
      ) : (
        <>
          <div className="list-section-head">
            <h2>应用令牌</h2>
            <span className="mono">{activeTokens.length} 个有效 · {tokens.length - activeTokens.length} 个已撤销</span>
          </div>
          <div className="admin-list">
            {tokens.map((token) => (
              <article className={`panel token-card${token.revoked_at ? " is-revoked" : ""}`} key={token.id}>
                <div className="token-main">
                  <span className="token-icon" aria-hidden="true">
                    <KeyIcon size={18} />
                  </span>
                  <div className="token-copy">
                    <div className="token-title">
                      <h3>{token.name}</h3>
                      {token.is_admin ? (
                        <span className="badge badge-signal">管理员</span>
                      ) : token.revoked_at ? (
                        <span className="badge status-badge is-dead">已撤销</span>
                      ) : (
                        <span className="badge status-badge is-success">有效</span>
                      )}
                    </div>
                    <span className="mono token-prefix">{token.prefix}…</span>
                    <div className="token-meta">
                      <div className="permission-chips">
                        {token.permissions.map((permission) => (
                          <span key={permission} className="chip mono">
                            {permission}
                          </span>
                        ))}
                        {token.topic_patterns.map((pattern) => (
                          <span key={pattern} className="chip mono chip-pattern">
                            {pattern}
                          </span>
                        ))}
                      </div>
                      <span className="meta-inline">
                        创建于 {formatAbsolute(token.created_at)}
                      </span>
                      <span className="meta-inline">
                        最近使用 {token.last_used_at ? formatRelative(token.last_used_at) : "从未使用"}
                      </span>
                    </div>
                  </div>
                </div>
                <div className="token-actions">
                  <button
                    type="button"
                    className="btn btn-danger-ghost"
                    onClick={() => setRevokeTarget(token)}
                    disabled={token.is_admin || Boolean(token.revoked_at)}
                  >
                    <TrashIcon size={15} />
                    撤销
                  </button>
                </div>
              </article>
            ))}
          </div>
        </>
      )}

      <Dialog
        open={createOpen}
        eyebrow="NEW TOKEN"
        title="创建应用令牌"
        description="秘密只会显示一次；关闭后无法再次查看，只能撤销后重新创建。"
        onClose={() => (creating ? undefined : setCreateOpen(false))}
        footer={
          <>
            <button type="button" className="btn btn-secondary" onClick={() => setCreateOpen(false)} disabled={creating}>
              取消
            </button>
            <button type="button" className="btn btn-primary" onClick={() => void handleCreate()} disabled={creating}>
              {creating ? "创建中…" : "创建令牌"}
            </button>
          </>
        }
      >
        <div className="form-grid">
          <label className="field">
            <span className="field-label">应用名称</span>
            <input
              className="input"
              value={form.name}
              maxLength={64}
              placeholder="例如：CI 构建通知"
              onChange={(event) => setForm((current) => ({ ...current, name: event.target.value }))}
            />
          </label>
          <div className="field">
            <span className="field-label">权限</span>
            <div className="choice-grid">
              {permissionOptions.map((option) => (
                <label
                  key={option.value}
                  className={`choice${form.permissions.includes(option.value) ? " is-selected" : ""}`}
                >
                  <input
                    type="checkbox"
                    checked={form.permissions.includes(option.value)}
                    onChange={() => togglePermission(option.value)}
                  />
                  <span>
                    <strong>{option.label}</strong>
                    <small>{option.hint}</small>
                  </span>
                </label>
              ))}
            </div>
          </div>
          <label className="field">
            <span className="field-label">主题范围</span>
            <input
              className="input"
              value={form.patterns}
              placeholder="alerts-* 或 demo"
              onChange={(event) => setForm((current) => ({ ...current, patterns: event.target.value }))}
            />
            <span className="field-hint">
              空格或逗号分隔；支持精确名称与末尾通配符，如 alerts-*。发布示例使用的主题必须位于范围内。
            </span>
          </label>
          <label className="field">
            <span className="field-label">示例主题</span>
            <input
              className="input"
              list="chuanyan-topic-options"
              value={form.exampleTopic}
              placeholder="demo"
              onChange={(event) => setForm((current) => ({ ...current, exampleTopic: event.target.value }))}
            />
            <datalist id="chuanyan-topic-options">
              {topics.map((topic) => (
                <option key={topic.name} value={topic.name} />
              ))}
            </datalist>
            <span className="field-hint">仅用于生成创建后的可复制示例，不会额外授权。</span>
          </label>
          {form.permissions.length > 0 && !form.permissions.includes("publish") && (
            <p className="form-notice">
              <ShieldIcon size={15} />
              该令牌没有 publish 权限，创建后的发布示例会被服务拒绝，订阅示例仍然可用。
            </p>
          )}
          {formError && <p className="form-error">{formError}</p>}
        </div>
      </Dialog>

      <Dialog
        open={Boolean(secret)}
        eyebrow="ONE-TIME SECRET"
        title="保存令牌秘密"
        description="关闭此窗口后将无法再次查看完整令牌。请把它存进应用配置或密码管理器。"
        onClose={() => setConfirmCloseSecret(true)}
        footer={
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => {
              setSecret(null);
              setSampleTopic("");
            }}
          >
            我已保存，关闭
          </button>
        }
      >
        {secret && samples && (
          <div className="secret-body">
            <div className="secret-value">
              <code className="mono">{secret.token}</code>
              <button
                type="button"
                className="btn btn-secondary"
                onClick={() => void handleCopy(secret.token, "令牌")}
              >
                <CopyIcon size={15} />
                复制令牌
              </button>
            </div>
            <p className="form-notice">
              <ShieldIcon size={15} />
              任何持有该令牌的人都能以「{secret.name}」的身份行动。泄露时请到列表撤销。
            </p>

            <div className="sample-head">
              <span className="mono eyebrow">READY-TO-USE</span>
              <label className="sample-topic">
                <span>示例主题</span>
                <input
                  className="input"
                  list="chuanyan-topic-options"
                  value={sampleTopic}
                  onChange={(event) => setSampleTopic(event.target.value)}
                />
              </label>
            </div>
            <div className="segmented sample-tabs" role="tablist" aria-label="接入示例">
              {sampleTabs.map((tab) => (
                <button
                  key={tab.value}
                  type="button"
                  role="tab"
                  aria-selected={sampleTab === tab.value}
                  className={`segment${sampleTab === tab.value ? " is-active" : ""}`}
                  onClick={() => setSampleTab(tab.value)}
                  title={tab.hint}
                >
                  {tab.label}
                </button>
              ))}
            </div>
            <div className="sample-block">
              <pre className="command-block">{samples[sampleTab]}</pre>
              <button
                type="button"
                className="btn btn-secondary sample-copy"
                onClick={() => void handleCopy(samples[sampleTab], "示例")}
              >
                <CopyIcon size={15} />
                复制示例
              </button>
            </div>
            <p className="field-hint">
              示例中的地址来自当前访问的站点；反向代理部署时请确认对外地址与认证方式一致。
            </p>
          </div>
        )}
      </Dialog>

      <ConfirmDialog
        open={Boolean(revokeTarget)}
        eyebrow="REVOKE TOKEN"
        title={`撤销「${revokeTarget?.name ?? ""}」？`}
        description="撤销后使用该令牌的应用会立即收到 401，需要重新创建令牌并更新配置。此操作不可恢复。"
        confirmLabel="撤销令牌"
        danger
        busy={revoking}
        onCancel={() => setRevokeTarget(null)}
        onConfirm={() => void handleRevoke()}
      />

      <ConfirmDialog
        open={confirmCloseSecret}
        title="关闭后无法再次查看"
        description="完整令牌只显示这一次。确认已复制或保存到应用配置后再关闭。"
        confirmLabel="仍然关闭"
        danger
        onCancel={() => setConfirmCloseSecret(false)}
        onConfirm={() => {
          setConfirmCloseSecret(false);
          setSecret(null);
          setSampleTopic("");
        }}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
