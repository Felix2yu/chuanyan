import { useEffect, useState } from 'react';

import { publishTestMessage } from '../api/messages';
import type { TopicSummary } from '../api/types';
import { useI18n } from '../i18n/I18nProvider';
import type { MessageKey } from '../i18n/messages';
import { Dialog } from './Dialog';
import { SendIcon } from './Icons';

const priorityKeys: Array<{ value: number; labelKey: MessageKey }> = [
  { value: 1, labelKey: 'priority.1' },
  { value: 2, labelKey: 'priority.2' },
  { value: 3, labelKey: 'priority.3' },
  { value: 4, labelKey: 'priority.4' },
  { value: 5, labelKey: 'priority.5' }
];

export function TestMessageDialog({
  open,
  topics,
  onClose,
  onSent
}: {
  open: boolean;
  topics: TopicSummary[];
  onClose: () => void;
  onSent: (topic: string) => void;
}) {
  const { t } = useI18n();
  const [topic, setTopic] = useState('test');
  const [title, setTitle] = useState('');
  const [message, setMessage] = useState('');
  const [priority, setPriority] = useState(3);
  const [tags, setTags] = useState('');
  const [markdown, setMarkdown] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    setError('');
  }, [open]);

  const submit = async () => {
    setError('');
    if (!topic.trim()) {
      setError(t('test.topicRequired'));
      return;
    }
    if (!message.trim()) {
      setError(t('test.bodyRequired'));
      return;
    }
    setBusy(true);
    try {
      await publishTestMessage({
        topic: topic.trim(),
        title: title.trim(),
        message,
        priority,
        tags: tags
          .split(/[,，\s]+/)
          .map((tag) => tag.trim())
          .filter(Boolean),
        markdown
      });
      onSent(topic.trim());
      setMessage('');
      setTitle('');
      onClose();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : t('test.failed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      eyebrow={t('test.eyebrow')}
      title={t('test.title')}
      description={t('test.description')}
      onClose={busy ? () => {} : onClose}
      footer={
        <>
          <button type="button" className="btn btn-secondary" onClick={onClose} disabled={busy}>
            {t('common.cancel')}
          </button>
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => void submit()}
            disabled={busy}
          >
            <SendIcon size={16} />
            {busy ? t('test.sending') : t('test.send')}
          </button>
        </>
      }
    >
      <div className="form-grid">
        <label className="field">
          <span className="field-label">{t('test.topic')}</span>
          <input
            className="input mono"
            list="publish-topic-options"
            value={topic}
            onChange={(event) => setTopic(event.target.value)}
            placeholder="builds"
            autoComplete="off"
          />
          <datalist id="publish-topic-options">
            {topics.map((item) => (
              <option key={item.name} value={item.name} />
            ))}
          </datalist>
          <span className="field-hint">{t('test.topicHint')}</span>
        </label>

        <label className="field">
          <span className="field-label">{t('test.titleLabel')}</span>
          <input
            className="input"
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            placeholder={t('test.titlePlaceholder')}
          />
        </label>

        <label className="field">
          <span className="field-label">{t('test.body')}</span>
          <textarea
            className="input textarea"
            rows={5}
            value={message}
            onChange={(event) => setMessage(event.target.value)}
            placeholder={t('test.bodyPlaceholder')}
          />
        </label>

        <div className="form-row">
          <label className="field">
            <span className="field-label">{t('test.priority')}</span>
            <select
              className="input"
              value={priority}
              onChange={(event) => setPriority(Number(event.target.value))}
            >
              {priorityKeys.map((item) => (
                <option key={item.value} value={item.value}>
                  {t(item.labelKey)}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span className="field-label">{t('test.tags')}</span>
            <input
              className="input"
              value={tags}
              onChange={(event) => setTags(event.target.value)}
              placeholder="ci, release"
            />
          </label>
        </div>

        <label className="checkbox-field">
          <input
            type="checkbox"
            checked={markdown}
            onChange={(event) => setMarkdown(event.target.checked)}
          />
          <span>{t('test.markdown')}</span>
        </label>

        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </Dialog>
  );
}
