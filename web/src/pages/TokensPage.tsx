import { useCallback, useEffect, useMemo, useState } from 'react';

import { createToken, listTokens, listTopics, revokeToken } from '../api/admin';
import type { TokenCreated, TokenMeta, TopicSummary } from '../api/types';
import { ConfirmDialog, Dialog } from '../components/Dialog';
import { InlineError, Skeleton } from '../components/Feedback';
import { CopyIcon, KeyIcon, RefreshIcon, ShieldIcon, TrashIcon } from '../components/Icons';
import { PageHeader } from '../components/PageHeader';
import { ToastViewport, useToast } from '../components/Toast';
import { notifyWorkspace } from '../hooks/useEventStream';
import { useI18n } from '../i18n/I18nProvider';
import { translate, type MessageKey } from '../i18n/messages';
import { formatAbsolute, formatRelative } from '../lib/format';

const permissionOptions: Array<{ value: string; labelKey: MessageKey; hintKey: MessageKey }> = [
  {
    value: 'publish',
    labelKey: 'tokens.permission.publish',
    hintKey: 'tokens.permission.publishHint'
  },
  {
    value: 'subscribe',
    labelKey: 'tokens.permission.subscribe',
    hintKey: 'tokens.permission.subscribeHint'
  }
];

type SampleKind = 'curl' | 'apprise' | 'json';

const sampleTabs: Array<{ value: SampleKind; labelKey: MessageKey; hintKey: MessageKey }> = [
  { value: 'curl', labelKey: 'tokens.sample.curl', hintKey: 'tokens.sample.curlHint' },
  { value: 'apprise', labelKey: 'tokens.sample.apprise', hintKey: 'tokens.sample.appriseHint' },
  { value: 'json', labelKey: 'tokens.sample.json', hintKey: 'tokens.sample.jsonHint' }
];

