import { useCallback, useEffect, useMemo, useState } from "react";

import {
  createRule,
  deleteRule,
  listRules,
  listTopics,
  testRuleMatch,
  testRuleTarget,
  updateRule,
} from "../api/admin";
import type { Rule, RulePayload, RuleTestMatch, TopicSummary } from "../api/types";
import { ConfirmDialog, Dialog } from "../components/Dialog";
import { InlineError, Skeleton } from "../components/Feedback";
import {
  BranchIcon,
  CopyIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RefreshIcon,
  TrashIcon,
} from "../components/Icons";
import { PageHeader } from "../components/PageHeader";
import { ToastViewport, useToast } from "../components/Toast";
import { notifyWorkspace } from "../hooks/useEventStream";
import { formatRelative } from "../lib/format";

const methodOptions = ["POST", "PUT", "PATCH", "GET", "DELETE"];

const mask = "******";

interface HeaderRow {
  key: string;
  name: string;
  value: string;
  masked: boolean;
}

interface RuleForm {
  id?: number;
  name: string;
  enabled: boolean;
  sourcePattern: string;
  minPriority: number;
  tags: string;
  actionType: "webhook" | "topic";
  targetTopic: string;
  webhookUrl: string;
  method: string;
  headerRows: HeaderRow[];
  headersBaseline: string;
  clearHeaders: boolean;
  signingSecret: string;
  clearSigningSecret: boolean;
  signingConfigured: boolean;
}

function formFromRule(rule: Rule): RuleForm {
  const rows = Object.entries(rule.headers ?? {}).map(([name, value], index) => ({
    key: `masked-${index}-${name}`,
    name,
    value: value || mask,
    masked: true,
  }));
  return {
    id: rule.id,
    name: rule.name,
    enabled: rule.enabled,
    sourcePattern: rule.source_pattern,
    minPriority: rule.min_priority,
    tags: rule.required_tags.join(", "),
    actionType: rule.action_type,
    targetTopic: rule.target_topic ?? "",
    webhookUrl: rule.webhook_url ?? "",
    method: rule.method || "POST",
    headerRows: rows,
    headersBaseline: JSON.stringify(rows.map((row) => [row.name, row.value])),
    clearHeaders: false,
    signingSecret: "",
    clearSigningSecret: false,
    signingConfigured: rule.signing_configured,
  };
}

function emptyForm(sourcePattern = "*"): RuleForm {  return {
    name: "",
    enabled: true,
    sourcePattern,
    minPriority: 1,
    tags: "",
    actionType: "webhook",
    targetTopic: "",
    webhookUrl: "",
    method: "POST",
    headerRows: [],
    headersBaseline: "[]",
    clearHeaders: false,
    signingSecret: "",
    clearSigningSecret: false,
    signingConfigured: false,
  };
}

function parseTags(value: string): string[] {
  return value
    .split(/[\s,，]+/)
    .map((item) => item.trim())
    .filter(Boolean);
}

function ruleSummary(rule: Rule): string {
  if (rule.action_type === "topic") return `转发到主题 #${rule.target_topic}`;
  return `${rule.method || "POST"} ${rule.webhook_url}`;
}

