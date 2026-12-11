import emojiMap from "./emojisMapped";

export function relativeTime(unix: number): string {
  if (!unix) return "";
  const now = Date.now();
  const diff = Math.floor(now / 1000) - unix;
  if (diff < 45) return "刚刚";
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  if (diff < 86400 * 7) return `${Math.floor(diff / 86400)} 天前`;
  return new Date(unix * 1000).toLocaleDateString("zh-CN", { month: "short", day: "numeric" });
}

export function absoluteTime(unix: number): string {
  if (!unix) return "—";
  return new Date(unix * 1000).toLocaleString("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export function dayLabel(unix: number): string {
  const d = new Date(unix * 1000);
  const today = new Date();
  const yesterday = new Date();
  yesterday.setDate(today.getDate() - 1);
  if (d.toDateString() === today.toDateString()) return "今天";
  if (d.toDateString() === yesterday.toDateString()) return "昨天";
  return d.toLocaleDateString("zh-CN", { month: "long", day: "numeric", weekday: "short" });
}

export function formatBytes(n?: number): string {
  if (!n || n < 0) return "";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function durationLabel(seconds: number, globalSeconds?: number): string {
  if (seconds === -1) {
    if (globalSeconds === 0) return "永久";
    return globalSeconds ? `跟随全局 · ${durationLabel(globalSeconds)}` : "跟随全局";
  }
  if (seconds === 0) return "永久";
  return durationLabelFromSeconds(seconds);
}

export function durationLabelFromSeconds(seconds: number): string {
  if (seconds <= 0) return "永久";
  if (seconds % 86400 === 0) return `${seconds / 86400} 天`;
  if (seconds % 3600 === 0) return `${seconds / 3600} 小时`;
  if (seconds % 60 === 0) return `${seconds / 60} 分钟`;
  return `${seconds} 秒`;
}

export function expiryLabel(expires?: number): string {
  if (!expires) return "永久保留";
  return `${absoluteTime(expires)} 到期`;
}

export function priorityLabel(p?: number): string {
  switch (p) {
    case 1:
      return "最低";
    case 2:
      return "低";
    case 4:
      return "高";
    case 5:
      return "紧急";
    default:
      return "普通";
  }
}

export function priorityTone(p?: number): string {
  switch (p) {
    case 5:
      return "danger";
    case 4:
      return "warning";
    case 2:
      return "info";
    case 1:
      return "muted";
    default:
      return "default";
  }
}


export function tagLabel(tag: string): string {
  return emojiMap[tag] || tag;
}

export function emojiList(tags?: string[]): string[] {
  return (tags || []).map((tag) => emojiMap[tag]).filter(Boolean);
}

export function withEmojis(text: string, tags?: string[]): string {
  const emojis = emojiList(tags);
  if (emojis.length === 0) return text;
  return `${emojis.join(" ")} ${text}`.trim();
}

export function unmatchedTags(tags?: string[]): string[] {
  return (tags || []).filter((tag) => !(tag in emojiMap));
}

export function topicColor(topic: string): string {
  const palette = ["#e4572e", "#2a6f6b", "#b07d2b", "#6d5cae", "#3d7ea6", "#a64b6b", "#5f7a3f"];
  let h = 0;
  for (let i = 0; i < topic.length; i++) h = (h * 31 + topic.charCodeAt(i)) >>> 0;
  return palette[h % palette.length];
}

export function initials(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return "?";
  return trimmed.slice(0, 2).toUpperCase();
}

export function truncate(s: string, n: number): string {
  if (s.length <= n) return s;
  return `${s.slice(0, n)}…`;
}