async function copyText(value: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(value);
    return true;
  } catch {
    try {
      const area = document.createElement('textarea');
      area.value = value;
      area.setAttribute('readonly', 'true');
      area.style.position = 'fixed';
      area.style.opacity = '0';
      document.body.appendChild(area);
      area.select();
      const copied = document.execCommand('copy');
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
  const appriseScheme = window.location.protocol === 'https:' ? 'chuanyans' : 'chuanyan';
  const sampleTitle = translate('tokens.sample.title');
  const sampleBody = translate('tokens.sample.body');
  const jsonBody = JSON.stringify(
    {
      topic,
      title: sampleTitle,
      message: sampleBody
    },
    null,
    2
  );
  return {
    curl: [
      `curl -X POST '${base}/' \\`,
      `  -H 'Authorization: Bearer ${token}' \\`,
      `  -H 'Content-Type: application/json' \\`,
      `  -H 'X-Priority: high' \\`,
      `  -H 'X-Tags: chuanyan' \\`,
      `  -d '${jsonBody.replace(/\n/g, '')}'`
    ].join('\n'),
    apprise: [
      `apprise -t "${sampleTitle}" \\`,
      `  -b "${sampleBody}" \\`,
      `  "${appriseScheme}://${host}/${topic}?token=${token}"`
    ].join('\n'),
    json: `POST ${base}/  ·  Authorization: Bearer ${token}\nX-Priority: high  ·  X-Tags: chuanyan\n\n${jsonBody}`
  };
}

interface CreateState {
  name: string;
  permissions: string[];
  patterns: string;
  exampleTopic: string;
}

function emptyCreate(exampleTopic: string): CreateState {
  return { name: '', permissions: ['publish'], patterns: exampleTopic || '*', exampleTopic };
}

export function TokensPage() {
  const { toast, push } = useToast();
  const { t, lang } = useI18n();
  const [tokens, setTokens] = useState<TokenMeta[]>([]);
  const [topics, setTopics] = useState<TopicSummary[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [error, setError] = useState('');
  const [createOpen, setCreateOpen] = useState(false);
  const [form, setForm] = useState<CreateState>(() => emptyCreate(''));
  const [creating, setCreating] = useState(false);
  const [formError, setFormError] = useState('');
  const [secret, setSecret] = useState<TokenCreated | null>(null);
  const [confirmCloseSecret, setConfirmCloseSecret] = useState(false);
  const [sampleTopic, setSampleTopic] = useState('');
  const [sampleTab, setSampleTab] = useState<SampleKind>('curl');
  const [revokeTarget, setRevokeTarget] = useState<TokenMeta | null>(null);
  const [revoking, setRevoking] = useState(false);

  const load = useCallback(
    async (silent = false) => {
      if (!silent) setStatus((current) => (current === 'ready' ? current : 'loading'));
      try {
        const [tokenData, topicData] = await Promise.all([listTokens(), listTopics()]);
        setTokens(tokenData.tokens);
        setTopics(topicData.topics);
        setStatus('ready');
        setError('');
        return topicData.topics;
      } catch (err) {
        setError(err instanceof Error ? err.message : t('tokens.loadFailed'));
        setStatus('error');
        return [];
      }
    },
    [t]
  );

  useEffect(() => {
    void load().then((items) => {
      if (items.length > 0) {
        setForm((current) => (current.exampleTopic ? current : emptyCreate(items[0].name)));
      }
    });
  }, [load]);

  const activeTokens = useMemo(() => tokens.filter((token) => !token.revoked_at), [tokens]);

  const openCreate = () => {
    const preferred = topics[0]?.name ?? '';
    setForm(emptyCreate(preferred));
    setFormError('');
    setCreateOpen(true);
  };

  const togglePermission = (value: string) => {
    setForm((current) => {
      const has = current.permissions.includes(value);
      return {
        ...current,
        permissions: has
          ? current.permissions.filter((item) => item !== value)
          : [...current.permissions, value]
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
      setFormError(t('tokens.toast.nameRequired'));
      return;
    }
    if (form.permissions.length === 0) {
      setFormError(t('tokens.toast.permissionRequired'));
      return;
    }
    if (patterns.length === 0) {
      setFormError(t('tokens.toast.patternRequired'));
      return;
    }
    setCreating(true);
    setFormError('');
    try {
      const created = await createToken({
        name,
        permissions: form.permissions,
        topic_patterns: patterns
      });
      setCreateOpen(false);
      setSecret(created);
      setSampleTopic(form.exampleTopic || patterns[0].replace(/\*$/, '') || 'demo');
      setSampleTab('curl');
      await load(true);
      push(t('tokens.toast.created'), 'success');
      notifyWorkspace();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : t('tokens.toast.createFailed'));
    } finally {
      setCreating(false);
    }
  };

  const handleCopy = async (value: string, successKey: MessageKey) => {
    const ok = await copyText(value);
    push(ok ? t(successKey) : t('common.copyFailed'), ok ? 'success' : 'danger');
  };

  const handleRevoke = async () => {
    if (!revokeTarget) return;
    setRevoking(true);
    try {
      await revokeToken(revokeTarget.id);
      push(t('tokens.toast.revoked', { name: revokeTarget.name }), 'success');
      setRevokeTarget(null);
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('tokens.toast.revokeFailed'), 'danger');
    } finally {
      setRevoking(false);
    }
  };

  const samples = useMemo(
    () => (secret ? buildSamples(secret.token, sampleTopic || 'demo') : null),
    [secret, sampleTopic, lang]
  );

  return (
    <div className="page">
      <PageHeader
        kicker={t('tokens.eyebrow')}
        title={t('tokens.title')}
        description={t('tokens.description')}
        actions={
          <>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => void load()}
              disabled={status === 'loading'}
            >
              <RefreshIcon size={16} />
              {t('tokens.refresh')}
            </button>
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              <KeyIcon size={16} />
              {t('tokens.create')}
            </button>
          </>
        }
      />

      <section className="panel access-guide">
        <div className="access-guide-head">
          <span className="mono eyebrow">{t('tokens.guide.eyebrow')}</span>
          <h2>{t('tokens.guide.title')}</h2>
          <p>{t('tokens.guide.body')}</p>
        </div>
        <ol className="access-steps">
          <li>
            <span className="mono">01</span>
            <div>
              <strong>{t('tokens.guide.step1')}</strong>
              <p>{t('tokens.guide.step1Body')}</p>
            </div>
          </li>
          <li>
            <span className="mono">02</span>
            <div>
              <strong>{t('tokens.guide.step2')}</strong>
              <p>{t('tokens.guide.step2Body')}</p>
            </div>
          </li>
          <li>
            <span className="mono">03</span>
            <div>
              <strong>{t('tokens.guide.step3')}</strong>
              <p>{t('tokens.guide.step3Body')}</p>
            </div>
          </li>
        </ol>
      </section>

      {status === 'error' ? (
        <InlineError message={error} onRetry={() => void load()} />
      ) : status === 'loading' ? (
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
          <h2>{t('tokens.empty.title')}</h2>
          <p>{t('tokens.empty.body')}</p>
          <div className="empty-actions">
            <button type="button" className="btn btn-primary" onClick={openCreate}>
              {t('tokens.empty.action')}
            </button>
          </div>
        </section>
      ) : (
        <>
          <div className="list-section-head">
            <h2>{t('tokens.list.title')}</h2>
            <span className="mono">
              {t('tokens.list.count', {
                active: activeTokens.length,
                revoked: tokens.length - activeTokens.length
              })}
            </span>
          </div>
          <div className="admin-list">
            {tokens.map((token) => (
              <article
                className={`panel token-card${token.revoked_at ? ' is-revoked' : ''}`}
                key={token.id}
              >
                <div className="token-main">
                  <span className="token-icon" aria-hidden="true">
                    <KeyIcon size={18} />
                  </span>
                  <div className="token-copy">
                    <div className="token-title">
                      <h3>{token.name}</h3>
                      {token.is_admin ? (
                        <span className="badge badge-signal">{t('tokens.badge.admin')}</span>
                      ) : token.revoked_at ? (
                        <span className="badge status-badge is-dead">
                          {t('tokens.badge.revoked')}
                        </span>
                      ) : (
                        <span className="badge status-badge is-success">
                          {t('tokens.badge.valid')}
                        </span>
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
                        {t('tokens.createdAt', { time: formatAbsolute(token.created_at) })}
                      </span>
                      <span className="meta-inline">
                        {token.last_used_at
                          ? t('tokens.lastUsed', { time: formatRelative(token.last_used_at) })
                          : t('tokens.neverUsed')}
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
                    {t('tokens.revoke')}
                  </button>
                </div>
              </article>
            ))}
          </div>
        </>
      )}

      <Dialog
        open={createOpen}
        eyebrow={t('tokens.form.eyebrow')}
        title={t('tokens.form.title')}
        description={t('tokens.form.description')}
        onClose={() => (creating ? undefined : setCreateOpen(false))}
        footer={
          <>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setCreateOpen(false)}
              disabled={creating}
            >
              {t('common.cancel')}
            </button>
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => void handleCreate()}
              disabled={creating}
            >
              {creating ? t('common.creating') : t('tokens.create')}
            </button>
          </>
        }
      >
        <div className="form-grid">
          <label className="field">
            <span className="field-label">{t('tokens.form.name')}</span>
            <input
              className="input"
              value={form.name}
              maxLength={64}
              placeholder={t('tokens.form.namePlaceholder')}
              onChange={(event) => setForm((current) => ({ ...current, name: event.target.value }))}
            />
          </label>
          <div className="field">
            <span className="field-label">{t('tokens.form.permission')}</span>
            <div className="choice-grid">
              {permissionOptions.map((option) => (
                <label
                  key={option.value}
                  className={`choice${form.permissions.includes(option.value) ? ' is-selected' : ''}`}
                >
                  <input
                    type="checkbox"
                    checked={form.permissions.includes(option.value)}
                    onChange={() => togglePermission(option.value)}
                  />
                  <span>
                    <strong>{t(option.labelKey)}</strong>
                    <small>{t(option.hintKey)}</small>
                  </span>
                </label>
              ))}
            </div>
          </div>
          <label className="field">
            <span className="field-label">{t('tokens.form.patterns')}</span>
            <input
              className="input"
              value={form.patterns}
              placeholder={t('tokens.form.patternsPlaceholder')}
              onChange={(event) =>
                setForm((current) => ({ ...current, patterns: event.target.value }))
              }
            />
            <span className="field-hint">{t('tokens.form.patternsHint')}</span>
          </label>
          <label className="field">
            <span className="field-label">{t('tokens.form.exampleTopic')}</span>
            <input
              className="input"
              list="chuanyan-topic-options"
              value={form.exampleTopic}
              placeholder="demo"
              onChange={(event) =>
                setForm((current) => ({ ...current, exampleTopic: event.target.value }))
              }
            />
            <datalist id="chuanyan-topic-options">
              {topics.map((topic) => (
                <option key={topic.name} value={topic.name} />
              ))}
            </datalist>
            <span className="field-hint">{t('tokens.form.exampleTopicHint')}</span>
          </label>
          {form.permissions.length > 0 && !form.permissions.includes('publish') && (
            <p className="form-notice">
              <ShieldIcon size={15} />
              {t('tokens.form.noPublish')}
            </p>
          )}
          {formError && <p className="form-error">{formError}</p>}
        </div>
      </Dialog>

      <Dialog
        open={Boolean(secret)}
        eyebrow={t('tokens.secret.eyebrow')}
        title={t('tokens.secret.title')}
        description={t('tokens.secret.description')}
        onClose={() => setConfirmCloseSecret(true)}
        footer={
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => {
              setSecret(null);
              setSampleTopic('');
            }}
          >
            {t('tokens.secret.savedClose')}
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
                onClick={() => void handleCopy(secret.token, 'tokens.toast.copiedToken')}
              >
                <CopyIcon size={15} />
                {t('tokens.secret.copy')}
              </button>
            </div>
            <p className="form-notice">
              <ShieldIcon size={15} />
              {t('tokens.secret.warning', { name: secret.name })}
            </p>

            <div className="sample-head">
              <span className="mono eyebrow">{t('tokens.secret.ready')}</span>
              <label className="sample-topic">
                <span>{t('tokens.secret.exampleTopic')}</span>
                <input
                  className="input"
                  list="chuanyan-topic-options"
                  value={sampleTopic}
                  onChange={(event) => setSampleTopic(event.target.value)}
                />
              </label>
            </div>
            <div
              className="segmented sample-tabs"
              role="tablist"
              aria-label={t('tokens.secret.tabsAria')}
            >
              {sampleTabs.map((tab) => (
                <button
                  key={tab.value}
                  type="button"
                  role="tab"
                  aria-selected={sampleTab === tab.value}
                  className={`segment${sampleTab === tab.value ? ' is-active' : ''}`}
                  onClick={() => setSampleTab(tab.value)}
                  title={t(tab.hintKey)}
                >
                  {t(tab.labelKey)}
                </button>
              ))}
            </div>
            <div className="sample-block">
              <pre className="command-block">{samples[sampleTab]}</pre>
              <button
                type="button"
                className="btn btn-secondary sample-copy"
                onClick={() => void handleCopy(samples[sampleTab], 'tokens.toast.copiedSample')}
              >
                <CopyIcon size={15} />
                {t('tokens.secret.copySample')}
              </button>
            </div>
            <p className="field-hint">{t('tokens.secret.sampleHint')}</p>
          </div>
        )}
      </Dialog>

      <ConfirmDialog
        open={Boolean(revokeTarget)}
        eyebrow={t('tokens.revoke.eyebrow')}
        title={t('tokens.revoke.title', { name: revokeTarget?.name ?? '' })}
        description={t('tokens.revoke.body')}
        confirmLabel={t('tokens.revoke.confirm')}
        danger
        busy={revoking}
        onCancel={() => setRevokeTarget(null)}
        onConfirm={() => void handleRevoke()}
      />

      <ConfirmDialog
        open={confirmCloseSecret}
        title={t('tokens.closeSecret.title')}
        description={t('tokens.closeSecret.body')}
        confirmLabel={t('tokens.closeSecret.confirm')}
        danger
        onCancel={() => setConfirmCloseSecret(false)}
        onConfirm={() => {
          setConfirmCloseSecret(false);
          setSecret(null);
          setSampleTopic('');
        }}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
