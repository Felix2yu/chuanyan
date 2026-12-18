// 时间、体积与附件的展示辅助：保持列表紧凑，同时保留可读的绝对时间。
import emojiMap from './emojisMapped';
import { getLang, translate } from '../i18n/messages';

const minute = 60;
const hour = 60 * minute;
const day = 24 * hour;

function pad(value: number): string {
  return value < 10 ? `0${value}` : String(value);
}

function toDate(unix: number): Date {
  return new Date(unix * 1000);
}

export function formatClock(unix: number): string {
  const date = toDate(unix);
  return `${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/** 完整时间，用于 title 提示与详情页。 */
export function formatAbsolute(unix: number): string {
  const date = toDate(unix);
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(
    date.getHours()
  )}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

/** 相对时间：刚刚 / N 分钟前 / 今天 HH:mm / 昨天 HH:mm / MM-DD / YYYY-MM-DD。 */
export function formatRelative(unix: number, now = Date.now()): string {
  const seconds = Math.floor(now / 1000) - unix;
  if (seconds < 45) return translate('format.justNow');
  if (seconds < hour) {
    return translate('format.minutesAgo', { value: Math.max(1, Math.floor(seconds / minute)) });
  }
  const date = toDate(unix);
  const today = new Date(now);
  const sameDay =
    date.getFullYear() === today.getFullYear() &&
    date.getMonth() === today.getMonth() &&
    date.getDate() === today.getDate();
  if (sameDay) return translate('format.today', { time: formatClock(unix) });
  if (seconds < 2 * day) return translate('format.yesterday', { time: formatClock(unix) });
  if (date.getFullYear() === today.getFullYear()) {
    return `${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
  }
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/** 转为 “2 小时 / 3 天” 之类的可读时长。 */
export function formatDuration(seconds: number): string {
  if (seconds <= 0) return translate('format.unlimited');
  if (seconds < minute) return translate('format.seconds', { value: seconds });
  if (seconds < hour) return translate('format.minutes', { value: Math.round(seconds / minute) });
  if (seconds < day) return translate('format.hours', { value: Math.round(seconds / hour) });
  return translate('format.days', { value: Math.round(seconds / day) });
}

export function formatBytes(bytes: number | undefined): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  let value = bytes;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  const digits = value >= 100 || index === 0 ? 0 : 1;
  return `${value.toFixed(digits)} ${units[index]}`;
}

export function formatNumber(value: number | undefined): string {
  if (value === undefined || value === null) return '—';
  return value.toLocaleString(getLang() === 'en' ? 'en-US' : 'zh-CN');
}

/** 附件可能带有发布时的绝对地址；同源部署时只取路径，避免反代下主机不一致。 */
export function attachmentPath(url: string): string {
  try {
    const parsed = new URL(url, window.location.origin);
    if (parsed.pathname.startsWith('/file/')) {
      return `${parsed.pathname}${parsed.search}`;
    }
    if (parsed.origin === window.location.origin) {
      return `${parsed.pathname}${parsed.search}`;
    }
    return parsed.toString();
  } catch {
    return url;
  }
}

// 与后端 inlineSafeImageTypes 保持一致：只有光栅图允许内联，SVG/HTML 强制下载。
const inlineImageTypes = new Set([
  'image/png',
  'image/jpeg',
  'image/gif',
  'image/webp',
  'image/avif',
  'image/bmp',
  'image/x-icon',
  'image/vnd.microsoft.icon'
]);

export function isImageType(type: string | undefined): boolean {
  if (!type) return false;
  const mediaType = type.split(';')[0].trim().toLowerCase();
  return inlineImageTypes.has(mediaType);
}

export function isMarkdownType(type: string | undefined): boolean {
  if (!type) return false;
  return type.toLowerCase().includes('markdown') || type.toLowerCase().includes('text/x-markdown');
}

/** 标签语义：emoji 短代码转成图形，其余标签按原文展示。 */
export function emojiList(tags?: string[]): string[] {
  return (tags ?? [])
    .map((tag) => emojiMap[tag])
    .filter((value): value is string => Boolean(value));
}

export function unmatchedTags(tags?: string[]): string[] {
  return (tags ?? []).filter((tag) => !(tag in emojiMap));
}

export function withEmojis(text: string, tags?: string[]): string {
  const emojis = emojiList(tags);
  if (emojis.length === 0) return text;
  return `${emojis.join(' ')} ${text}`.trim();
}
