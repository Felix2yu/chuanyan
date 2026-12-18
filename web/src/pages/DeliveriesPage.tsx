import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { listDeliveries, listRules, retryDelivery } from '../api/admin';
import type { Delivery, DeliveryStatus, Rule } from '../api/types';
import { ConfirmDialog, Dialog } from '../components/Dialog';
import { InlineError, Skeleton } from '../components/Feedback';
import { AlertIcon, RefreshIcon, SendIcon } from '../components/Icons';
import { PageHeader } from '../components/PageHeader';
import { ToastViewport, useToast } from '../components/Toast';
import { useEventStream } from '../hooks/useEventStream';
import { useI18n } from '../i18n/I18nProvider';
import type { MessageKey } from '../i18n/messages';
import { formatAbsolute, formatNumber, formatRelative } from '../lib/format';

const statusOptions: Array<{ value: DeliveryStatus | ''; labelKey: MessageKey }> = [
  { value: '', labelKey: 'deliveries.filter.all' },
  { value: 'pending', labelKey: 'deliveries.filter.pending' },
  { value: 'retry', labelKey: 'deliveries.filter.retry' },
  { value: 'success', labelKey: 'deliveries.filter.success' },
  { value: 'dead', labelKey: 'deliveries.filter.dead' }
];

const statusLabels: Record<DeliveryStatus, MessageKey> = {
  pending: 'deliveries.status.pending',
  retry: 'deliveries.status.retry',
  success: 'deliveries.status.success',
  dead: 'deliveries.status.dead'
};

