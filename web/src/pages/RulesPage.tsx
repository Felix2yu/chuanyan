import { useCallback, useEffect, useMemo, useState } from 'react';

import {
  createRule,
  deleteRule,
  listRules,
  listTopics,
  testRuleMatch,
  testRuleTarget,
  updateRule
} from '../api/admin';
import type { Rule, RulePayload, RuleTestMatch, TopicSummary } from '../api/types';
import { ConfirmDialog, Dialog } from '../components/Dialog';
import { InlineError, Skeleton } from '../components/Feedback';
import {
  BranchIcon,
  CopyIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RefreshIcon,
  TrashIcon
} from '../components/Icons';
import { PageHeader } from '../components/PageHeader';
import { ToastViewport, useToast } from '../components/Toast';
import { notifyWorkspace } from '../hooks/useEventStream';
import { useI18n } from '../i18n/I18nProvider';
import { translate } from '../i18n/messages';
import { formatRelative } from '../lib/format';

const methodOptions = ['POST', 'PUT', 'PATCH', 'GET', 'DELETE'];

const mask = '******';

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
  actionType: 'webhook' | 'apprise' | 'topic';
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
    masked: true
  }));
  return {
    id: rule.id,
    name: rule.name,
    enabled: rule.enabled,
    sourcePattern: rule.source_pattern,
    minPriority: rule.min_priority,
    tags: rule.required_tags.join(', '),
    actionType: rule.action_type,
    targetTopic: rule.target_topic ?? '',
    webhookUrl: rule.webhook_url ?? '',
    method: rule.method || 'POST',
    headerRows: rows,
    headersBaseline: JSON.stringify(rows.map((row) => [row.name, row.value])),
    clearHeaders: false,
    signingSecret: '',
    clearSigningSecret: false,
    signingConfigured: rule.signing_configured
  };
}

function emptyForm(sourcePattern = '*'): RuleForm {
  return {
    name: '',
    enabled: true,
    sourcePattern,
    minPriority: 1,
    tags: '',
    actionType: 'webhook',
    targetTopic: '',
    webhookUrl: '',
    method: 'POST',
    headerRows: [],
    headersBaseline: '[]',
    clearHeaders: false,
    signingSecret: '',
    clearSigningSecret: false,
    signingConfigured: false
  };
}

function parseTags(value: string): string[] {
  return value
    .split(/[\s,，]+/)
    .map((item) => item.trim())
    .filter(Boolean);
}

function ruleSummary(rule: Rule): string {
  if (rule.action_type === 'topic') {
    return translate('rules.summary.topic', { topic: rule.target_topic ?? '' });
  }
  if (rule.action_type === 'apprise') {
    return translate('rules.summary.apprise', { url: rule.webhook_url ?? '' });
  }
  return `${rule.method || 'POST'} ${rule.webhook_url}`;
}

