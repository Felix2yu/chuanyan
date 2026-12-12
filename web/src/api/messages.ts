import { apiRequest, ApiError } from "./client";
import { translate } from "../i18n/messages";
import type {
  ActionExecution,
  MessageDetail,
  MessagePage,
  TopicSummary,
} from "./types";

export interface MessageQuery {
  topic?: string;
  q?: string;
  status?: "unread" | "read" | "archived" | "";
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

export type BatchAction = "read" | "unread" | "pin" | "unpin" | "archive" | "unarchive" | "delete";

export function archiveMessage(id: string, archived: boolean): Promise<{ id: string; archived: boolean }> {
  return apiRequest<{ id: string; archived: boolean }>(`/messages/${encodeURIComponent(id)}/archive`, {
    method: "PUT",
    json: { archived },
  });
}

export function batchMessages(ids: string[], action: BatchAction): Promise<{ updated: number; failed: number }> {
  return apiRequest<{ updated: number; failed: number }>("/messages/batch", {
    method: "POST",
    json: { ids, action },
  });
}

/** 导出地址：浏览器直接下载，认证沿用同源 Cookie。 */
export function exportMessagesUrl(query: MessageQuery, format: "csv" | "json"): string {
  const params = new URLSearchParams(buildQuery(query).replace(/^\?/, ""));
  params.set("format", format);
  return `/api/v1/messages/export?${params.toString()}`;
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

interface IngressErrorBody {
  error?: string;
}

/**
 * 测试发送走 Apprise 实际使用的投递入口，参数通过同名的 X- 头传递。
 * 该端点不在 /api/v1 下，因此单独处理错误形状。
 */
export async function publishTestMessage(input: PublishTestInput): Promise<void> {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  if (input.priority) headers["X-Priority"] = String(input.priority);
  if (input.tags.length) headers["X-Tags"] = input.tags.join(",");
  if (input.markdown) headers["X-Markdown"] = "yes";
  let response: Response;
  try {
    response = await fetch("/", {
      method: "POST",
      headers,
      credentials: "same-origin",
      body: JSON.stringify({
        topic: input.topic,
        title: input.title || undefined,
        message: input.message,
      }),
    });
  } catch {
    throw new ApiError(translate("api.network"), 0, "network_error");
  }
  if (response.ok) return;
  let payload: IngressErrorBody | null = null;
  try {
    payload = (await response.json()) as IngressErrorBody;
  } catch {
    payload = null;
  }
  if (response.status === 401) {
    window.dispatchEvent(new Event("chuanyan:unauthorized"));
  }
  throw new ApiError(
    payload?.error || translate("test.failed"),
    response.status,
    "request_failed",
  );
}