export function DeliveriesPage() {
  const { toast, push } = useToast();
  const { t } = useI18n();
  const [deliveries, setDeliveries] = useState<Delivery[]>([]);
  const [rules, setRules] = useState<Rule[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [error, setError] = useState('');
  const [filter, setFilter] = useState<DeliveryStatus | ''>('');
  const [ruleFilter, setRuleFilter] = useState<number | ''>('');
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
      if (!silent) setStatus((current) => (current === 'ready' ? current : 'loading'));
      try {
        const data = await listDeliveries({
          status: filter,
          rule_id: ruleFilter === '' ? undefined : ruleFilter,
          limit: 100
        });
        if (!alive.current) return;
        setDeliveries(data.deliveries);
        setStatus('ready');
        setError('');
      } catch (err) {
        if (!alive.current) return;
        setError(err instanceof Error ? err.message : t('deliveries.loadFailed'));
        setStatus('error');
      }
    },
    [filter, ruleFilter, t]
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
    onEvent: () => void load(true)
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
      push(t('deliveries.toast.requeued'), 'success');
      setSelected((current) =>
        current && current.id === delivery.id
          ? { ...current, status: 'pending', attempts: 0, last_error: undefined }
          : current
      );
      await load(true);
    } catch (err) {
      push(err instanceof Error ? err.message : t('deliveries.toast.retryFailed'), 'danger');
    } finally {
      setRetrying(null);
    }
  };

  return (
    <div className="page">
      <PageHeader
        kicker={t('deliveries.eyebrow')}
        title={t('deliveries.title')}
        description={t('deliveries.description')}
        actions={
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => void load()}
            disabled={status === 'loading'}
          >
            <RefreshIcon size={16} />
            {t('deliveries.refresh')}
          </button>
        }
      />

      <div className="stat-grid stat-grid--4">
        <div className="stat-card">
          <span className="mono stat-label">{t('deliveries.filter.all')}</span>
          <span className="stat-value">{formatNumber(counts.all ?? 0)}</span>
          <span className="stat-hint">{t('deliveries.stat.total')}</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">{t('deliveries.filter.pending')}</span>
          <span className="stat-value">{formatNumber(counts.pending ?? 0)}</span>
          <span className="stat-hint">{t('deliveries.stat.pending')}</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">{t('deliveries.filter.retry')}</span>
          <span className="stat-value">{formatNumber(counts.retry ?? 0)}</span>
          <span className="stat-hint">{t('deliveries.stat.retry')}</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">{t('deliveries.filter.dead')}</span>
          <span className="stat-value">
            {formatNumber((counts.dead ?? 0) + (counts.retry ?? 0))}
          </span>
          <span className="stat-hint">{t('deliveries.stat.failed')}</span>
        </div>
      </div>

      <section className="panel toolbar-panel">
        <div className="segmented" role="tablist" aria-label={t('deliveries.statusAria')}>
          {statusOptions.map((option) => (
            <button
              key={option.value || 'all'}
              type="button"
              role="tab"
              aria-selected={filter === option.value}
              className={`segment${filter === option.value ? ' is-active' : ''}`}
              onClick={() => setFilter(option.value)}
            >
              {t(option.labelKey)}
            </button>
          ))}
        </div>
        <label className="field toolbar-field">
          <span className="field-label">{t('deliveries.rule')}</span>
          <select
            className="input"
            value={ruleFilter}
            onChange={(event) =>
              setRuleFilter(event.target.value === '' ? '' : Number(event.target.value))
            }
          >
            <option value="">{t('deliveries.allRules')}</option>
            {rules.map((rule) => (
              <option key={rule.id} value={rule.id}>
                {rule.name}
              </option>
            ))}
          </select>
        </label>
      </section>

      {status === 'error' ? (
        <InlineError message={error} onRetry={() => void load()} />
      ) : status === 'loading' ? (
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
          <h2>
            {filter || ruleFilter
              ? t('deliveries.empty.filteredTitle')
              : t('deliveries.empty.noneTitle')}
          </h2>
          <p>
            {filter || ruleFilter
              ? t('deliveries.empty.filteredBody')
              : t('deliveries.empty.noneBody')}
          </p>
        </section>
      ) : (
        <div className="admin-list">
          {deliveries.map((delivery) => (
            <article className="panel delivery-card" key={delivery.id}>
              <button type="button" className="delivery-main" onClick={() => setSelected(delivery)}>
                <span className={`status-badge is-${delivery.status}`}>
                  {t(statusLabels[delivery.status])}
                </span>
                <span className="delivery-copy">
                  <span className="delivery-title">
                    <strong>
                      {delivery.rule_name || t('deliveries.ruleFallback', { id: delivery.rule_id })}
                    </strong>
                    <span className="mono delivery-message">{delivery.message_id}</span>
                  </span>
                  <span className="delivery-meta">
                    <span className="meta-inline">
                      {t('deliveries.attempts', {
                        attempts: delivery.attempts,
                        max: delivery.max_attempts
                      })}
                    </span>
                    {delivery.last_http_status !== undefined && (
                      <span className="meta-inline">HTTP {delivery.last_http_status}</span>
                    )}
                    <span className="meta-inline">
                      {delivery.completed_at
                        ? t('deliveries.completedAt', {
                            time: formatRelative(delivery.completed_at)
                          })
                        : t('deliveries.updatedAt', { time: formatRelative(delivery.updated_at) })}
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
                  disabled={delivery.status === 'success' || retrying === delivery.id}
                >
                  <RefreshIcon size={14} />
                  {retrying === delivery.id ? t('deliveries.retrying') : t('deliveries.retry')}
                </button>
              </div>
            </article>
          ))}
        </div>
      )}

      <Dialog
        open={Boolean(selected)}
        eyebrow={t('deliveries.detail.eyebrow')}
        title={
          selected
            ? selected.rule_name || t('deliveries.ruleFallback', { id: selected.rule_id })
            : t('deliveries.detail.title')
        }
        description={t('deliveries.detail.description')}
        onClose={() => setSelected(null)}
        footer={
          selected && (
            <>
              <button type="button" className="btn btn-secondary" onClick={() => setSelected(null)}>
                {t('common.close')}
              </button>
              <button
                type="button"
                className="btn btn-primary"
                onClick={() => setPendingRetry(selected)}
                disabled={selected.status === 'success' || retrying === selected.id}
              >
                <RefreshIcon size={15} />
                {retrying === selected.id
                  ? t('deliveries.detail.requeueing')
                  : t('deliveries.detail.retryNow')}
              </button>
            </>
          )
        }
      >
        {selected && (
          <div className="delivery-detail">
            <div className="delivery-status-row">
              <span className={`status-badge is-${selected.status}`}>
                {t(statusLabels[selected.status])}
              </span>
              <span className="mono">{t('deliveries.detail.id', { id: selected.id })}</span>
            </div>
            <dl className="detail-facts delivery-facts">
              <div>
                <dt>{t('deliveries.rule')}</dt>
                <dd>
                  {selected.rule_name || '—'}
                  <span className="mono"> #{selected.rule_id}</span>
                </dd>
              </div>
              <div>
                <dt>{t('deliveries.detail.messageId')}</dt>
                <dd className="mono break-all">{selected.message_id}</dd>
              </div>
              <div>
                <dt>{t('deliveries.detail.attempts')}</dt>
                <dd>
                  {selected.attempts} / {selected.max_attempts}
                </dd>
              </div>
              <div>
                <dt>{t('deliveries.detail.httpStatus')}</dt>
                <dd>{selected.last_http_status !== undefined ? selected.last_http_status : '—'}</dd>
              </div>
              <div>
                <dt>{t('deliveries.detail.createdAt')}</dt>
                <dd className="mono">{formatAbsolute(selected.created_at)}</dd>
              </div>
              <div>
                <dt>{t('deliveries.detail.updatedAt')}</dt>
                <dd className="mono">{formatAbsolute(selected.updated_at)}</dd>
              </div>
              {selected.next_attempt_at && (
                <div>
                  <dt>{t('deliveries.detail.nextAttempt')}</dt>
                  <dd className="mono">{formatAbsolute(selected.next_attempt_at)}</dd>
                </div>
              )}
              {selected.completed_at && (
                <div>
                  <dt>{t('deliveries.detail.completedAt')}</dt>
                  <dd className="mono">{formatAbsolute(selected.completed_at)}</dd>
                </div>
              )}
            </dl>
            <div className="delivery-error-block">
              <div className="delivery-error-head">
                <AlertIcon size={16} />
                <span>{t('deliveries.detail.errorTitle')}</span>
              </div>
              <p>{selected.last_error || t('deliveries.detail.noError')}</p>
            </div>
            <p className="field-hint">{t('deliveries.detail.errorHint')}</p>
          </div>
        )}
      </Dialog>

      <ConfirmDialog
        open={Boolean(pendingRetry)}
        title={t('deliveries.confirm.title')}
        description={t('deliveries.confirm.body')}
        confirmLabel={t('deliveries.confirm.confirm')}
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
