import type { MessageItem } from '../api/types';
import { translate } from '../i18n/messages';
import {
  emojiList,
  formatAbsolute,
  formatBytes,
  formatRelative,
  unmatchedTags
} from '../lib/format';
import { FileIcon, PinIcon } from './Icons';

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

function titleOf(item: MessageItem): string {
  if (item.title.trim()) return item.title.trim();
  const firstLine = stripInlineMarkdown(item.message).split(/[。！？.!?\n]/)[0];
  return firstLine || translate('messageRow.untitled');
}

/** 列表摘要：按行清洗 Markdown 结构，跳过表格行与重复标题。 */
function excerptOf(item: MessageItem): string {
  const title = titleOf(item);
  const lines = item.message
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

export function MessageRow({
  item,
  active,
  onOpen,
  onTogglePin,
  pinning,
  selectMode = false,
  selected = false,
  onSelect
}: {
  item: MessageItem;
  active: boolean;
  onOpen: () => void;
  onTogglePin: () => void;
  pinning: boolean;
  selectMode?: boolean;
  selected?: boolean;
  onSelect?: () => void;
}) {
  const tags = unmatchedTags(item.tags);
  const emojis = emojiList(item.tags).join(' ');
  const visibleTags = tags.slice(0, 3);
  const extraTags = tags.length - visibleTags.length;
  const excerpt = excerptOf(item);

  return (
    <article
      className={`message-row prio-${item.priority}${item.read ? '' : ' is-unread'}${
        active ? ' is-active' : ''
      }${item.pinned ? ' is-pinned' : ''}`}
    >
      {selectMode && (
        <input
          type="checkbox"
          className="row-select"
          checked={selected}
          onChange={() => onSelect?.()}
          aria-label={translate('messageRow.select')}
        />
      )}
      <button type="button" className="message-hit" onClick={onOpen} aria-current={active}>
        <span className="unread-dot" aria-hidden="true" />
        <span className="message-main">
          <span className="message-line">
            <span className="message-title">
              {emojis && (
                <span className="title-emojis" aria-hidden="true">
                  {emojis}
                </span>
              )}
              {titleOf(item)}
            </span>
            <time
              className="mono message-time"
              dateTime={new Date(item.time * 1000).toISOString()}
              title={formatAbsolute(item.time)}
            >
              {formatRelative(item.time)}
            </time>
          </span>
          {excerpt && <span className="message-excerpt">{excerpt}</span>}
          <span className="message-foot">
            <span className="topic-chip mono">#{item.topic}</span>
            {visibleTags.map((tag) => (
              <span key={tag} className="tag-chip">
                {tag}
              </span>
            ))}
            {extraTags > 0 && <span className="tag-chip tag-more">+{extraTags}</span>}
            {item.attachment && (
              <span className="meta-inline">
                <FileIcon size={13} />
                {formatBytes(item.attachment.size)}
              </span>
            )}
            <span className="sr-only">
              {translate(item.read ? 'messageRow.priority' : 'messageRow.priorityUnread', {
                priority: item.priority
              })}
            </span>
          </span>
        </span>
      </button>
      <button
        type="button"
        className={`row-pin${item.pinned ? ' is-pinned' : ''}`}
        onClick={onTogglePin}
        disabled={pinning}
        aria-pressed={item.pinned}
        aria-label={translate(item.pinned ? 'message.unpin' : 'message.pin')}
        title={translate(item.pinned ? 'message.unpin' : 'message.pin')}
      >
        <PinIcon size={15} />
      </button>
    </article>
  );
}
