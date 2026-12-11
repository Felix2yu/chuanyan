import { apiRequest, ApiError } from "./client";
import type {
  ActionExecution,
  MessageDetail,
  MessagePage,
  TopicSummary,
} from "./types";

export interface MessageQuery {
  topic?: string;
  q?: string;
  status?: "unread" | "read" | "";
  priority?: number | null;
  tag?: string;
  pinned?: boolean | null;
  limit?: number;
  cursor?: number;
}

function buildQuery(query: MessageQuery): string {
  const params = new URLSearchParams();
  if (query.topic) params.set("topic", query.topic);
  if (query.q) params.set("q", query.q);
  if (query.status) params.set("status", query.status);
  if (query.priority) params.set("priority", String(query.priority));
  if (query.tag) params.set("tag", query.tag);
  if (query.pinned !== null && query.pinned !== undefined) {
    params.set("pinned", String(query.pinned));
  }
  if (query.limit) params.set("limit", String(query.limit));
  if (query.cursor) params.set("cursor", String(query.cursor));
  const encoded = params.toString();
  return encoded ? `?${encoded}` : "";
}

export function listMessages(query: MessageQuery = {}): Promise<MessagePage> {
  return apiRequest<MessagePage>(`/messages${buildQuery(query)}`);
}

export function getMessage(id: string): Promise<MessageDetail> {
  return apiRequest<MessageDetail>(`/messages/${encodeURIComponent(id)}`);
}

export function setMessageRead(id: string, read: boolean): Promise<{ id: string; read: boolean }> {
  return apiRequest(`/messages/${encodeURIComponent(id)}/read`, {
    method: "PUT",
    json: { read },
  });
}

export function setMessagePinned(
  id: string,
  pinned: boolean,
): Promise<{ id: string; pinned: boolean }> {
  return apiRequest(`/messages/${encodeURIComponent(id)}/pin`, {
    method: "POST",
    json: { pinned },
  });
}

export function deleteMessage(id: string): Promise<{ id: string; deleted: boolean }> {
  return apiRequest(`/messages/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export function markAllRead(topic?: string): Promise<{ marked: number }> {
  return apiRequest(`/messages/read-all`, {
    method: "POST",
    json: topic ? { topic } : {},
  });
}

export function clearTopic(topic: string): Promise<{ cleared: number }> {
  return apiRequest(`/topics/${encodeURIComponent(topic)}/clear`, { method: "POST" });
}

export function listTopics(): Promise<{ topics: TopicSummary[] }> {
  return apiRequest<{ topics: TopicSummary[] }>("/topics");
}

export function executeAction(
  messageId: string,
  actionIndex: number,
): Promise<ActionExecution> {
  return apiRequest<ActionExecution>("/actions/execute", {
    method: "POST",
    json: { message_id: messageId, action_index: actionIndex },
  });
}

export interface PublishTestInput {
  topic: string;
  title: string;
  message: string;
  priority: number;
  tags: string[];
  markdown?: boolean;
}

interface NtfyErrorBody {
  error?: string;
  code?: number;
}

/**
 * 测试发送直接复用 ntfy 兼容的 JSON 发布端点，保证与真实客户端走同一条路径。
 * 该端点不在 /api/v1 下，因此单独处理错误形状。
 */
export async function publishTestMessage(input: PublishTestInput): Promise<void> {
  let response: Response;
  try {
    response = await fetch("/", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "same-origin",
      body: JSON.stringify({
        topic: input.topic,
        title: input.title || undefined,
        message: input.message,
        priority: input.priority,
        tags: input.tags.length ? input.tags : undefined,
        markdown: input.markdown || undefined,
      }),
    });
  } catch {
    throw new ApiError("无法连接传言服务，请检查服务是否在运行", 0, "network_error");
  }
  if (response.ok) return;
  let payload: NtfyErrorBody | null = null;
  try {
    payload = (await response.json()) as NtfyErrorBody;
  } catch {
    payload = null;
  }
  if (response.status === 401) {
    window.dispatchEvent(new Event("chuanyan:unauthorized"));
  }
  throw new ApiError(
    payload?.error || "测试消息发送失败",
    response.status,
    payload?.code ? String(payload.code) : "request_failed",
  );
}
