<script lang="ts">
  // 列表摘要：按行清洗 Markdown 结构，跳过表格行与重复标题。
  import type { MessageItem } from '../../api/types';
  import { t } from '../i18n.svelte';
  import { emojiList, formatAbsolute, formatBytes, formatRelative, unmatchedTags } from '../format';
  import Icon from './Icon.svelte';

  let {
    item,
    active,
    onOpen,
    onTogglePin,
    pinning,
    selectMode = false,
    selected = false,
    onSelect = undefined
  }: {
    item: MessageItem;
    active: boolean;
    onOpen: () => void;
    onTogglePin: () => void;
    pinning: boolean;
    selectMode?: boolean;
    selected?: boolean;
    onSelect?: () => void;
  } = $props();

  function stripInlineMarkdown(value: string): string {
    return value
      .replace(/```[\s\S]*?```/g, ' ')
      .replace(/<[^>]*>/g, '')
      .replace(/^\s{0,3}#{1,6}\s+/gm, '')
      .replace(/^\s{0,3}>\s?/gm, '')
      .replace(/^\s*[-*+]\s+/gm, '')
      .replace(/^\s*\d+\.\s+/gm, '')
      .replace(/^\s*\|?[\s:|-]{3,}\|?\s*$/gm, ' ')
      .replace(/\|/g, ' ')
      .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
      .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
      .replace(/[`*_~]+/g, '')
      .replace(/\s+/g, ' ')
      .trim();
  }

  function titleOf(target: MessageItem): string {
    if (target.title.trim()) return target.title.trim();
    const firstLine = stripInlineMarkdown(target.message).split(/[。！？.!?\n]/)[0];
    return firstLine || t('messageRow.untitled');
  }

  /** 列表摘要：按行清洗 Markdown 结构，跳过表格行与重复标题。 */
  function excerptOf(target: MessageItem): string {
    const title = titleOf(target);
    const lines = target.message
      .replace(/```[\s\S]*?```/g, ' ')
      .replace(/<(script|style)[\s\S]*?<\/\1>/gi, ' ')
      .replace(/<[^>]*>/g, '')
      .split(/\n+/)
      .map((line) => line.trim())
      .filter((line) => line && !line.startsWith('|') && !/^[\s:|-]{3,}$/.test(line))
      .map((line) =>
        line
          .replace(/^#{1,6}\s+/, '')
          .replace(/^>\s?/, '')
          .replace(/^[-*+]\s+/, '')
          .replace(/^\d+\.\s+/, '')
          .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
          .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
          .replace(/[`*_~]+/g, '')
          .replace(/\s+/g, ' ')
          .trim()
      )
      .filter((line) => line && line !== title);
    const body = lines.join(' · ');
    if (!body) return '';
    return body.length > 140 ? `${body.slice(0, 140)}…` : body;
  }

  const tags = $derived(unmatchedTags(item.tags));
  const emojis = $derived(emojiList(item.tags).join(' '));
  const visibleTags = $derived(tags.slice(0, 3));
  const extraTags = $derived(tags.length - visibleTags.length);
  const excerpt = $derived(excerptOf(item));
  const title = $derived(titleOf(item));
</script>

<article
  class="message-row prio-{item.priority}{item.read ? '' : ' is-unread'}{active
    ? ' is-active'
    : ''}{item.pinned ? ' is-pinned' : ''}"
>
  {#if selectMode}
    <input
      type="checkbox"
      class="row-select"
      checked={selected}
      onchange={() => onSelect?.()}
      aria-label={t('messageRow.select')}
    />
  {/if}
  <button type="button" class="message-hit" onclick={onOpen} aria-current={active}>
    <span class="unread-dot" aria-hidden="true"></span>
    <span class="message-main">
      <span class="message-line">
        <span class="message-title">
          {#if emojis}
            <span class="title-emojis" aria-hidden="true">{emojis}</span>
          {/if}
          {title}
        </span>
        <time
          class="mono message-time"
          datetime={new Date(item.time * 1000).toISOString()}
          title={formatAbsolute(item.time)}
        >
          {formatRelative(item.time)}
        </time>
      </span>
      {#if excerpt}<span class="message-excerpt">{excerpt}</span>{/if}
      <span class="message-foot">
        <span class="topic-chip mono">#{item.topic}</span>
        {#each visibleTags as tag (tag)}
          <span class="tag-chip">{tag}</span>
        {/each}
        {#if extraTags > 0}<span class="tag-chip tag-more">+{extraTags}</span>{/if}
        {#if item.attachment}
          <span class="meta-inline">
            <Icon name="File" size={13} />
            {formatBytes(item.attachment.size)}
          </span>
        {/if}
        <span class="sr-only">
          {t(item.read ? 'messageRow.priority' : 'messageRow.priorityUnread', {
            priority: item.priority
          })}
        </span>
      </span>
    </span>
  </button>
  <button
    type="button"
    class="row-pin{item.pinned ? ' is-pinned' : ''}"
    onclick={onTogglePin}
    disabled={pinning}
    aria-pressed={item.pinned}
    aria-label={t(item.pinned ? 'message.unpin' : 'message.pin')}
    title={t(item.pinned ? 'message.unpin' : 'message.pin')}
  >
    <Icon name="Pin" size={15} />
  </button>
</article>