export function RulesPage() {
  const { toast, push } = useToast();
  const { t } = useI18n();
  const [rules, setRules] = useState<Rule[]>([]);
  const [topics, setTopics] = useState<TopicSummary[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [error, setError] = useState('');
  const [editorOpen, setEditorOpen] = useState(false);
  const [form, setForm] = useState<RuleForm>(() => emptyForm());
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState('');
  const [deleteTarget, setDeleteTarget] = useState<Rule | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [busyTarget, setBusyTarget] = useState<number | null>(null);
  const [testTargetRule, setTestTargetRule] = useState<Rule | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [importText, setImportText] = useState('');
  const [importing, setImporting] = useState(false);
  const [importError, setImportError] = useState('');
  const [testForm, setTestForm] = useState({ topic: '', priority: 3, tags: '' });
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<RuleTestMatch | null>(null);
  const [testError, setTestError] = useState('');

  const load = useCallback(async (silent = false) => {
    if (!silent) setStatus((current) => (current === 'ready' ? current : 'loading'));
    try {
      const [ruleData, topicData] = await Promise.all([listRules(), listTopics()]);
      setRules(ruleData.rules);
      setTopics(topicData.topics);
      setStatus('ready');
      setError('');
    } catch (err) {
      setError(err instanceof Error ? err.message : t('rules.loadFailed'));
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const enabledCount = useMemo(() => rules.filter((rule) => rule.enabled).length, [rules]);

  const openCreate = () => {
    setForm(emptyForm());
    setFormError('');
    setEditorOpen(true);
  };

  const openEdit = (rule: Rule) => {
    setForm(formFromRule(rule));
    setFormError('');
    setEditorOpen(true);
  };

  const patchForm = (patch: Partial<RuleForm>) => {
    setForm((current) => ({ ...current, ...patch }));
  };

  const headersDirty = useMemo(() => {
    if (form.clearHeaders) return form.headerRows.length > 0;
    return (
      JSON.stringify(form.headerRows.map((row) => [row.name, row.value])) !== form.headersBaseline
    );
  }, [form.clearHeaders, form.headerRows, form.headersBaseline]);

  const addHeader = () => {
    setForm((current) => ({
      ...current,
      headerRows: [
        ...current.headerRows,
        {
          key: `new-${Date.now()}-${current.headerRows.length}`,
          name: '',
          value: '',
          masked: false
        }
      ]
    }));
  };

  const updateHeader = (key: string, patch: Partial<HeaderRow>) => {
    setForm((current) => ({
      ...current,
      headerRows: current.headerRows.map((row) => (row.key === key ? { ...row, ...patch } : row))
    }));
  };

  const removeHeader = (key: string) => {
    setForm((current) => ({
      ...current,
      headerRows: current.headerRows.filter((row) => row.key !== key)
    }));
  };

  const buildPayload = (source: RuleForm, enabled: boolean): RulePayload | string => {
    const name = source.name.trim();
    if (!name) return t('rules.err.nameRequired');
    const sourcePattern = source.sourcePattern.trim();
    if (!sourcePattern) return t('rules.err.sourceRequired');
    const payload: RulePayload = {
      name,
      enabled,
      source_pattern: sourcePattern,
      min_priority: source.minPriority,
      required_tags: parseTags(source.tags),
      action_type: source.actionType
    };
    if (source.actionType === 'topic') {
      const target = source.targetTopic.trim();
      if (!target) return t('rules.err.targetRequired');
      payload.target_topic = target;
    } else {
      const url = source.webhookUrl.trim();
      if (!url) {
        return source.actionType === 'apprise'
          ? t('rules.err.appriseRequired')
          : t('rules.err.webhookRequired');
      }
      payload.webhook_url = url;
      payload.method = source.actionType === 'apprise' ? 'POST' : source.method;
    }

    if (source.actionType !== 'topic') {
      if (source.actionType === 'webhook') {
        const secret = source.signingSecret.trim();
        if (source.clearSigningSecret) {
          payload.signing_secret = '';
        } else if (secret) {
          payload.signing_secret = secret;
        } else {
          payload.signing_secret = null;
        }
      } else {
        payload.signing_secret = null;
      }
      const dirty =
        source.clearHeaders ||
        JSON.stringify(source.headerRows.map((row) => [row.name, row.value])) !==
          source.headersBaseline;
      if (!dirty) {
        payload.headers = null;
      } else if (source.clearHeaders || source.headerRows.length === 0) {
        payload.headers = {};
      } else {
        const headers: Record<string, string> = {};
        for (const row of source.headerRows) {
          const headerName = row.name.trim();
          if (!headerName) return t('rules.err.headerNameRequired');
          if (!row.value || row.value === mask) {
            return t('rules.err.headerValueRequired', { name: headerName });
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
    if (typeof result === 'string') {
      setFormError(result);
      return;
    }
    setSaving(true);
    setFormError('');
    try {
      if (form.id === undefined) await createRule(result);
      else await updateRule(form.id, result);
      setEditorOpen(false);
      push(form.id === undefined ? t('rules.toast.created') : t('rules.toast.saved'), 'success');
      await load(true);
      notifyWorkspace();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : t('rules.toast.saveFailed'));
    } finally {
      setSaving(false);
    }
  };

  const handleToggle = async (rule: Rule) => {
    const result = buildPayload(formFromRule(rule), !rule.enabled);
    if (typeof result === 'string') {
      push(result, 'danger');
      return;
    }
    setBusyTarget(rule.id);
    try {
      const updated = await updateRule(rule.id, result);
      setRules((current) => current.map((item) => (item.id === updated.id ? updated : item)));
      push(updated.enabled ? t('rules.toast.enabled') : t('rules.toast.disabled'), 'success');
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('rules.toast.toggleFailed'), 'danger');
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
          result.status_code
            ? t('rules.toast.targetOkStatus', { status: result.status_code })
            : t('rules.toast.targetOk'),
          'success'
        );
      } else if (result.status_code && result.error) {
        push(
          t('rules.toast.targetFailDetail', { status: result.status_code, error: result.error }),
          'danger'
        );
      } else if (result.status_code) {
        push(t('rules.toast.targetFailStatus', { status: result.status_code }), 'danger');
      } else if (result.error) {
        push(t('rules.toast.targetError', { error: result.error }), 'danger');
      } else {
        push(t('rules.toast.targetFail'), 'danger');
      }
      await load(true);
    } catch (err) {
      push(err instanceof Error ? err.message : t('rules.toast.targetFail'), 'danger');
    } finally {
      setBusyTarget(null);
    }
  };

  const openTestMatch = (rule: Rule) => {
    setTestTargetRule(rule);
    setTestForm({ topic: topics[0]?.name ?? '', priority: 3, tags: '' });
    setTestResult(null);
    setTestError('');
  };

  const handleTestMatch = async () => {
    if (!testTargetRule) return;
    if (!testForm.topic.trim()) {
      setTestError(t('rules.test.topicRequired'));
      return;
    }
    setTesting(true);
    setTestError('');
    try {
      const result = await testRuleMatch(testTargetRule.id, {
        topic: testForm.topic.trim(),
        priority: testForm.priority,
        tags: parseTags(testForm.tags)
      });
      setTestResult(result);
    } catch (err) {
      setTestError(err instanceof Error ? err.message : t('rules.test.failed'));
    } finally {
      setTesting(false);
    }
  };

  const openCopy = (rule: Rule) => {
    const base = formFromRule(rule);
    setForm({
      ...base,
      id: undefined,
      name: t('rules.copySuffix', { name: rule.name }).slice(0, 64),
      // 掩码无法还原，复制时清空请求头与签名密钥。
      headerRows: [],
      headersBaseline: '[]',
      clearHeaders: true,
      signingSecret: '',
      clearSigningSecret: false,
      signingConfigured: false
    });
    setFormError('');
    setEditorOpen(true);
  };

  const handleExport = () => {
    const payload = rules.map((rule) => ({
      name: rule.name,
      enabled: rule.enabled,
      source_pattern: rule.source_pattern,
      min_priority: rule.min_priority,
      required_tags: rule.required_tags,
      action_type: rule.action_type,
      target_topic: rule.target_topic ?? '',
      webhook_url: rule.webhook_url ?? '',
      method: rule.method ?? 'POST'
    }));
    const blob = new Blob([JSON.stringify({ rules: payload }, null, 2)], {
      type: 'application/json'
    });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = 'chuanyan-rules.json';
    anchor.click();
    URL.revokeObjectURL(url);
    push(t('rules.toast.exported'), 'success');
  };

  const handleImport = async () => {
    setImportError('');
    let parsed: unknown;
    try {
      parsed = JSON.parse(importText);
    } catch {
      setImportError(t('rules.import.invalidJson'));
      return;
    }
    const list = Array.isArray(parsed)
      ? parsed
      : parsed && typeof parsed === 'object' && Array.isArray((parsed as { rules?: unknown }).rules)
        ? (parsed as { rules: unknown[] }).rules
        : null;
    if (!list) {
      setImportError(t('rules.import.invalidShape'));
      return;
    }
    setImporting(true);
    let created = 0;
    const failures: string[] = [];
    for (const entry of list) {
      if (!entry || typeof entry !== 'object') {
        failures.push(t('rules.import.notObject'));
        continue;
      }
      const item = entry as Record<string, unknown>;
      try {
        await createRule({
          name: String(item.name ?? ''),
          enabled: item.enabled === undefined ? true : Boolean(item.enabled),
          source_pattern: String(item.source_pattern ?? ''),
          min_priority: Number(item.min_priority ?? 1),
          required_tags: Array.isArray(item.required_tags) ? (item.required_tags as string[]) : [],
          action_type: (item.action_type as 'webhook' | 'apprise' | 'topic') ?? 'webhook',
          target_topic: item.target_topic ? String(item.target_topic) : undefined,
          webhook_url: item.webhook_url ? String(item.webhook_url) : undefined,
          method: item.method ? String(item.method) : undefined
        });
        created++;
      } catch (err) {
        failures.push(
          `${String(item.name ?? t('rules.import.unnamed'))}: ${
            err instanceof Error ? err.message : t('rules.import.failed')
          }`
        );
      }
    }
    setImporting(false);
    if (failures.length > 0) {
      setImportError(
        t('rules.import.summary', {
          created,
          failed: failures.length,
          details: failures.slice(0, 3).join('; ')
        })
      );
    } else {
      setImportOpen(false);
      setImportText('');
      push(t('rules.toast.imported', { count: created }), 'success');
    }
    await load(true);
    notifyWorkspace();
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await deleteRule(deleteTarget.id);
      push(t('rules.toast.deleted', { name: deleteTarget.name }), 'success');
      setDeleteTarget(null);
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('rules.toast.deleteFailed'), 'danger');
    } finally {
      setDeleting(false);
    }
  };

  return (
    <div className="page">
      <PageHeader
        kicker={t('rules.eyebrow')}
        title={t('rules.title')}
        description={t('rules.description')}
        actions={
          <>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={handleExport}
              disabled={rules.length === 0}
            >
              {t('rules.export')}
            </button>
            <button type="button" className="btn btn-secondary" onClick={() => setImportOpen(true)}>
              {t('rules.import')}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => void load()}
              disabled={status === 'loading'}
            >
              <RefreshIcon size={16} />
              {t('common.refresh')}
            </button>
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              <PlusIcon size={16} />
              {t('rules.new')}
            </button>
          </>
        }
      />

      <div className="stat-grid stat-grid--3">
        <div className="stat-card">
          <span className="mono stat-label">{t('rules.stat.rules')}</span>
          <span className="stat-value">{rules.length}</span>
          <span className="stat-hint">{t('rules.stat.rulesHint')}</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">{t('rules.stat.enabled')}</span>
          <span className="stat-value">{enabledCount}</span>
          <span className="stat-hint">{t('rules.stat.enabledHint')}</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">{t('rules.stat.outbound')}</span>
          <span className="stat-value">
            {rules.filter((rule) => rule.action_type !== 'topic').length}
          </span>
          <span className="stat-hint">{t('rules.stat.outboundHint')}</span>
        </div>
      </div>

      {status === 'error' ? (
        <InlineError message={error} onRetry={() => void load()} />
      ) : status === 'loading' ? (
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
          <h2>{t('rules.empty.title')}</h2>
          <p>{t('rules.empty.body')}</p>
          <div className="empty-actions">
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              {t('rules.empty.action')}
            </button>
          </div>
        </section>
      ) : (
        <div className="admin-list">
          {rules.map((rule) => (
            <article
              className={`panel rule-card${rule.enabled ? '' : ' is-disabled'}`}
              key={rule.id}
            >
              <div className="rule-main">
                <div className="rule-title">
                  <span className={`status-dot${rule.enabled ? ' is-live' : ''}`} />
                  <h3>{rule.name}</h3>
                  <span className={`badge status-badge ${rule.enabled ? 'is-success' : 'is-idle'}`}>
                    {rule.enabled ? t('rules.enabled') : t('rules.disabled')}
                  </span>
                  <span className={`chip mono action-chip is-${rule.action_type}`}>
                    {rule.action_type === 'topic'
                      ? t('rules.kind.topic')
                      : rule.action_type === 'apprise'
                        ? t('rules.kind.apprise')
                        : t('rules.kind.webhook')}
                  </span>
                </div>
                <p className="rule-flow">
                  <span className="mono">{rule.source_pattern}</span>
                  <CopyIcon size={14} />
                  <span className="mono">
                    {rule.action_type === 'topic' ? `#${rule.target_topic}` : ruleSummary(rule)}
                  </span>
                </p>
                <div className="rule-meta">
                  <span className="meta-inline">
                    {t('rules.minPriority', { priority: rule.min_priority })}
                  </span>
                  {rule.required_tags.length > 0 ? (
                    rule.required_tags.map((tag) => (
                      <span key={tag} className="tag-chip">
                        {tag}
                      </span>
                    ))
                  ) : (
                    <span className="meta-inline">{t('rules.anyTags')}</span>
                  )}
                  {rule.headers_configured && (
                    <span className="chip mono">{t('rules.encryptedHeaders')}</span>
                  )}
                  <span className="meta-inline">
                    {t('rules.updatedAt', { time: formatRelative(rule.updated_at) })}
                  </span>
                </div>
              </div>
              <div className="rule-actions">
                <label
                  className="switch"
                  title={rule.enabled ? t('rules.toggle.disable') : t('rules.toggle.enable')}
                >
                  <input
                    type="checkbox"
                    checked={rule.enabled}
                    disabled={busyTarget === rule.id}
                    onChange={() => void handleToggle(rule)}
                  />
                  <span className="switch-track" aria-hidden="true">
                    <span className="switch-thumb" />
                  </span>
                  <span className="switch-label">
                    {rule.enabled
                      ? t('rules.toggleLabel.enabled')
                      : t('rules.toggleLabel.disabled')}
                  </span>
                </label>
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => openTestMatch(rule)}
                >
                  {t('rules.testMatch')}
                </button>
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => void handleTargetTest(rule)}
                  disabled={busyTarget === rule.id}
                >
                  <PlayIcon size={14} />
                  {t('rules.testTarget')}
                </button>
                <button
                  type="button"
                  className="icon-button"
                  onClick={() => openCopy(rule)}
                  aria-label={t('rules.copy')}
                  title={t('rules.copy')}
                >
                  <CopyIcon size={16} />
                </button>
                <button
                  type="button"
                  className="icon-button"
                  onClick={() => openEdit(rule)}
                  aria-label={t('rules.edit')}
                  title={t('rules.edit')}
                >
                  <PencilIcon size={16} />
                </button>
                <button
                  type="button"
                  className="icon-button icon-danger"
                  onClick={() => setDeleteTarget(rule)}
                  aria-label={t('rules.delete')}
                  title={t('rules.delete')}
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
        eyebrow={
          form.id === undefined ? t('rules.editor.newEyebrow') : t('rules.editor.editEyebrow')
        }
        title={
          form.id === undefined
            ? t('rules.editor.newTitle')
            : t('rules.editor.editTitle', { name: form.name || t('rules.title') })
        }
        description={t('rules.editor.description')}
        onClose={() => (saving ? undefined : setEditorOpen(false))}
        footer={
          <>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setEditorOpen(false)}
              disabled={saving}
            >
              {t('common.cancel')}
            </button>
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => void handleSave()}
              disabled={saving}
            >
              {saving
                ? t('common.saving')
                : form.id === undefined
                  ? t('rules.editor.create')
                  : t('rules.editor.save')}
            </button>
          </>
        }
      >
        <div className="form-grid">
          <div className="form-row">
            <label className="field">
              <span className="field-label">{t('rules.editor.name')}</span>
              <input
                className="input"
                value={form.name}
                maxLength={64}
                placeholder={t('rules.editor.namePlaceholder')}
                onChange={(event) => patchForm({ name: event.target.value })}
              />
            </label>
            <label className="checkbox-field rule-enabled-field">
              <input
                type="checkbox"
                checked={form.enabled}
                onChange={(event) => patchForm({ enabled: event.target.checked })}
              />
              {t('rules.editor.enableNow')}
            </label>
          </div>

          <div className="form-row">
            <label className="field">
              <span className="field-label">{t('rules.editor.source')}</span>
              <input
                className="input"
                value={form.sourcePattern}
                placeholder={t('rules.editor.sourcePlaceholder')}
                onChange={(event) => patchForm({ sourcePattern: event.target.value })}
              />
              <span className="field-hint">{t('rules.editor.sourceHint')}</span>
            </label>
            <label className="field">
              <span className="field-label">{t('rules.editor.minPriority')}</span>
              <select
                className="input"
                value={form.minPriority}
                onChange={(event) => patchForm({ minPriority: Number(event.target.value) })}
              >
                {[1, 2, 3, 4, 5].map((value) => (
                  <option key={value} value={value}>
                    {t('rules.editor.minPriorityOption', { value })}
                  </option>
                ))}
              </select>
            </label>
          </div>

          <label className="field">
            <span className="field-label">{t('rules.editor.tags')}</span>
            <input
              className="input"
              value={form.tags}
              placeholder={t('rules.editor.tagsPlaceholder')}
              onChange={(event) => patchForm({ tags: event.target.value })}
            />
            <span className="field-hint">{t('rules.editor.tagsHint')}</span>
          </label>

          <div className="field">
            <span className="field-label">{t('rules.editor.destination')}</span>
            <div className="segmented" role="tablist" aria-label={t('rules.editor.actionAria')}>
              <button
                type="button"
                role="tab"
                aria-selected={form.actionType === 'webhook'}
                className={`segment${form.actionType === 'webhook' ? ' is-active' : ''}`}
                onClick={() => patchForm({ actionType: 'webhook' })}
              >
                {t('rules.editor.actionWebhook')}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={form.actionType === 'apprise'}
                className={`segment${form.actionType === 'apprise' ? ' is-active' : ''}`}
                onClick={() => patchForm({ actionType: 'apprise' })}
              >
                {t('rules.editor.actionApprise')}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={form.actionType === 'topic'}
                className={`segment${form.actionType === 'topic' ? ' is-active' : ''}`}
                onClick={() => patchForm({ actionType: 'topic' })}
              >
                {t('rules.editor.actionTopic')}
              </button>
            </div>
          </div>

          {form.actionType === 'topic' ? (
            <label className="field">
              <span className="field-label">{t('rules.editor.targetTopic')}</span>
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
                  <span className="field-label">
                    {form.actionType === 'apprise'
                      ? t('rules.editor.appriseUrl')
                      : t('rules.editor.webhookUrl')}
                  </span>
                  <input
                    className="input"
                    value={form.webhookUrl}
                    placeholder={
                      form.actionType === 'apprise'
                        ? 'https://apprise.example.com/notify/chuanyan'
                        : 'https://example.com/hooks/chuanyan'
                    }
                    onChange={(event) => patchForm({ webhookUrl: event.target.value })}
                  />
                </label>
                {form.actionType === 'webhook' && (
                  <label className="field">
                    <span className="field-label">{t('rules.editor.method')}</span>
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
                )}
              </div>

              <div className="field">
                <div className="header-head">
                  <span className="field-label">{t('rules.editor.headers')}</span>
                  <button type="button" className="text-button" onClick={addHeader}>
                    <PlusIcon size={14} />
                    {t('rules.editor.addHeader')}
                  </button>
                </div>
                {form.headerRows.length === 0 ? (
                  <p className="field-hint">{t('rules.editor.noHeaders')}</p>
                ) : (
                  <div className="header-rows">
                    {form.headerRows.map((row) => (
                      <div className="header-row" key={row.key}>
                        <input
                          className="input"
                          value={row.name}
                          placeholder={t('rules.editor.headerNamePlaceholder')}
                          aria-label={t('rules.editor.headers')}
                          onChange={(event) => updateHeader(row.key, { name: event.target.value })}
                        />
                        <input
                          className="input"
                          value={row.value}
                          placeholder={
                            row.masked
                              ? t('rules.editor.headerMaskedPlaceholder')
                              : t('rules.editor.headerValuePlaceholder')
                          }
                          aria-label={t('rules.editor.headerValueAria', {
                            name: row.name || t('rules.editor.headers')
                          })}
                          // 掩码只作占位语义：聚焦时全选，输入即整体替换，避免拼出“掩码+字符”的假值。
                          onFocus={(event) => {
                            if (row.masked) event.currentTarget.select();
                          }}
                          onChange={(event) =>
                            updateHeader(row.key, { value: event.target.value, masked: false })
                          }
                        />
                        <button
                          type="button"
                          className="icon-button icon-danger"
                          onClick={() => removeHeader(row.key)}
                          aria-label={t('rules.editor.deleteHeader')}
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
                    {t('rules.editor.maskedNotice')}
                  </p>
                )}
                {form.headerRows.length > 0 && (
                  <label className="checkbox-field">
                    <input
                      type="checkbox"
                      checked={form.clearHeaders}
                      onChange={(event) => patchForm({ clearHeaders: event.target.checked })}
                    />
                    {t('rules.editor.clearHeaders')}
                  </label>
                )}
                {headersDirty && (
                  <span className="field-hint">{t('rules.editor.headersDirty')}</span>
                )}
              </div>

              {form.actionType === 'webhook' && (
                <div className="field">
                  <span className="field-label">{t('rules.editor.signing')}</span>
                  <input
                    className="input"
                    type="password"
                    autoComplete="new-password"
                    value={form.signingSecret}
                    placeholder={
                      form.signingConfigured
                        ? t('rules.editor.signingExisting')
                        : t('rules.editor.signingNew')
                    }
                    aria-label={t('rules.editor.signingAria')}
                    onChange={(event) =>
                      patchForm({ signingSecret: event.target.value, clearSigningSecret: false })
                    }
                  />
                  <span className="field-hint">{t('rules.editor.signingHint')}</span>
                  {form.signingConfigured && (
                    <label className="checkbox-field">
                      <input
                        type="checkbox"
                        checked={form.clearSigningSecret}
                        onChange={(event) =>
                          patchForm({ clearSigningSecret: event.target.checked, signingSecret: '' })
                        }
                      />
                      {t('rules.editor.clearSigning')}
                    </label>
                  )}
                </div>
              )}
            </>
          )}

          {formError && <p className="form-error">{formError}</p>}
        </div>
      </Dialog>

      <Dialog
        open={Boolean(testTargetRule)}
        eyebrow={t('rules.test.eyebrow')}
        title={t('rules.test.title', { name: testTargetRule?.name ?? '' })}
        description={t('rules.test.description')}
        onClose={() => setTestTargetRule(null)}
        size="sm"
        footer={
          <>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setTestTargetRule(null)}
            >
              {t('rules.test.close')}
            </button>
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => void handleTestMatch()}
              disabled={testing}
            >
              {testing ? t('rules.test.running') : t('rules.test.start')}
            </button>
          </>
        }
      >
        <div className="form-grid">
          <label className="field">
            <span className="field-label">{t('rules.test.topic')}</span>
            <input
              className="input"
              list="chuanyan-rule-topics"
              value={testForm.topic}
              placeholder="service-build"
              onChange={(event) =>
                setTestForm((current) => ({ ...current, topic: event.target.value }))
              }
            />
          </label>
          <div className="form-row">
            <label className="field">
              <span className="field-label">{t('rules.test.priority')}</span>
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
              <span className="field-label">{t('rules.test.tags')}</span>
              <input
                className="input"
                value={testForm.tags}
                placeholder="deploy, critical"
                onChange={(event) =>
                  setTestForm((current) => ({ ...current, tags: event.target.value }))
                }
              />
            </label>
          </div>
          {testResult && (
            <div className={`test-result${testResult.matched ? ' is-matched' : ' is-missed'}`}>
              <strong>
                {testResult.matched ? t('rules.test.matched') : t('rules.test.missed')}
              </strong>
              <p>{testResult.reason || t('rules.test.noReason')}</p>
            </div>
          )}
          {testError && <p className="form-error">{testError}</p>}
        </div>
      </Dialog>

      <Dialog
        open={importOpen}
        eyebrow={t('rules.import.eyebrow')}
        title={t('rules.import.title')}
        description={t('rules.import.description')}
        onClose={() => (importing ? undefined : setImportOpen(false))}
        footer={
          <>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setImportOpen(false)}
              disabled={importing}
            >
              {t('common.cancel')}
            </button>
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => void handleImport()}
              disabled={importing || !importText.trim()}
            >
              {importing ? t('rules.import.running') : t('rules.import')}
            </button>
          </>
        }
      >
        <label className="field">
          <span className="field-label">{t('rules.import.label')}</span>
          <textarea
            className="input mono"
            rows={10}
            value={importText}
            placeholder={
              '{"rules": [{"name": "forward", "source_pattern": "alerts", "action_type": "topic", "target_topic": "digest"}]}'
            }
            onChange={(event) => setImportText(event.target.value)}
          />
        </label>
        {importError && <p className="form-error">{importError}</p>}
      </Dialog>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        eyebrow={t('rules.delete.eyebrow')}
        title={t('rules.delete.title', { name: deleteTarget?.name ?? '' })}
        description={t('rules.delete.body')}
        confirmLabel={t('rules.delete.confirm')}
        danger
        busy={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleDelete()}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
