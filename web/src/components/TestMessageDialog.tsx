import { useEffect, useState } from "react";

import { publishTestMessage } from "../api/messages";
import type { TopicSummary } from "../api/types";
import { Dialog } from "./Dialog";
import { SendIcon } from "./Icons";

const priorities = [
  { value: 1, label: "1 · 最低" },
  { value: 2, label: "2 · 较低" },
  { value: 3, label: "3 · 默认" },
  { value: 4, label: "4 · 较高" },
  { value: 5, label: "5 · 紧急" },
];

export function TestMessageDialog({
  open,
  topics,
  onClose,
  onSent,
}: {
  open: boolean;
  topics: TopicSummary[];
  onClose: () => void;
  onSent: (topic: string) => void;
}) {
  const [topic, setTopic] = useState("test");
  const [title, setTitle] = useState("");
  const [message, setMessage] = useState("");
  const [priority, setPriority] = useState(3);
  const [tags, setTags] = useState("");
  const [markdown, setMarkdown] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) return;
    setError("");
  }, [open]);

  const submit = async () => {
    setError("");
    if (!topic.trim()) {
      setError("请填写接收消息的主题");
      return;
    }
    if (!message.trim()) {
      setError("请填写消息正文");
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
        markdown,
      });
      onSent(topic.trim());
      setMessage("");
      setTitle("");
      onClose();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "测试消息发送失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      eyebrow="TEST PUBLISH"
      title="发送一条测试消息"
      description="走与真实客户端一致的 ntfy 兼容发布路径，可用来验证接入与动作配置。"
      onClose={busy ? () => {} : onClose}
      footer={
        <>
          <button type="button" className="btn btn-secondary" onClick={onClose} disabled={busy}>
            取消
          </button>
          <button type="button" className="btn btn-primary" onClick={() => void submit()} disabled={busy}>
            <SendIcon size={16} />
            {busy ? "发送中…" : "发送"}
          </button>
        </>
      }
    >
      <div className="form-grid">
        <label className="field">
          <span className="field-label">主题</span>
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
          <span className="field-hint">不存在时会自动创建。</span>
        </label>

        <label className="field">
          <span className="field-label">标题（可选）</span>
          <input
            className="input"
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            placeholder="构建完成"
          />
        </label>

        <label className="field">
          <span className="field-label">正文</span>
          <textarea
            className="input textarea"
            rows={5}
            value={message}
            onChange={(event) => setMessage(event.target.value)}
            placeholder={"支持 Markdown：\n\n- 第一项\n- 第二项"}
          />
        </label>

        <div className="form-row">
          <label className="field">
            <span className="field-label">优先级</span>
            <select
              className="input"
              value={priority}
              onChange={(event) => setPriority(Number(event.target.value))}
            >
              {priorities.map((item) => (
                <option key={item.value} value={item.value}>
                  {item.label}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span className="field-label">标签（逗号分隔）</span>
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
          <span>按 Markdown 渲染正文</span>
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
