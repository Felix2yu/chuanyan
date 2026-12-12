import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";

import { getMaintenance, getSettings, rotateAdminToken, updateSettings } from "../api/admin";
import type { MaintenanceInfo, RuntimeSettings } from "../api/types";
import { useAuth } from "../auth/AuthProvider";
import {
  ArrowRightIcon,
  BranchIcon,
  CheckIcon,
  ClockIcon,
  KeyIcon,
  LogOutIcon,
  RefreshIcon,
  SendIcon,
  WifiIcon,
  WifiOffIcon,
} from "../components/Icons";
import { ConfirmDialog, Dialog } from "../components/Dialog";
import { PageHeader } from "../components/PageHeader";
import { AppearancePanel } from "../components/ThemeControls";
import { ToastViewport, useToast } from "../components/Toast";
import { isArrivalNotifyEnabled, setArrivalNotifyEnabled } from "../hooks/useArrivalNotify";
import { useEventStream } from "../hooks/useEventStream";
import { useWorkspace, type HealthStatus } from "../hooks/useWorkspace";
import { formatAbsolute, formatBytes, formatDuration, formatNumber, formatRelative } from "../lib/format";

const healthCopy: Record<HealthStatus, { label: string; detail: string }> = {
  checking: { label: "正在检查", detail: "正在确认本机服务是否可用。" },
  online: { label: "服务在线", detail: "/healthz 正常响应，实时连接会持续保持。" },
  offline: { label: "连接中断", detail: "暂时无法连接服务，请检查进程或反向代理。" },
};

type RetentionMode = "forever" | "duration";
type DurationUnit = "minute" | "hour" | "day";

const unitSeconds: Record<DurationUnit, number> = {
  minute: 60,
  hour: 3600,
  day: 86400,
};

function splitDuration(seconds: number): { value: number; unit: DurationUnit } {
  if (seconds > 0 && seconds % 86400 === 0) return { value: seconds / 86400, unit: "day" };
  if (seconds > 0 && seconds % 3600 === 0) return { value: seconds / 3600, unit: "hour" };
  return { value: Math.max(1, Math.round(seconds / 60)), unit: "minute" };
}

