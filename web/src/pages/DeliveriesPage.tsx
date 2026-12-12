import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { listDeliveries, listRules, retryDelivery } from "../api/admin";
import type { Delivery, DeliveryStatus, Rule } from "../api/types";
import { ConfirmDialog, Dialog } from "../components/Dialog";
import { InlineError, Skeleton } from "../components/Feedback";
import { AlertIcon, RefreshIcon, SendIcon } from "../components/Icons";
import { PageHeader } from "../components/PageHeader";
import { ToastViewport, useToast } from "../components/Toast";
import { useEventStream } from "../hooks/useEventStream";
import { formatAbsolute, formatNumber, formatRelative } from "../lib/format";

const statusOptions: Array<{ value: DeliveryStatus | ""; label: string }> = [
  { value: "", label: "全部" },
  { value: "pending", label: "等待" },
  { value: "retry", label: "重试" },
  { value: "success", label: "成功" },
  { value: "dead", label: "终止" },
];

const statusLabels: Record<DeliveryStatus, string> = {
  pending: "等待投递",
  retry: "等待重试",
  success: "投递成功",
  dead: "已终止",
};

export function DeliveriesPage() {
  const { toast, push } = useToast();
  const [deliveries, setDeliveries] = useState<Delivery[]>([]);
  const [rules, setRules] = useState<Rule[]>([]);
  const [status, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const [error, setError] = useState("");
  const [filter, setFilter] = useState<DeliveryStatus | "">("");
  const [ruleFilter, setRuleFilter] = useState<number | "">("");
  const [selected, setSelected] = useState<Delivery | null>(null);
  const [retrying, setRetrying] = useState<number | null>(null);
  const [pendingRetry, setPendingRetry] = useState<Delivery | null>(null);
  const alive = useRef(true);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setStatus((current) => (current === "ready" ? current : "loading"));
      try {
        const data = await listDeliveries({
          status: filter,
          rule_id: ruleFilter === "" ? undefined : ruleFilter,
          limit: 100,
        });
        if (!alive.current) return;
        setDeliveries(data.deliveries);
        setStatus("ready");
        setError("");
      } catch (err) {
        if (!alive.current) return;
        setError(err instanceof Error ? err.message : "读取投递记录失败");
        setStatus("error");
      }
    },
    [filter, ruleFilter],
  );

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    void listRules()
      .then((data) => setRules(data.rules))
      .catch(() => {
        // 规则筛选是辅助信息，失败时保留空列表。
      });
  }, []);

  useEventStream({
    onEvent: () => void load(true),
  });

  const counts = useMemo(() => {
    const summary: Record<string, number> = { all: deliveries.length };
    for (const delivery of deliveries) {
      summary[delivery.status] = (summary[delivery.status] ?? 0) + 1;
    }
    return summary;
  }, [deliveries]);

  const handleRetry = async (delivery: Delivery) => {
    setRetrying(delivery.id);
    try {
      await retryDelivery(delivery.id);
      push("投递已重新入队", "success");
      setSelected((current) =>
        current && current.id === delivery.id
          ? { ...current, status: "pending", attempts: 0, last_error: undefined }
          : current,
      );
      await load(true);
    } catch (err) {
      push(err instanceof Error ? err.message : "重试投递失败", "danger");
    } finally {
      setRetrying(null);
    }
  };

  return (
    <div className="page">
      <PageHeader
        kicker="DELIVERIES"
        title="投递"
        description="规则触发的每一次外部投递都在这里留下现场：HTTP 状态、尝试次数、脱敏错误与人工重试。"
        actions={
          <button type="button" className="btn btn-secondary" onClick={() => void load()} disabled={status === "loading"}>
            <RefreshIcon size={16} />
            刷新
          </button>
        }
      />

      <div className="stat-grid stat-grid--4">
        <div className="stat-card">
          <span className="mono stat-label">TOTAL</span>
          <span className="stat-value">{formatNumber(counts.all ?? 0)}</span>
          <span className="stat-hint">当前筛选结果</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">PENDING</span>
          <span className="stat-value">{formatNumber(counts.pending ?? 0)}</span>
          <span className="stat-hint">等待首次投递</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">RETRY</span>
          <span className="stat-value">{formatNumber(counts.retry ?? 0)}</span>
          <span className="stat-hint">等待下一次重试</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">FAILED</span>
          <span className="stat-value">{formatNumber((counts.dead ?? 0) + (counts.retry ?? 0))}</span>
          <span className="stat-hint">需要关注或重试</span>
        </div>
      </div>

      <section className="panel toolbar-panel">
        <div className="segmented" role="tablist" aria-label="投递状态">
          {statusOptions.map((option) => (
            <button
              key={option.value || "all"}
              type="button"
              role="tab"
              aria-selected={filter === option.value}
              className={`segment${filter === option.value ? " is-active" : ""}`}
              onClick={() => setFilter(option.value)}
            >
              {option.label}
            </button>
          ))}
        </div>
        <label className="field toolbar-field">
          <span className="field-label">规则</span>
          <select
            className="input"
            value={ruleFilter}
            onChange={(event) => setRuleFilter(event.target.value === "" ? "" : Number(event.target.value))}
          >
            <option value="">全部规则</option>
            {rules.map((rule) => (
              <option key={rule.id} value={rule.id}>
                {rule.name}
              </option>
            ))}
          </select>
        </label>
      </section>

      {status === "error" ? (
        <InlineError message={error} onRetry={() => void load()} />
      ) : status === "loading" ? (
        <div className="admin-list" aria-hidden="true">
          {Array.from({ length: 4 }).map((_, index) => (
            <div key={index} className="admin-row admin-row--skeleton">
              <Skeleton width="34%" />
              <Skeleton width="58%" />
            </div>
          ))}
        </div>
      ) : deliveries.length === 0 ? (
        <section className="panel empty-signal">
          <div className="signal-orbit">
            <span className="orbit orbit-a" />
            <span className="orbit orbit-b" />
            <span className="pending-core">
              <SendIcon size={24} />
            </span>
          </div>
          <h2>{filter || ruleFilter ? "没有符合条件的投递" : "还没有投递记录"}</h2>
          <p>
            {filter || ruleFilter
              ? "调整状态或规则筛选，或刷新查看最新结果。"
              : "当已启用的规则命中消息时，投递记录会出现在这里。"}
          </p>
        </section>
      ) : (
        <div className="admin-list">
          {deliveries.map((delivery) => (
            <article className="panel delivery-card" key={delivery.id}>
              <button type="button" className="delivery-main" onClick={() => setSelected(delivery)}>
                <span className={`status-badge is-${delivery.status}`}>{statusLabels[delivery.status]}</span>
                <span className="delivery-copy">
                  <span className="delivery-title">
                    <strong>{delivery.rule_name || `规则 #${delivery.rule_id}`}</strong>
                    <span className="mono delivery-message">{delivery.message_id}</span>
                  </span>
                  <span className="delivery-meta">
                    <span className="meta-inline">
                      尝试 {delivery.attempts}/{delivery.max_attempts}
                    </span>
                    {delivery.last_http_status !== undefined && (
                      <span className="meta-inline">HTTP {delivery.last_http_status}</span>
                    )}
                    <span className="meta-inline">
                      {delivery.completed_at
                        ? `完成于 ${formatRelative(delivery.completed_at)}`
                        : `更新于 ${formatRelative(delivery.updated_at)}`}
                    </span>
                    {delivery.last_error && (
                      <span className="delivery-error" title={delivery.last_error}>
                        {delivery.last_error}
                      </span>
                    )}
                  </span>
                </span>
              </button>
              <div className="delivery-actions">
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => setPendingRetry(delivery)}
                  disabled={delivery.status === "success" || retrying === delivery.id}
                >
                  <RefreshIcon size={14} />
                  {retrying === delivery.id ? "重试中…" : "重试"}
                </button>
              </div>
            </article>
          ))}
        </div>
      )}

      <Dialog
        open={Boolean(selected)}
        eyebrow="DELIVERY TRACE"
        title={selected ? selected.rule_name || `规则 #${selected.rule_id}` : "投递详情"}
        description="用于定位远端服务问题：关联规则与消息，并保留最近一次尝试结果。"
        onClose={() => setSelected(null)}
        footer={
          selected && (
            <>
              <button type="button" className="btn btn-secondary" onClick={() => setSelected(null)}>
                关闭
              </button>
              <button
                type="button"
                className="btn btn-primary"
                onClick={() => setPendingRetry(selected)}
                disabled={selected.status === "success" || retrying === selected.id}
              >
                <RefreshIcon size={15} />
                {retrying === selected.id ? "重新入队中…" : "立即重试"}
              </button>
            </>
          )
        }
      >
        {selected && (
          <div className="delivery-detail">
            <div className="delivery-status-row">
              <span className={`status-badge is-${selected.status}`}>{statusLabels[selected.status]}</span>
              <span className="mono">DELIVERY #{selected.id}</span>
            </div>
            <dl className="detail-facts delivery-facts">
              <div>
                <dt>规则</dt>
                <dd>
                  {selected.rule_name || "—"}
                  <span className="mono"> #{selected.rule_id}</span>
                </dd>
              </div>
              <div>
                <dt>消息 ID</dt>
                <dd className="mono break-all">{selected.message_id}</dd>
              </div>
              <div>
                <dt>尝试次数</dt>
                <dd>
                  {selected.attempts} / {selected.max_attempts}
                </dd>
              </div>
              <div>
                <dt>HTTP 状态</dt>
                <dd>{selected.last_http_status !== undefined ? selected.last_http_status : "—"}</dd>
              </div>
              <div>
                <dt>创建时间</dt>
                <dd className="mono">{formatAbsolute(selected.created_at)}</dd>
              </div>
              <div>
                <dt>最近更新</dt>
                <dd className="mono">{formatAbsolute(selected.updated_at)}</dd>
              </div>
              {selected.next_attempt_at && (
                <div>
                  <dt>下次尝试</dt>
                  <dd className="mono">{formatAbsolute(selected.next_attempt_at)}</dd>
                </div>
              )}
              {selected.completed_at && (
                <div>
                  <dt>完成时间</dt>
                  <dd className="mono">{formatAbsolute(selected.completed_at)}</dd>
                </div>
              )}
            </dl>
            <div className="delivery-error-block">
              <div className="delivery-error-head">
                <AlertIcon size={16} />
                <span>脱敏错误摘要</span>
              </div>
              <p>{selected.last_error || "没有错误信息。若状态为等待，说明投递尚未执行。"}</p>
            </div>
            <p className="field-hint">
              错误摘要不会包含自定义请求头。修复远端服务或地址后，可直接重试；重试会重置尝试次数并保留记录。
            </p>
          </div>
        )}
      </Dialog>

      <ConfirmDialog
        open={Boolean(pendingRetry)}
        title="重新投递这条记录？"
        description="会立即向目标地址再发一次请求；Webhook 接收端可能重复收到同一条消息，请确认对端可接受重复。"
        confirmLabel="重新投递"
        busy={retrying !== null}
        onCancel={() => setPendingRetry(null)}
        onConfirm={() => {
          const target = pendingRetry;
          setPendingRetry(null);
          if (target) void handleRetry(target);
        }}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
