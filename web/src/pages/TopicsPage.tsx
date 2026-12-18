import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';

import {
  clearTopic,
  createTopic,
  deleteTopic,
  discoverApps,
  listTopics,
  updateTopic,
  type TopicPatch
} from '../api/admin';
import type { DiscoveredApp, TopicSummary } from '../api/types';
import { ConfirmDialog, Dialog } from '../components/Dialog';
import { InlineError, Skeleton } from '../components/Feedback';
import { HashIcon, RefreshIcon, SearchIcon, TrashIcon } from '../components/Icons';
import { PageHeader } from '../components/PageHeader';
import { ToastViewport, useToast } from '../components/Toast';
import { notifyWorkspace } from '../hooks/useEventStream';
import { useI18n } from '../i18n/I18nProvider';
import { translate, type MessageKey } from '../i18n/messages';
import { formatDuration, formatNumber, formatRelative } from '../lib/format';

type RetentionMode = 'inherit' | 'forever' | 'duration';

const modeLabels: Record<RetentionMode, MessageKey> = {
  inherit: 'message.retention.inherit',
  forever: 'message.retention.forever',
  duration: 'message.retention.duration'
};

type DurationUnit = 'minute' | 'hour' | 'day';

const unitSeconds: Record<DurationUnit, number> = {
  minute: 60,
  hour: 3600,
  day: 86400
};

/** 把秒数折算成尽量整齐的“数值 + 单位”，便于编辑。 */
function splitDuration(seconds: number): { value: number; unit: DurationUnit } {
  if (seconds > 0 && seconds % 86400 === 0) return { value: seconds / 86400, unit: 'day' };
  if (seconds > 0 && seconds % 3600 === 0) return { value: seconds / 3600, unit: 'hour' };
  return { value: Math.max(1, Math.round(seconds / 60)), unit: 'minute' };
}