export function SettingsPage() {
  const { user, logout } = useAuth();
  const { overview, health, refreshOverview } = useWorkspace();
  const { toast, push } = useToast();
  const [settings, setSettings] = useState<RuntimeSettings | null>(null);
  const [maintenance, setMaintenance] = useState<MaintenanceInfo | null>(null);
  const [runtimeError, setRuntimeError] = useState("");
  const [runtimeLoading, setRuntimeLoading] = useState(true);
  const [retentionMode, setRetentionMode] = useState<RetentionMode>("duration");
  const [retentionValue, setRetentionValue] = useState(7);
  const [retentionUnit, setRetentionUnit] = useState<DurationUnit>("day");
  const [retentionTouched, setRetentionTouched] = useState(false);
  const [saving, setSaving] = useState(false);
  const [confirmRetention, setConfirmRetention] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [rotatedToken, setRotatedToken] = useState<string | null>(null);
  const [arrivalNotify, setArrivalNotify] = useState(() => isArrivalNotifyEnabled());

  const data = overview.data;
  const healthInfo = healthCopy[health];
  const initial = user?.name?.trim().slice(0, 1).toUpperCase() || "传";
  const permissions = user?.permissions?.length ? user.permissions : ["admin"];

  const loadRuntime = useCallback(async (silent = false) => {
    if (!silent) setRuntimeLoading(true);
    try {
      const [settingsData, maintenanceData] = await Promise.all([getSettings(), getMaintenance()]);
      setSettings(settingsData);
      setMaintenance(maintenanceData);
      setRuntimeError("");
    } catch (err) {
      setRuntimeError(err instanceof Error ? err.message : "读取运行设置失败");
    } finally {
      setRuntimeLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadRuntime();
    const handleFocus = () => void loadRuntime(true);
    window.addEventListener("focus", handleFocus);
    return () => window.removeEventListener("focus", handleFocus);
  }, [loadRuntime]);

  useEventStream({
    onEvent: () => void loadRuntime(true),
  });

  useEffect(() => {
    if (!settings || retentionTouched) return;
    const split = splitDuration(settings.retention_seconds);
    setRetentionMode(settings.retention_seconds > 0 ? "duration" : "forever");
    setRetentionValue(settings.retention_seconds > 0 ? split.value : 7);
    setRetentionUnit(settings.retention_seconds > 0 ? split.unit : "day");
  }, [settings, retentionTouched]);

  const envItems = useMemo(() => {
    if (!settings) return [];
    return [
      {
        key: "max_message_bytes",
        label: "单条正文上限",
        env: "CHUANYAN_MAX_MESSAGE_BYTES",
        value: formatBytes(settings.max_message_bytes),
      },
      {
        key: "max_attachment_bytes",
        label: "单个附件上限",
        env: "CHUANYAN_MAX_ATTACHMENT_BYTES",
        value: formatBytes(settings.max_attachment_bytes),
      },
      {
        key: "max_total_attachment_bytes",
        label: "附件总占用上限",
        env: "CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES",
        value:
          settings.max_total_attachment_bytes > 0
            ? formatBytes(settings.max_total_attachment_bytes)
            : "不限",
      },
      {
        key: "cleanup_interval_seconds",
        label: "清理间隔",
        env: "CHUANYAN_CLEANUP_INTERVAL",
        value: formatDuration(settings.cleanup_interval_seconds),
      },
    ];
  }, [settings]);

  const usagePercent = useMemo(() => {
    if (!maintenance || maintenance.max_total_attachment_bytes <= 0) return null;
    return Math.min(
      100,
      Math.round((maintenance.attachment_bytes / maintenance.max_total_attachment_bytes) * 100),
    );
  }, [maintenance]);

  const handleSaveRetention = async () => {
    if (!settings) return;
    if (retentionMode === "duration" && (!Number.isFinite(retentionValue) || retentionValue <= 0)) {
      push("保留时长必须大于 0", "danger");
      return;
    }
    const seconds =
      retentionMode === "forever" ? 0 : Math.round(retentionValue * unitSeconds[retentionUnit]);
    setSaving(true);
    try {
      const result = await updateSettings(seconds);
      setSettings(result.settings);
      setRetentionTouched(false);
      push(`全局保留已更新，重新计算 ${formatNumber(result.updated_messages)} 条消息`, "success");
      window.dispatchEvent(new Event("chuanyan:refresh"));
    } catch (err) {
      push(err instanceof Error ? err.message : "保存全局保留失败", "danger");
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="page">
      <PageHeader
        kicker="SETTINGS"
        title="设置"
        description="外观、账户、运行时保留策略与服务维护状态。环境变量项只读展示，不会伪装成可写。"
      />

      <div className="settings-grid">
        <section className="panel settings-appearance">
          <div className="panel-heading">
            <span className="mono eyebrow">APPEARANCE</span>
            <h2>外观</h2>
            <p>默认跟随系统；切换后会记住选择，并在页面加载前应用。</p>
          </div>
          <AppearancePanel showHeading={false} />
          <div className="theme-preview" aria-hidden="true">
            <div className="theme-preview-head">
              <span className="mono">PREVIEW</span>
              <span className="preview-signal-dot" />
            </div>
            <h3>一条新的传言</h3>
            <p>纸面、墨色与信号色会随主题一起切换，消息密度保持不变。</p>
            <div className="preview-tags">
              <span>build</span>
              <span>priority 4</span>
              <span>刚刚</span>
            </div>
          </div>
        </section>

        <section className="panel account-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">ACCOUNT</span>
            <h2>账户</h2>
          </div>
          <div className="account-row">
            <span className="avatar avatar--lg" aria-hidden="true">
              {initial}
            </span>
            <div>
              <h3>{user?.name || "管理员"}</h3>
              <span className="mono account-role">{user?.isAdmin ? "ADMINISTRATOR" : "MEMBER"}</span>
            </div>
          </div>
          <div className="permission-chips" aria-label="权限">
            {permissions.map((permission) => (
              <span key={permission} className="chip mono">
                {permission}
              </span>
            ))}
          </div>
          {user?.topicPatterns?.length ? (
            <div className="pattern-block">
              <span className="mono eyebrow">TOPIC SCOPE</span>
              <div className="permission-chips">
                {user.topicPatterns.map((pattern) => (
                  <span key={pattern} className="chip mono">
                    {pattern}
                  </span>
                ))}
              </div>
            </div>
          ) : null}
          <label className="checkbox-field">
            <input
              type="checkbox"
              checked={arrivalNotify}
              onChange={(event) => {
                const enabled = event.target.checked;
                if (enabled && typeof Notification !== "undefined" && Notification.permission === "default") {
                  void Notification.requestPermission().then((permission) => {
                    if (permission !== "granted") {
                      push("浏览器未授予通知权限，页面隐藏时不会提醒", "danger");
                      return;
                    }
                    setArrivalNotifyEnabled(true);
                    setArrivalNotify(true);
                  });
                  return;
                }
                if (enabled && Notification?.permission !== "granted") {
                  push("浏览器未授予通知权限，页面隐藏时不会提醒", "danger");
                  return;
                }
                setArrivalNotifyEnabled(enabled);
                setArrivalNotify(enabled);
              }}
            />
            新消息到达时发送系统通知（仅页面不在前台时）
          </label>
          <div className="account-actions">
            <Link to="/tokens" className="btn btn-secondary">
              管理令牌
            </Link>
            <button type="button" className="btn btn-secondary" onClick={() => setConfirmRotate(true)} disabled={rotating}>
              <KeyIcon size={16} />
              轮换管理员令牌
            </button>
            <button type="button" className="btn btn-danger-ghost" onClick={() => void logout()}>
              <LogOutIcon size={16} />
              退出登录
            </button>
          </div>
        </section>

        <section className="panel connection-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">CONNECTION</span>
            <h2>连接</h2>
          </div>
          <div className={`health-card is-${health}`}>
            <span className="health-icon">
              {health === "offline" ? <WifiOffIcon size={20} /> : <WifiIcon size={20} />}
            </span>
            <div>
              <h3>{healthInfo.label}</h3>
              <p>{healthInfo.detail}</p>
            </div>
            <span className="status-dot" />
          </div>
          <dl className="connection-stats">
            <div>
              <dt>未读</dt>
              <dd>{data?.unread ?? "—"}</dd>
            </div>
            <div>
              <dt>消息</dt>
              <dd>{data?.messages ?? "—"}</dd>
            </div>
            <div>
              <dt>主题</dt>
              <dd>{data?.topics ?? "—"}</dd>
            </div>
            <div>
              <dt>待投递</dt>
              <dd>{data?.pending_deliveries ?? "—"}</dd>
            </div>
          </dl>
          <button type="button" className="btn btn-secondary" onClick={refreshOverview}>
            <RefreshIcon size={16} />
            刷新连接与概览
          </button>
        </section>

        <section className="panel runtime-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">RUNTIME</span>
            <h2>运行时设置</h2>
            <p>全局保留策略可以在这里修改；正文、附件上限与清理间隔来自环境变量，只读展示。</p>
          </div>

          {runtimeError && (
            <div className="inline-error" role="alert">
              <span>{runtimeError}</span>
              <button type="button" className="text-button" onClick={() => void loadRuntime()}>
                重试
              </button>
            </div>
          )}

          <div className="runtime-grid">
            <div className="retention-editor">
              <div className="retention-editor-head">
                <div>
                  <span className="mono eyebrow">GLOBAL RETENTION</span>
                  <h3>全局保留</h3>
                </div>
                <span className="badge">可写</span>
              </div>
              <div className="segmented" role="tablist" aria-label="全局保留模式">
                <button
                  type="button"
                  role="tab"
                  aria-selected={retentionMode === "forever"}
                  className={`segment${retentionMode === "forever" ? " is-active" : ""}`}
                  onClick={() => {
                    setRetentionMode("forever");
                    setRetentionTouched(true);
                  }}
                >
                  永久保留
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={retentionMode === "duration"}
                  className={`segment${retentionMode === "duration" ? " is-active" : ""}`}
                  onClick={() => {
                    setRetentionMode("duration");
                    setRetentionTouched(true);
                  }}
                >
                  指定时长
                </button>
              </div>
              {retentionMode === "duration" && (
                <div className="form-row">
                  <label className="field">
                    <span className="field-label">时长</span>
                    <input
                      className="input"
                      type="number"
                      min={1}
                      value={retentionValue}
                      onChange={(event) => {
                        setRetentionValue(Number(event.target.value));
                        setRetentionTouched(true);
                      }}
                    />
                  </label>
                  <label className="field">
                    <span className="field-label">单位</span>
                    <select
                      className="input"
                      value={retentionUnit}
                      onChange={(event) => {
                        setRetentionUnit(event.target.value as DurationUnit);
                        setRetentionTouched(true);
                      }}
                    >
                      <option value="minute">分钟</option>
                      <option value="hour">小时</option>
                      <option value="day">天</option>
                    </select>
                  </label>
                </div>
              )}
              <p className="field-hint">
                当前生效：{settings ? formatDuration(settings.retention_seconds) : "—"}。修改后会重新计算已有未钉住消息的到期时间，钉住消息始终保留。
              </p>
              <button
                type="button"
                className="btn btn-primary"
                onClick={() => setConfirmRetention(true)}
                disabled={saving || !settings || !retentionTouched}
              >
                <CheckIcon size={16} />
                {saving ? "保存中…" : "保存全局保留"}
              </button>
            </div>

            <div className="env-list">
              <div className="env-list-head">
                <span className="mono eyebrow">ENVIRONMENT</span>
                <span className="badge">只读</span>
              </div>
              {runtimeLoading && !settings ? (
                <p className="field-hint">正在读取环境配置…</p>
              ) : (
                envItems.map((item) => (
                  <div className="env-item" key={item.key}>
                    <div className="env-item-copy">
                      <strong>{item.label}</strong>
                      <span className="mono env-name">{item.env}</span>
                    </div>
                    <div className="env-item-value">
                      <span>{item.value}</span>
                      <span className="mono env-readonly">只读</span>
                    </div>
                  </div>
                ))
              )}
              <p className="field-hint">
                这些值来自启动环境变量，修改需要重启服务；页面不会提供可编辑输入框。
              </p>
            </div>
          </div>
        </section>

        <section className="panel maintenance-panel">
          <div className="panel-heading maintenance-head">
            <div>
              <span className="mono eyebrow">MAINTENANCE</span>
              <h2>维护与存储</h2>
              <p>最近一次清理结果、附件占用与健康状态，用于确认数据是否按预期回收。</p>
            </div>
            <button type="button" className="btn btn-secondary" onClick={() => void loadRuntime()} disabled={runtimeLoading}>
              <RefreshIcon size={16} />
              刷新
            </button>
          </div>

          <div className="maintenance-grid">
            <div className="maintenance-card">
              <div className="maintenance-card-head">
                <ClockIcon size={16} />
                <span>最近清理</span>
              </div>
              {maintenance?.last_cleanup ? (
                <>
                  <p className="maintenance-time">
                    {formatAbsolute(maintenance.last_cleanup.at)}
                    <span className="meta-inline"> · {formatRelative(maintenance.last_cleanup.at)}</span>
                  </p>
                  <div className="cleanup-counts">
                    <span>
                      <strong>{formatNumber(maintenance.last_cleanup.projections)}</strong>
                      <small>消息投影</small>
                    </span>
                    <span>
                      <strong>{formatNumber(maintenance.last_cleanup.events)}</strong>
                      <small>到期事件</small>
                    </span>
                    <span>
                      <strong>{formatNumber(maintenance.last_cleanup.attachments)}</strong>
                      <small>附件</small>
                    </span>
                  </div>
                </>
              ) : (
                <p className="maintenance-empty">尚未执行清理，或最近一次清理没有可回收数据。</p>
              )}
            </div>

            <div className="maintenance-card">
              <div className="maintenance-card-head">
                <SendIcon size={16} />
                <span>附件占用</span>
              </div>
              <p className="maintenance-time">
                {formatNumber(maintenance?.attachment_count ?? 0)} 个附件 ·{" "}
                {formatBytes(maintenance?.attachment_bytes ?? 0)}
              </p>
              <div className="usage-bar" aria-hidden="true">
                <span style={{ width: `${usagePercent ?? 0}%` }} />
              </div>
              <p className="field-hint">
                {usagePercent === null
                  ? "未设置总占用上限（0 表示不限）。"
                  : `已使用总配额的 ${usagePercent}%（上限 ${formatBytes(
                      maintenance?.max_total_attachment_bytes ?? 0,
                    )}）。`}
              </p>
            </div>

            <div className="maintenance-card">
              <div className="maintenance-card-head">
                {health === "offline" ? <WifiOffIcon size={16} /> : <WifiIcon size={16} />}
                <span>健康与运行信息</span>
              </div>
              <dl className="runtime-facts">
                <div>
                  <dt>健康状态</dt>
                  <dd className={`health-inline is-${health}`}>{healthInfo.label}</dd>
                </div>
                <div>
                  <dt>全局保留</dt>
                  <dd>{settings ? formatDuration(settings.retention_seconds) : "—"}</dd>
                </div>
                <div>
                  <dt>清理间隔</dt>
                  <dd>{settings ? formatDuration(settings.cleanup_interval_seconds) : "—"}</dd>
                </div>
                <div>
                  <dt>待投递</dt>
                  <dd>{data?.pending_deliveries ?? "—"}</dd>
                </div>
              </dl>
              <p className="field-hint">这里不展示令牌、请求头、文件路径或任何原始配置。</p>
            </div>
          </div>
        </section>

        <section className="panel quick-panel">
          <div className="panel-heading">
            <span className="mono eyebrow">SHORTCUTS</span>
            <h2>常用入口</h2>
          </div>
          <Link to="/tokens" className="quick-link">
            <span className="quick-icon">
              <KeyIcon size={18} />
            </span>
            <span>
              <strong>应用令牌</strong>
              <small>创建发布、订阅与管理令牌</small>
            </span>
            <ArrowRightIcon size={16} />
          </Link>
          <Link to="/rules" className="quick-link">
            <span className="quick-icon">
              <BranchIcon size={18} />
            </span>
            <span>
              <strong>跨应用规则</strong>
              <small>配置 Webhook 与主题转发</small>
            </span>
            <ArrowRightIcon size={16} />
          </Link>
          <Link to="/deliveries" className="quick-link">
            <span className="quick-icon">
              <SendIcon size={18} />
            </span>
            <span>
              <strong>投递记录</strong>
              <small>查看状态、错误摘要与重试</small>
            </span>
            <ArrowRightIcon size={16} />
          </Link>
        </section>
      </div>

      <ConfirmDialog
        open={confirmRetention}
        title="更新全局保留策略？"
        description="会立即重新计算所有未钉住消息的到期时间；早于保留窗口的消息会在下一次清理时删除。钉住消息不受影响。"
        confirmLabel="更新保留策略"
        busy={saving}
        onCancel={() => setConfirmRetention(false)}
        onConfirm={() => {
          setConfirmRetention(false);
          void handleSaveRetention();
        }}
      />

      <ConfirmDialog
        open={confirmRotate}
        title="轮换管理员令牌？"
        description="旧令牌与当前所有登录会话会立即失效。新令牌只显示一次，随后需要用新令牌重新登录。"
        confirmLabel="轮换并查看新令牌"
        danger
        busy={rotating}
        onCancel={() => setConfirmRotate(false)}
        onConfirm={() => {
          setConfirmRotate(false);
          setRotating(true);
          void rotateAdminToken()
            .then((result) => setRotatedToken(result.token))
            .catch((err) => push(err instanceof Error ? err.message : "轮换管理员令牌失败", "danger"))
            .finally(() => setRotating(false));
        }}
      />

      <Dialog
        open={Boolean(rotatedToken)}
        eyebrow="NEW ADMIN TOKEN"
        title="保存新的管理员令牌"
        description="旧令牌与全部会话已失效。保存后请用新令牌重新登录。"
        onClose={() => undefined}
      >
        <div className="secret-body">
          <div className="secret-value">
            <code className="mono">{rotatedToken}</code>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => {
                if (!rotatedToken) return;
                void navigator.clipboard.writeText(rotatedToken).then(
                  () => push("已复制", "success"),
                  () => push("复制失败，请手动选择", "danger"),
                );
              }}
            >
              复制令牌
            </button>
          </div>
          <p className="form-notice">只显示这一次。关闭后需要凭它重新登录。</p>
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => {
              setRotatedToken(null);
              void logout();
            }}
          >
            我已保存，重新登录
          </button>
        </div>
      </Dialog>

      <ToastViewport toast={toast} />
    </div>
  );
}