export function RulesPage() {
  const { toast, push } = useToast();
  const [rules, setRules] = useState<Rule[]>([]);
  const [topics, setTopics] = useState<TopicSummary[]>([]);
  const [status, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const [error, setError] = useState("");
  const [editorOpen, setEditorOpen] = useState(false);
  const [form, setForm] = useState<RuleForm>(() => emptyForm());
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<Rule | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [busyTarget, setBusyTarget] = useState<number | null>(null);
  const [testTargetRule, setTestTargetRule] = useState<Rule | null>(null);
  const [testForm, setTestForm] = useState({ topic: "", priority: 3, tags: "" });
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<RuleTestMatch | null>(null);
  const [testError, setTestError] = useState("");

  const load = useCallback(async (silent = false) => {
    if (!silent) setStatus((current) => (current === "ready" ? current : "loading"));
    try {
      const [ruleData, topicData] = await Promise.all([listRules(), listTopics()]);
      setRules(ruleData.rules);
      setTopics(topicData.topics);
      setStatus("ready");
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "读取规则失败");
      setStatus("error");
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const enabledCount = useMemo(() => rules.filter((rule) => rule.enabled).length, [rules]);

  const openCreate = () => {
    setForm(emptyForm());
    setFormError("");
    setEditorOpen(true);
  };

  const openEdit = (rule: Rule) => {
    setForm(formFromRule(rule));
    setFormError("");
    setEditorOpen(true);
  };

  const patchForm = (patch: Partial<RuleForm>) => {
    setForm((current) => ({ ...current, ...patch }));
  };

  const headersDirty = useMemo(() => {
    if (form.clearHeaders) return form.headerRows.length > 0;
    return JSON.stringify(form.headerRows.map((row) => [row.name, row.value])) !== form.headersBaseline;
  }, [form.clearHeaders, form.headerRows, form.headersBaseline]);

  const addHeader = () => {
    setForm((current) => ({
      ...current,
      headerRows: [
        ...current.headerRows,
        { key: `new-${Date.now()}-${current.headerRows.length}`, name: "", value: "", masked: false },
      ],
    }));
  };

  const updateHeader = (key: string, patch: Partial<HeaderRow>) => {
    setForm((current) => ({
      ...current,
      headerRows: current.headerRows.map((row) => (row.key === key ? { ...row, ...patch } : row)),
    }));
  };

  const removeHeader = (key: string) => {
    setForm((current) => ({ ...current, headerRows: current.headerRows.filter((row) => row.key !== key) }));
  };

  const buildPayload = (source: RuleForm, enabled: boolean): RulePayload | string => {
    const name = source.name.trim();
    if (!name) return "请填写规则名称";
    const sourcePattern = source.sourcePattern.trim();
    if (!sourcePattern) return "请填写来源主题模式";
    const payload: RulePayload = {
      name,
      enabled,
      source_pattern: sourcePattern,
      min_priority: source.minPriority,
      required_tags: parseTags(source.tags),
      action_type: source.actionType,
    };
    if (source.actionType === "topic") {
      const target = source.targetTopic.trim();
      if (!target) return "请填写目标主题";
      payload.target_topic = target;
    } else {
      const url = source.webhookUrl.trim();
      if (!url) return "请填写 Webhook 地址";
      payload.webhook_url = url;
      payload.method = source.method;
    }

    if (source.actionType === "webhook") {
      const secret = source.signingSecret.trim();
      if (source.clearSigningSecret) {
        payload.signing_secret = "";
      } else if (secret) {
        payload.signing_secret = secret;
      } else {
        payload.signing_secret = null;
      }
      const dirty =
        source.clearHeaders ||
        JSON.stringify(source.headerRows.map((row) => [row.name, row.value])) !== source.headersBaseline;
      if (!dirty) {
        payload.headers = null;
      } else if (source.clearHeaders || source.headerRows.length === 0) {
        payload.headers = {};
      } else {
        const headers: Record<string, string> = {};
        for (const row of source.headerRows) {
          const headerName = row.name.trim();
          if (!headerName) return "自定义请求头名称不能为空";
          if (!row.value || row.value === mask) {
            return `请求头 ${headerName} 的值需要重新填写，已加密的值无法回显`;
          }
          headers[headerName] = row.value;
        }
        payload.headers = headers;
      }
    }
    return payload;
  };

  const handleSave = async () => {
    const result = buildPayload(form, form.enabled);
    if (typeof result === "string") {
      setFormError(result);
      return;
    }
    setSaving(true);
    setFormError("");
    try {
      if (form.id === undefined) await createRule(result);
      else await updateRule(form.id, result);
      setEditorOpen(false);
      push(form.id === undefined ? "规则已创建" : "规则已保存", "success");
      await load(true);
      notifyWorkspace();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "保存规则失败");
    } finally {
      setSaving(false);
    }
  };

  const handleToggle = async (rule: Rule) => {
    const result = buildPayload(formFromRule(rule), !rule.enabled);
    if (typeof result === "string") {
      push(result, "danger");
      return;
    }
    setBusyTarget(rule.id);
    try {
      const updated = await updateRule(rule.id, result);
      setRules((current) => current.map((item) => (item.id === updated.id ? updated : item)));
      push(updated.enabled ? "规则已启用" : "规则已停用", "success");
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : "切换规则状态失败", "danger");
    } finally {
      setBusyTarget(null);
    }
  };

  const handleTargetTest = async (rule: Rule) => {
    setBusyTarget(rule.id);
    try {
      const result = await testRuleTarget(rule.id);
      if (result.success) {
        push(
          `目标测试成功${result.status_code ? ` · HTTP ${result.status_code}` : ""}`,
          "success",
        );
      } else {
        push(
          `目标测试失败${result.status_code ? ` · HTTP ${result.status_code}` : ""}${result.error ? ` · ${result.error}` : ""}`,
          "danger",
        );
      }
      await load(true);
    } catch (err) {
      push(err instanceof Error ? err.message : "目标测试失败", "danger");
    } finally {
      setBusyTarget(null);
    }
  };

  const openTestMatch = (rule: Rule) => {
    setTestTargetRule(rule);
    setTestForm({ topic: topics[0]?.name ?? "", priority: 3, tags: "" });
    setTestResult(null);
    setTestError("");
  };

  const handleTestMatch = async () => {
    if (!testTargetRule) return;
    if (!testForm.topic.trim()) {
      setTestError("请填写用于测试的主题");
      return;
    }
    setTesting(true);
    setTestError("");
    try {
      const result = await testRuleMatch(testTargetRule.id, {
        topic: testForm.topic.trim(),
        priority: testForm.priority,
        tags: parseTags(testForm.tags),
      });
      setTestResult(result);
    } catch (err) {
      setTestError(err instanceof Error ? err.message : "测试匹配失败");
    } finally {
      setTesting(false);
    }
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await deleteRule(deleteTarget.id);
      push(`已删除规则「${deleteTarget.name}」`, "success");
      setDeleteTarget(null);
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : "删除规则失败", "danger");
    } finally {
      setDeleting(false);
    }
  };

  return (
    <div className="page">
      <PageHeader
        kicker="RULES"
        title="规则"
        description="让一条消息跨过应用边界：匹配来源、优先级与标签，然后转发到主题或调用 Webhook。"
        actions={
          <>
            <button type="button" className="btn btn-secondary" onClick={() => void load()} disabled={status === "loading"}>
              <RefreshIcon size={16} />
              刷新
            </button>
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              <PlusIcon size={16} />
              新建规则
            </button>
          </>
        }
      />

      <div className="stat-grid stat-grid--3">
        <div className="stat-card">
          <span className="mono stat-label">RULES</span>
          <span className="stat-value">{rules.length}</span>
          <span className="stat-hint">全部转发规则</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">ENABLED</span>
          <span className="stat-value">{enabledCount}</span>
          <span className="stat-hint">正在监听来源消息</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">WEBHOOK</span>
          <span className="stat-value">{rules.filter((rule) => rule.action_type === "webhook").length}</span>
          <span className="stat-hint">调用外部服务</span>
        </div>
      </div>

      {status === "error" ? (
        <InlineError message={error} onRetry={() => void load()} />
      ) : status === "loading" ? (
        <div className="admin-list" aria-hidden="true">
          {Array.from({ length: 3 }).map((_, index) => (
            <div key={index} className="admin-row admin-row--skeleton">
              <Skeleton width="36%" />
              <Skeleton width="60%" />
            </div>
          ))}
        </div>
      ) : rules.length === 0 ? (
        <section className="panel empty-signal">
          <div className="signal-orbit">
            <span className="orbit orbit-a" />
            <span className="orbit orbit-b" />
            <span className="pending-core">
              <BranchIcon size={24} />
            </span>
          </div>
          <h2>还没有转发规则</h2>
          <p>创建一条规则，把某个主题的信号复制到另一个主题，或推送到你的 Webhook。</p>
          <div className="empty-actions">
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              新建第一条规则
            </button>
          </div>
        </section>
      ) : (
        <div className="admin-list">
          {rules.map((rule) => (
            <article className={`panel rule-card${rule.enabled ? "" : " is-disabled"}`} key={rule.id}>
              <div className="rule-main">
                <div className="rule-title">
                  <span className={`status-dot${rule.enabled ? " is-live" : ""}`} />
                  <h3>{rule.name}</h3>
                  <span className={`badge status-badge ${rule.enabled ? "is-success" : "is-idle"}`}>
                    {rule.enabled ? "已启用" : "已停用"}
                  </span>
                  <span className={`chip mono action-chip is-${rule.action_type}`}>
                    {rule.action_type === "topic" ? "TOPIC" : "WEBHOOK"}
                  </span>
                </div>
                <p className="rule-flow">
                  <span className="mono">{rule.source_pattern}</span>
                  <CopyIcon size={14} />
                  <span className="mono">{rule.action_type === "topic" ? `#${rule.target_topic}` : ruleSummary(rule)}</span>
                </p>
                <div className="rule-meta">
                  <span className="meta-inline">最低优先级 P{rule.min_priority}</span>
                  {rule.required_tags.length > 0 ? (
                    rule.required_tags.map((tag) => (
                      <span key={tag} className="tag-chip">
                        {tag}
                      </span>
                    ))
                  ) : (
                    <span className="meta-inline">不限标签</span>
                  )}
                  {rule.headers_configured && <span className="chip mono">敏感头已加密</span>}
                  <span className="meta-inline">更新于 {formatRelative(rule.updated_at)}</span>
                </div>
              </div>
              <div className="rule-actions">
                <label className="switch" title={rule.enabled ? "停用规则" : "启用规则"}>
                  <input
                    type="checkbox"
                    checked={rule.enabled}
                    disabled={busyTarget === rule.id}
                    onChange={() => void handleToggle(rule)}
                  />
                  <span className="switch-track" aria-hidden="true">
                    <span className="switch-thumb" />
                  </span>
                  <span className="switch-label">{rule.enabled ? "启用" : "停用"}</span>
                </label>
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => openTestMatch(rule)}>
                  测试匹配
                </button>
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => void handleTargetTest(rule)}
                  disabled={busyTarget === rule.id}
                >
                  <PlayIcon size={14} />
                  测试目标
                </button>
                <button type="button" className="icon-button" onClick={() => openEdit(rule)} aria-label="编辑规则" title="编辑规则">
                  <PencilIcon size={16} />
                </button>
                <button
                  type="button"
                  className="icon-button icon-danger"
                  onClick={() => setDeleteTarget(rule)}
                  aria-label="删除规则"
                  title="删除规则"
                >
                  <TrashIcon size={16} />
                </button>
              </div>
            </article>
          ))}
        </div>
      )}

      <Dialog
        open={editorOpen}
        eyebrow={form.id === undefined ? "NEW RULE" : "EDIT RULE"}
        title={form.id === undefined ? "新建转发规则" : `编辑 · ${form.name || "规则"}`}
        description="规则在消息提交后异步执行，不会拖慢发布响应。"
        onClose={() => (saving ? undefined : setEditorOpen(false))}
        footer={
          <>
            <button type="button" className="btn btn-secondary" onClick={() => setEditorOpen(false)} disabled={saving}>
              取消
            </button>
            <button type="button" className="btn btn-primary" onClick={() => void handleSave()} disabled={saving}>
              {saving ? "保存中…" : form.id === undefined ? "创建规则" : "保存规则"}
            </button>
          </>
        }
      >
        <div className="form-grid">
          <div className="form-row">
            <label className="field">
              <span className="field-label">规则名称</span>
              <input
                className="input"
                value={form.name}
                maxLength={64}
                placeholder="例如：构建失败告警"
                onChange={(event) => patchForm({ name: event.target.value })}
              />
            </label>
            <label className="checkbox-field rule-enabled-field">
              <input
                type="checkbox"
                checked={form.enabled}
                onChange={(event) => patchForm({ enabled: event.target.checked })}
              />
              创建后立即启用
            </label>
          </div>

          <div className="form-row">
            <label className="field">
              <span className="field-label">来源主题模式</span>
              <input
                className="input"
                value={form.sourcePattern}
                placeholder="alerts-* 或 service-build"
                onChange={(event) => patchForm({ sourcePattern: event.target.value })}
              />
              <span className="field-hint">支持精确名称或末尾通配符，如 alerts-*。</span>
            </label>
            <label className="field">
              <span className="field-label">最低优先级</span>
              <select
                className="input"
                value={form.minPriority}
                onChange={(event) => patchForm({ minPriority: Number(event.target.value) })}
              >
                {[1, 2, 3, 4, 5].map((value) => (
                  <option key={value} value={value}>
                    P{value} 及以上
                  </option>
                ))}
              </select>
            </label>
          </div>

          <label className="field">
            <span className="field-label">必需标签</span>
            <input
              className="input"
              value={form.tags}
              placeholder="deploy, critical（留空表示不限制）"
              onChange={(event) => patchForm({ tags: event.target.value })}
            />
            <span className="field-hint">多个标签之间是 AND 关系，必须全部命中。</span>
          </label>

          <div className="field">
            <span className="field-label">去向</span>
            <div className="segmented" role="tablist" aria-label="规则动作类型">
              <button
                type="button"
                role="tab"
                aria-selected={form.actionType === "webhook"}
                className={`segment${form.actionType === "webhook" ? " is-active" : ""}`}
                onClick={() => patchForm({ actionType: "webhook" })}
              >
                调用 Webhook
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={form.actionType === "topic"}
                className={`segment${form.actionType === "topic" ? " is-active" : ""}`}
                onClick={() => patchForm({ actionType: "topic" })}
              >
                转发到主题
              </button>
            </div>
          </div>

          {form.actionType === "topic" ? (
            <label className="field">
              <span className="field-label">目标主题</span>
              <input
                className="input"
                list="chuanyan-rule-topics"
                value={form.targetTopic}
                placeholder="mirror-builds"
                onChange={(event) => patchForm({ targetTopic: event.target.value })}
              />
              <datalist id="chuanyan-rule-topics">
                {topics.map((topic) => (
                  <option key={topic.name} value={topic.name} />
                ))}
              </datalist>
            </label>
          ) : (
            <>
              <div className="form-row rule-webhook-row">
                <label className="field">
                  <span className="field-label">Webhook 地址</span>
                  <input
                    className="input"
                    value={form.webhookUrl}
                    placeholder="https://example.com/hooks/chuanyan"
                    onChange={(event) => patchForm({ webhookUrl: event.target.value })}
                  />
                </label>
                <label className="field">
                  <span className="field-label">方法</span>
                  <select
                    className="input"
                    value={form.method}
                    onChange={(event) => patchForm({ method: event.target.value })}
                  >
                    {methodOptions.map((method) => (
                      <option key={method} value={method}>
                        {method}
                      </option>
                    ))}
                  </select>
                </label>
              </div>

              <div className="field">
                <div className="header-head">
                  <span className="field-label">自定义请求头</span>
                  <button type="button" className="text-button" onClick={addHeader}>
                    <PlusIcon size={14} />
                    添加请求头
                  </button>
                </div>
                {form.headerRows.length === 0 ? (
                  <p className="field-hint">没有自定义请求头。Content-Type 等保留头由服务端设置。</p>
                ) : (
                  <div className="header-rows">
                    {form.headerRows.map((row) => (
                      <div className="header-row" key={row.key}>
                        <input
                          className="input"
                          value={row.name}
                          placeholder="Authorization"
                          aria-label="请求头名称"
                          onChange={(event) => updateHeader(row.key, { name: event.target.value })}
                        />
                        <input
                          className="input"
                          value={row.value}
                          placeholder={row.masked ? "重新填写以替换" : "值"}
                          aria-label={`${row.name || "请求头"}的值`}
                          onChange={(event) =>
                            updateHeader(row.key, { value: event.target.value, masked: false })
                          }
                        />
                        <button
                          type="button"
                          className="icon-button icon-danger"
                          onClick={() => removeHeader(row.key)}
                          aria-label="删除请求头"
                        >
                          <TrashIcon size={15} />
                        </button>
                      </div>
                    ))}
                  </div>
                )}
                {form.headerRows.some((row) => row.masked) && (
                  <p className="form-notice">
                    <CopyIcon size={15} />
                    已加密的请求头只回显名称。修改请求头时，需要重新填写这些值；保持列表不变则沿用原值。
                  </p>
                )}
                {form.headerRows.length > 0 && (
                  <label className="checkbox-field">
                    <input
                      type="checkbox"
                      checked={form.clearHeaders}
                      onChange={(event) => patchForm({ clearHeaders: event.target.checked })}
                    />
                    保存时清空全部自定义请求头
                  </label>
                )}
                {headersDirty && <span className="field-hint">保存时会替换请求头集合。</span>}
              </div>

              <div className="field">
                <span className="field-label">出站签名密钥（HMAC-SHA256）</span>
                <input
                  className="input"
                  type="text"
                  value={form.signingSecret}
                  placeholder={form.signingConfigured ? "留空保持原密钥，输入则替换" : "16-256 个字符，留空则不签名"}
                  aria-label="出站签名密钥"
                  onChange={(event) => patchForm({ signingSecret: event.target.value, clearSigningSecret: false })}
                />
                <span className="field-hint">
                  设置后 Webhook 请求会附带 X-Chuanyan-Timestamp 与 X-Chuanyan-Signature；
                  密钥加密存储，不会回显。
                </span>
                {form.signingConfigured && (
                  <label className="checkbox-field">
                    <input
                      type="checkbox"
                      checked={form.clearSigningSecret}
                      onChange={(event) =>
                        patchForm({ clearSigningSecret: event.target.checked, signingSecret: "" })
                      }
                    />
                    保存时清除签名密钥（停止签名）
                  </label>
                )}
              </div>
            </>
          )}

          {formError && <p className="form-error">{formError}</p>}
        </div>
      </Dialog>

      <Dialog
        open={Boolean(testTargetRule)}
        eyebrow="TEST MATCH"
        title={`测试匹配 · ${testTargetRule?.name ?? ""}`}
        description="用一个候选消息检查条件是否命中；不会真的投递。"
        onClose={() => setTestTargetRule(null)}
        size="sm"
        footer={
          <>
            <button type="button" className="btn btn-secondary" onClick={() => setTestTargetRule(null)}>
              关闭
            </button>
            <button type="button" className="btn btn-primary" onClick={() => void handleTestMatch()} disabled={testing}>
              {testing ? "测试中…" : "开始测试"}
            </button>
          </>
        }
      >
        <div className="form-grid">
          <label className="field">
            <span className="field-label">候选主题</span>
            <input
              className="input"
              list="chuanyan-rule-topics"
              value={testForm.topic}
              placeholder="service-build"
              onChange={(event) => setTestForm((current) => ({ ...current, topic: event.target.value }))}
            />
          </label>
          <div className="form-row">
            <label className="field">
              <span className="field-label">优先级</span>
              <select
                className="input"
                value={testForm.priority}
                onChange={(event) =>
                  setTestForm((current) => ({ ...current, priority: Number(event.target.value) }))
                }
              >
                {[1, 2, 3, 4, 5].map((value) => (
                  <option key={value} value={value}>
                    P{value}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span className="field-label">标签</span>
              <input
                className="input"
                value={testForm.tags}
                placeholder="deploy, critical"
                onChange={(event) => setTestForm((current) => ({ ...current, tags: event.target.value }))}
              />
            </label>
          </div>
          {testResult && (
            <div className={`test-result${testResult.matched ? " is-matched" : " is-missed"}`}>
              <strong>{testResult.matched ? "条件命中" : "条件未命中"}</strong>
              <p>{testResult.reason || "服务端未返回原因"}</p>
            </div>
          )}
          {testError && <p className="form-error">{testError}</p>}
        </div>
      </Dialog>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        eyebrow="DELETE RULE"
        title={`删除「${deleteTarget?.name ?? ""}」？`}
        description="删除后不再匹配新消息，已有投递记录会保留用于排查。此操作不可撤销。"
        confirmLabel="删除规则"
        danger
        busy={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleDelete()}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