function retentionText(topic: TopicSummary): string {
  if (topic.retention_mode === 'forever') return translate('topics.retention.forever');
  if (topic.retention_mode === 'inherit') {
    return translate('topics.retention.inherit', {
      duration: formatDuration(topic.effective_retention_seconds)
    });
  }
  return translate('topics.retention.after', {
    duration: formatDuration(topic.effective_retention_seconds)
  });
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
  const { t } = useI18n();
  const [topics, setTopics] = useState<TopicSummary[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [error, setError] = useState('');
  const [editor, setEditor] = useState<EditorState | null>(null);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState('');
  const [clearTarget, setClearTarget] = useState<TopicSummary | null>(null);
  const [clearing, setClearing] = useState(false);
  const [discoverOpen, setDiscoverOpen] = useState(false);
  const [discoverData, setDiscoverData] = useState<{ root: string; apps: DiscoveredApp[] } | null>(
    null
  );
  const [discoverLoading, setDiscoverLoading] = useState(false);
  const [discoverError, setDiscoverError] = useState('');
  const [createOpen, setCreateOpen] = useState(false);
  const [createForm, setCreateForm] = useState({ name: '', displayName: '', description: '' });
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState('');
  const [deleteTarget, setDeleteTarget] = useState<TopicSummary | null>(null);
  const [deleting, setDeleting] = useState(false);

  const load = useCallback(async (silent = false) => {
    if (!silent) setStatus((current) => (current === 'ready' ? current : 'loading'));
    try {
      const data = await listTopics();
      setTopics(data.topics);
      setStatus('ready');
      setError('');
    } catch (err) {
      setError(err instanceof Error ? err.message : t('topics.loadFailed'));
      setStatus('error');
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
          ? '—'
          : formatDuration(
              Math.min(
                ...topics.map(
                  (topic) => topic.effective_retention_seconds || Number.MAX_SAFE_INTEGER
                )
              )
            )
    }),
    [topics]
  );

  const openEditor = (topic: TopicSummary) => {
    const duration = splitDuration(topic.retention_seconds);
    setEditor({
      topic,
      displayName: topic.display_name,
      description: topic.description,
      mode: (topic.retention_mode as RetentionMode) || 'inherit',
      durationValue: topic.retention_seconds > 0 ? duration.value : 7,
      durationUnit: topic.retention_seconds > 0 ? duration.unit : 'day'
    });
    setFormError('');
  };

  const handleSave = async () => {
    if (!editor) return;
    if (
      editor.mode === 'duration' &&
      (!Number.isFinite(editor.durationValue) || editor.durationValue <= 0)
    ) {
      setFormError(t('topics.toast.durationInvalid'));
      return;
    }
    const patch: TopicPatch = {
      display_name: editor.displayName.trim(),
      description: editor.description.trim(),
      retention_mode: editor.mode
    };
    if (editor.mode === 'duration') {
      patch.retention_seconds = Math.round(editor.durationValue * unitSeconds[editor.durationUnit]);
    } else if (editor.mode === 'forever') {
      patch.retention_seconds = 0;
    }
    setSaving(true);
    setFormError('');
    try {
      const updated = await updateTopic(editor.topic.name, patch);
      setTopics((current) => current.map((item) => (item.name === updated.name ? updated : item)));
      setEditor(null);
      push(t('topics.toast.saved'), 'success');
      notifyWorkspace();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : t('topics.toast.saveFailed'));
    } finally {
      setSaving(false);
    }
  };

  const handleCreate = async () => {
    const name = createForm.name.trim();
    if (!name) {
      setCreateError(t('topics.toast.nameRequired'));
      return;
    }
    setCreating(true);
    setCreateError('');
    try {
      await createTopic({
        name,
        display_name: createForm.displayName.trim(),
        description: createForm.description.trim()
      });
      setCreateOpen(false);
      setCreateForm({ name: '', displayName: '', description: '' });
      await load(true);
      notifyWorkspace();
      push(t('topics.toast.created', { name }), 'success');
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : t('topics.toast.createFailed'));
    } finally {
      setCreating(false);
    }
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const result = await deleteTopic(deleteTarget.name);
      push(
        t('topics.toast.deleted', {
          name: deleteTarget.name,
          count: formatNumber(result.messages)
        }),
        'success'
      );
      setDeleteTarget(null);
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('topics.toast.deleteFailed'), 'danger');
    } finally {
      setDeleting(false);
    }
  };

  const handleClear = async () => {
    if (!clearTarget) return;
    setClearing(true);
    try {
      const result = await clearTopic(clearTarget.name);
      push(t('topics.toast.cleared', { count: formatNumber(result.cleared) }), 'success');
      setClearTarget(null);
      await load(true);
      notifyWorkspace();
    } catch (err) {
      push(err instanceof Error ? err.message : t('topics.toast.clearFailed'), 'danger');
    } finally {
      setClearing(false);
    }
  };

  const runDiscover = useCallback(async () => {
    setDiscoverLoading(true);
    setDiscoverError('');
    try {
      const data = await discoverApps();
      setDiscoverData(data);
    } catch (err) {
      setDiscoverError(err instanceof Error ? err.message : t('topics.discover.failed'));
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
        kicker={t('topics.eyebrow')}
        title={t('topics.title')}
        description={t('topics.description')}
        actions={
          <div className="page-actions-group">
            <button type="button" className="btn btn-primary" onClick={() => setCreateOpen(true)}>
              <HashIcon size={16} />
              {t('topics.new')}
            </button>
            <button type="button" className="btn btn-secondary" onClick={openDiscover}>
              <SearchIcon size={16} />
              {t('topics.discover')}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => void load()}
              disabled={status === 'loading'}
            >
              <RefreshIcon size={16} />
              {t('topics.refresh')}
            </button>
          </div>
        }
      />

      <div className="stat-grid">
        <div className="stat-card">
          <span className="mono stat-label">{t('topics.stat.topics')}</span>
          <span className="stat-value">{formatNumber(totals.topics)}</span>
          <span className="stat-hint">{t('topics.stat.topicsHint')}</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">{t('topics.stat.messages')}</span>
          <span className="stat-value">{formatNumber(totals.messages)}</span>
          <span className="stat-hint">{t('topics.stat.messagesHint')}</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">{t('topics.stat.unread')}</span>
          <span className="stat-value">{formatNumber(totals.unread)}</span>
          <span className="stat-hint">{t('topics.stat.unreadHint')}</span>
        </div>
        <div className="stat-card">
          <span className="mono stat-label">{t('topics.stat.cleanup')}</span>
          <span className="stat-value stat-value--text">{totals.shortestRetention}</span>
          <span className="stat-hint">{t('topics.stat.cleanupHint')}</span>
        </div>
      </div>

      {status === 'error' ? (
        <InlineError message={error} onRetry={() => void load()} />
      ) : status === 'loading' ? (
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
          <h2>{t('topics.empty.title')}</h2>
          <p>{t('topics.empty.body')}</p>
          <div className="empty-actions">
            <Link className="btn btn-primary" to="/inbox">
              {t('topics.empty.action')}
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
                    {topic.display_name && (
                      <span className="mono topic-admin-slug">{topic.name}</span>
                    )}
                  </div>
                  <p className="topic-admin-desc">
                    {topic.description || t('topics.noDescription')}
                  </p>
                  <div className="topic-admin-meta">
                    <span className="chip mono">
                      {t(
                        modeLabels[(topic.retention_mode as RetentionMode) || 'inherit'] ??
                          'message.retention.inherit'
                      )}
                    </span>
                    <span className="meta-inline">{retentionText(topic)}</span>
                    <span className="meta-inline">·</span>
                    <span className="meta-inline">
                      {t('topics.messageCount', { count: formatNumber(topic.message_count) })}
                    </span>
                    {topic.unread_count > 0 && (
                      <span className="badge badge-signal">
                        {t('topics.unreadBadge', { count: formatNumber(topic.unread_count) })}
                      </span>
                    )}
                    {topic.last_message_at && (
                      <span className="meta-inline">
                        {t('topics.lastMessage', { time: formatRelative(topic.last_message_at) })}
                      </span>
                    )}
                  </div>
                </div>
              </div>
              <div className="topic-admin-actions">
                <button
                  type="button"
                  className="btn btn-secondary"
                  onClick={() => openEditor(topic)}
                >
                  {t('common.edit')}
                </button>
                <button
                  type="button"
                  className="btn btn-danger-ghost"
                  onClick={() => setClearTarget(topic)}
                  disabled={topic.message_count === 0}
                >
                  <TrashIcon size={15} />
                  {t('topics.clear')}
                </button>
                <button
                  type="button"
                  className="btn btn-danger-ghost"
                  onClick={() => setDeleteTarget(topic)}
                >
                  {t('common.delete')}
                </button>
              </div>
            </article>
          ))}
        </div>
      )}

      <Dialog
        open={discoverOpen}
        eyebrow={t('topics.discover.eyebrow')}
        title={t('topics.discover.title')}
        description={t('topics.discover.description')}
        onClose={() => setDiscoverOpen(false)}
        footer={
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => void runDiscover()}
            disabled={discoverLoading}
          >
            <RefreshIcon size={15} />
            {t('topics.discover.rescan')}
          </button>
        }
      >
        {discoverError && <p className="form-error">{discoverError}</p>}
        {discoverLoading && <p className="discovery-hint">{t('topics.discover.scanning')}</p>}
        {!discoverLoading && !discoverError && discoverData && (
          <>
            <p className="discovery-hint mono">
              {t('topics.discover.root', {
                root: discoverData.root || t('topics.discover.notConfigured')
              })}
            </p>
            {discoverData.apps.length === 0 ? (
              <p className="discovery-hint">{t('topics.discover.none')}</p>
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
                      <span className={app.registered ? 'badge is-registered' : 'badge'}>
                        {app.registered
                          ? t('topics.discover.registered')
                          : t('topics.discover.unregistered')}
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
        eyebrow={t('topics.editor.eyebrow')}
        title={editor ? t('topics.editor.title', { name: editor.topic.name }) : t('common.edit')}
        description={t('topics.editor.description')}
        onClose={() => (saving ? undefined : setEditor(null))}
        footer={
          <>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() => setEditor(null)}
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
              {saving ? t('common.saving') : t('topics.editor.save')}
            </button>
          </>
        }
      >
        {editor && (
          <div className="form-grid">
            <label className="field">
              <span className="field-label">{t('topics.editor.displayName')}</span>
              <input
                className="input"
                value={editor.displayName}
                maxLength={120}
                placeholder={editor.topic.name}
                onChange={(event) =>
                  setEditor((current) =>
                    current ? { ...current, displayName: event.target.value } : current
                  )
                }
              />
              <span className="field-hint">{t('topics.editor.displayHint')}</span>
            </label>
            <label className="field">
              <span className="field-label">{t('topics.editor.descriptionLabel')}</span>
              <textarea
                className="input textarea"
                value={editor.description}
                maxLength={2000}
                placeholder={t('topics.editor.descriptionPlaceholder')}
                onChange={(event) =>
                  setEditor((current) =>
                    current ? { ...current, description: event.target.value } : current
                  )
                }
              />
            </label>
            <label className="field">
              <span className="field-label">{t('topics.editor.retention')}</span>
              <select
                className="input"
                value={editor.mode}
                onChange={(event) =>
                  setEditor((current) =>
                    current ? { ...current, mode: event.target.value as RetentionMode } : current
                  )
                }
              >
                <option value="inherit">{t('message.retention.inherit')}</option>
                <option value="forever">{t('message.retention.forever')}</option>
                <option value="duration">{t('message.retention.duration')}</option>
              </select>
              <span className="field-hint">
                {t('topics.editor.retentionHint', {
                  duration: formatDuration(editor.topic.effective_retention_seconds)
                })}
              </span>
            </label>
            {editor.mode === 'duration' && (
              <div className="form-row">
                <label className="field">
                  <span className="field-label">{t('topics.editor.duration')}</span>
                  <input
                    className="input"
                    type="number"
                    min={1}
                    value={editor.durationValue}
                    onChange={(event) =>
                      setEditor((current) =>
                        current
                          ? { ...current, durationValue: Number(event.target.value) }
                          : current
                      )
                    }
                  />
                </label>
                <label className="field">
                  <span className="field-label">{t('topics.editor.unit')}</span>
                  <select
                    className="input"
                    value={editor.durationUnit}
                    onChange={(event) =>
                      setEditor((current) =>
                        current
                          ? { ...current, durationUnit: event.target.value as DurationUnit }
                          : current
                      )
                    }
                  >
                    <option value="minute">{t('unit.minute')}</option>
                    <option value="hour">{t('unit.hour')}</option>
                    <option value="day">{t('unit.day')}</option>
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
        eyebrow={t('topics.clear.eyebrow')}
        title={t('topics.clear.title', {
          name: clearTarget?.display_name || clearTarget?.name || ''
        })}
        description={<>{t('topics.clear.body')}</>}
        confirmLabel={t('topics.clear.confirm')}
        danger
        busy={clearing}
        onCancel={() => setClearTarget(null)}
        onConfirm={() => void handleClear()}
      />

      <Dialog
        open={createOpen}
        eyebrow={t('topics.create.eyebrow')}
        title={t('topics.create.title')}
        description={t('topics.create.description')}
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
              {creating ? t('common.creating') : t('topics.create.confirm')}
            </button>
          </>
        }
      >
        <div className="form-grid">
          <label className="field">
            <span className="field-label">{t('topics.create.name')}</span>
            <input
              className="input mono"
              value={createForm.name}
              maxLength={64}
              placeholder={t('topics.create.namePlaceholder')}
              onChange={(event) =>
                setCreateForm((current) => ({ ...current, name: event.target.value }))
              }
            />
            <span className="field-hint">{t('topics.create.nameHint')}</span>
          </label>
          <label className="field">
            <span className="field-label">{t('topics.create.displayName')}</span>
            <input
              className="input"
              value={createForm.displayName}
              maxLength={120}
              onChange={(event) =>
                setCreateForm((current) => ({ ...current, displayName: event.target.value }))
              }
            />
          </label>
          <label className="field">
            <span className="field-label">{t('topics.create.descriptionLabel')}</span>
            <textarea
              className="input"
              rows={3}
              value={createForm.description}
              maxLength={2000}
              onChange={(event) =>
                setCreateForm((current) => ({ ...current, description: event.target.value }))
              }
            />
          </label>
          {createError && <p className="form-error">{createError}</p>}
        </div>
      </Dialog>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={t('topics.delete.title', {
          name: deleteTarget?.display_name || deleteTarget?.name || ''
        })}
        description={t('topics.delete.body', {
          count: formatNumber(deleteTarget?.message_count ?? 0)
        })}
        confirmLabel={t('topics.delete.confirm')}
        danger
        busy={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleDelete()}
      />

      <ToastViewport toast={toast} />
    </div>
  );
}
