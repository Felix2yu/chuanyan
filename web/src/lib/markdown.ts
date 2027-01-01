import DOMPurify from 'dompurify';
import { marked } from 'marked';

// 只放行 http(s)、mailto 与站内附件路径；其余协议（javascript:、data: 等）一律降级为文本。
const safeLinkPattern = /^(https?:\/\/|mailto:)/i;
const safeImagePattern = /^(https?:\/\/|\/file\/)/i;

function escapeAttr(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

marked.use({
  gfm: true,
  renderer: {
    // react-markdown 的 skipHtml：原始 HTML 一律不输出。
    html() {
      return '';
    },
    link({ href = '', tokens }) {
      const text = this.parser.parseInline(tokens);
      if (!safeLinkPattern.test(href)) {
        return `<span class="markdown-plain-link">${text}</span>`;
      }
      const external = /^https?:\/\//i.test(href);
      const attrs = [
        `href="${escapeAttr(href)}"`,
        external ? 'target="_blank"' : '',
        external ? 'rel="noopener noreferrer nofollow"' : ''
      ]
        .filter(Boolean)
        .join(' ');
      return `<a ${attrs}>${text}</a>`;
    },
    image({ href = '', text = '' }) {
      if (!safeImagePattern.test(href)) return '';
      const attrs = [
        `src="${escapeAttr(href)}"`,
        `alt="${escapeAttr(text)}"`,
        'loading="lazy"',
        'referrer-policy="no-referrer"'
      ].join(' ');
      return `<img ${attrs} />`;
    }
  }
});

/**
 * Markdown -> 可安全 {@html} 渲染的 HTML（GFM 表格 / 删除线可用）。
 *
 * marked 只做语法转换，不做任何净化；渲染内容来自消息正文（用户可控），
 * 必须过一遍 DOMPurify（默认白名单已剔除 script / on* 事件属性 / javascript: 协议）。
 */
export function renderMarkdown(source: string): string {
  const trimmed = (source ?? '').trim();
  if (!trimmed) return '';
  let html: string;
  try {
    html = marked.parse(trimmed, { async: false }) as string;
  } catch {
    return '';
  }
  // 保留 target / loading / referrer-policy 这三个安全相关属性。
  return DOMPurify.sanitize(html, {
    ADD_ATTR: ['target', 'loading', 'referrer-policy']
  });
}
