import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";

// 只放行 http(s)、mailto 与站内附件路径；其余协议（javascript:、data: 等）一律降级为文本。
const safeLinkPattern = /^(https?:\/\/|mailto:)/i;
const safeImagePattern = /^(https?:\/\/|\/file\/)/i;

const components: Components = {
  a({ href, children }) {
    if (!href || !safeLinkPattern.test(href)) {
      return <span className="markdown-plain-link">{children}</span>;
    }
    const external = /^https?:\/\//i.test(href);
    return (
      <a
        href={href}
        target={external ? "_blank" : undefined}
        rel={external ? "noopener noreferrer nofollow" : undefined}
      >
        {children}
      </a>
    );
  },
  img({ src, alt }) {
    if (typeof src !== "string" || !safeImagePattern.test(src)) return null;
    return <img src={src} alt={alt ?? ""} loading="lazy" referrerPolicy="no-referrer" />;
  },
};

/** 安全 Markdown：不解析原始 HTML，链接强制安全属性。 */
export function Markdown({ children }: { children: string }) {
  return (
    <div className="markdown">
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={components} skipHtml>
        {children}
      </ReactMarkdown>
    </div>
  );
}
