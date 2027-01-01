<script lang="ts">
  import { publishTestMessage } from '../../api/messages';
  import type { TopicSummary } from '../../api/types';
  import { t } from '../i18n.svelte';
  import type { MessageKey } from '../../i18n/messages';
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';

  let {
    open,
    topics,
    onClose,
    onSent
  }: {
    open: boolean;
    topics: TopicSummary[];
    onClose: () => void;
    onSent: (topic: string) => void;
  } = $props();

  const priorityKeys: Array<{ value: number; labelKey: MessageKey }> = [
    { value: 1, labelKey: 'priority.1' },
    { value: 2, labelKey: 'priority.2' },
    { value: 3, labelKey: 'priority.3' },
    { value: 4, labelKey: 'priority.4' },
    { value: 5, labelKey: 'priority.5' }
  ];

  let topic = $state('test');
  let title = $state('');
  let message = $state('');
  let priority = $state(3);
  let tags = $state('');
  let markdown = $state(false);
  let busy = $state(false);
  let error = $state('');

  // 打开时清空上次的内联错误（原 useEffect [open]）。
  $effect(() => {
    if (open) error = '';
  });

  async function submit(): Promise<void> {
    error = '';
    if (!topic.trim()) {
      error = t('test.topicRequired');
      return;
    }
    if (!message.trim()) {
      error = t('test.bodyRequired');
      return;
    }
    busy = true;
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
      message = '';
      title = '';
      onClose();
    } catch (cause) {
      error = cause instanceof Error ? cause.message : t('test.failed');
    } finally {
      busy = false;
    }
  }
</script>

{#snippet footerSnippet()}
  <button type="button" class="btn btn-secondary" onclick={onClose} disabled={busy}>
    {t('common.cancel')}
  </button>
  <button type="button" class="btn btn-primary" onclick={() => void submit()} disabled={busy}>
    <Icon name="Send" size={16} />
    {busy ? t('test.sending') : t('test.send')}
  </button>
{/snippet}

<Dialog
  {open}
  eyebrow={t('test.eyebrow')}
  title={t('test.title')}
  description={t('test.description')}
  onClose={busy ? () => {} : onClose}
  footer={footerSnippet}
>
  <div class="form-grid">
    <label class="field">
      <span class="field-label">{t('test.topic')}</span>
      <input
        class="input mono"
        list="publish-topic-options"
        bind:value={topic}
        placeholder="builds"
        autocomplete="off"
      />
      <datalist id="publish-topic-options">
        {#each topics as item (item.name)}
          <option value={item.name}></option>
        {/each}
      </datalist>
      <span class="field-hint">{t('test.topicHint')}</span>
    </label>

    <label class="field">
      <span class="field-label">{t('test.titleLabel')}</span>
      <input class="input" bind:value={title} placeholder={t('test.titlePlaceholder')} />
    </label>

    <label class="field">
      <span class="field-label">{t('test.body')}</span>
      <textarea
        class="input textarea"
        rows="5"
        bind:value={message}
        placeholder={t('test.bodyPlaceholder')}></textarea>
    </label>

    <div class="form-row">
      <label class="field">
        <span class="field-label">{t('test.priority')}</span>
        <select class="input" bind:value={priority}>
          {#each priorityKeys as item (item.value)}
            <option value={item.value}>{t(item.labelKey)}</option>
          {/each}
        </select>
      </label>
      <label class="field">
        <span class="field-label">{t('test.tags')}</span>
        <input class="input" bind:value={tags} placeholder="ci, release" />
      </label>
    </div>

    <label class="checkbox-field">
      <input type="checkbox" bind:checked={markdown} />
      <span>{t('test.markdown')}</span>
    </label>

    {#if error}
      <p class="form-error" role="alert">{error}</p>
    {/if}
  </div>
</Dialog>
