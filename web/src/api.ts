import type {
  AdminMessage,
  AuthStatus,
  Bootstrap,
  BridgeOverview,
  Delivery,
  DiscoveredApp,
  ListResult,
  Route,
  Source,
  StreamEvent,
  Topic,
} from "./types";

const TOKEN_KEY = "chuanyan.token";

export class ApiError extends Error {
  status: number;
  code?: number;
  constructor(status: number, message: string, code?: number) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export function getToken(): string {
  try {
    return localStorage.getItem(TOKEN_KEY) || "";
  } catch {
    return "";
  }
}

export function setToken(token: string) {
  try {
    localStorage.setItem(TOKEN_KEY, token);
  } catch {
    /* private mode */
  }
}

export function clearToken() {
  try {
    localStorage.removeItem(TOKEN_KEY);
  } catch {
    /* ignore */
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const token = getToken();
  const headers = new Headers(init.headers);
  if (init.body && !headers.has("Content-Type")) headers.set("Content-Type", "application/json");
  if (token) headers.set("Authorization", `Bearer ${token}`);
  const res = await fetch(path, { ...init, headers });
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) {
    const obj = data as { error?: string; code?: number } | null;
    throw new ApiError(res.status, obj?.error || `HTTP ${res.status}`, obj?.code);
  }
  return data as T;
}

export const api = {
  get<T>(path: string) {
    return request<T>(path);
  },
  post<T>(path: string, body?: unknown) {
    return request<T>(path, { method: "POST", body: body === undefined ? undefined : JSON.stringify(body) });
  },
  patch<T>(path: string, body?: unknown) {
    return request<T>(path, { method: "PATCH", body: body === undefined ? undefined : JSON.stringify(body) });
  },
  del<T>(path: string) {
    return request<T>(path, { method: "DELETE" });
  },
};

export function authStatus() {
  return api.get<AuthStatus>("/api/v1/auth/status");
}

export function login(token: string) {
  return api.post<{ ok: boolean; role: string }>("/api/v1/auth/login", { token });
}

export function bootstrap() {
  return api.get<Bootstrap>("/api/v1/bootstrap");
}

export function listMessages(params: Record<string, string | number | boolean | undefined>) {
  return api.get<ListResult>(`/api/v1/messages?${query(params)}`);
}

export function getMessage(id: string) {
  return api.get<AdminMessage>(`/api/v1/messages/${encodeURIComponent(id)}`);
}

export interface PublishPayload {
  topic: string;
  title?: string;
  message: string;
  priority?: number;
  tags?: string[];
  click?: string;
  markdown?: boolean;
  delay?: string;
  retain?: string;
  pin?: boolean;
  cache?: string;
}

export function publish(payload: PublishPayload) {
  return api.post<AdminMessage>("/api/v1/messages", payload);
}

export function patchMessage(id: string, body: { read?: boolean; pinned?: boolean }) {
  return api.patch<AdminMessage>(`/api/v1/messages/${encodeURIComponent(id)}`, body);
}

export function deleteMessage(id: string) {
  return api.del<{ ok: boolean }>(`/api/v1/messages/${encodeURIComponent(id)}`);
}

export function bulkMessages(ids: string[], action: "read" | "unread" | "delete" | "pin" | "unpin") {
  return api.post<{ ok: boolean; affected: number }>("/api/v1/messages/bulk", { ids, action });
}

export function readAll(topic?: string) {
  return api.post<{ ok: boolean; affected: number }>("/api/v1/messages/read-all", { topic: topic || "" });
}

export function updateTopic(id: string, body: Partial<Topic>) {
  return api.patch<Topic>(`/api/v1/topics/${encodeURIComponent(id)}`, body);
}

export function createTopic(body: Partial<Topic> & { id: string }) {
  return api.post<Topic>("/api/v1/topics", body);
}

export function deleteTopic(id: string) {
  return api.del<{ ok: boolean }>(`/api/v1/topics/${encodeURIComponent(id)}`);
}

export function clearTopic(id: string) {
  return api.post<{ ok: boolean }>(`/api/v1/topics/${encodeURIComponent(id)}/clear`, {});
}

export function bridgeOverview() {
  return api.get<BridgeOverview>("/api/v1/bridge/overview");
}

export function createSource(body: { id?: string; name: string; description?: string; default_topic?: string }) {
  return api.post<Source>("/api/v1/bridge/sources", body);
}

export function updateSource(
  id: string,
  body: { name?: string; description?: string; default_topic?: string; enabled?: boolean; rotate_token?: boolean },
) {
  return api.patch<Source>(`/api/v1/bridge/sources/${encodeURIComponent(id)}`, body);
}

export function deleteSource(id: string) {
  return api.del<{ ok: boolean }>(`/api/v1/bridge/sources/${encodeURIComponent(id)}`);
}

export function createRoute(body: Partial<Route>) {
  return api.post<Route>("/api/v1/bridge/routes", body);
}

export function updateRoute(id: string, body: Partial<Route>) {
  return api.patch<Route>(`/api/v1/bridge/routes/${encodeURIComponent(id)}`, body);
}

export function deleteRoute(id: string) {
  return api.del<{ ok: boolean }>(`/api/v1/bridge/routes/${encodeURIComponent(id)}`);
}

export function listDeliveries(limit = 100) {
  return api.get<{ deliveries: Delivery[] }>(`/api/v1/bridge/deliveries?limit=${limit}`);
}

export function retryDelivery(id: number) {
  return api.post<{ ok: boolean }>(`/api/v1/bridge/deliveries/${id}/retry`, {});
}

export function discoverApps() {
  return api.get<{ apps: DiscoveredApp[]; root: string }>("/api/v1/bridge/discover");
}

export function registerApp(body: { id: string; name: string; path?: string; default_topic: string }) {
  return api.post<Source>("/api/v1/bridge/discover/register", body);
}

export function updateSettings(body: { instance_name?: string; default_retention_seconds?: number }) {
  return api.patch<unknown>("/api/v1/settings", body);
}

export function rotateToken() {
  return api.post<{ token: string }>("/api/v1/settings/token", {});
}

export function pruneNow() {
  return api.post<{ ok: boolean }>("/api/v1/maintenance/prune", {});
}

export function fileURL(id: string) {
  const token = getToken();
  return `/file/${encodeURIComponent(id)}${token ? `?token=${encodeURIComponent(token)}` : ""}`;
}

export function query(params: Record<string, string | number | boolean | undefined>) {
  const q = new URLSearchParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== "") q.set(k, String(v));
  });
  return q.toString();
}

export async function readAdminStream(
  signal: AbortSignal,
  onEvent: (event: StreamEvent) => void,
  onState: (state: "open" | "closed" | "error") => void,
) {
  while (!signal.aborted) {
    try {
      const token = getToken();
      const res = await fetch("/api/v1/stream", {
        headers: token ? { Authorization: `Bearer ${token}` } : {},
        signal,
      });
      if (!res.ok || !res.body) throw new ApiError(res.status, "stream unavailable");
      onState("open");
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      while (!signal.aborted) {
        const { value, done } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        let idx = buffer.indexOf("\n\n");
        while (idx >= 0) {
          const block = buffer.slice(0, idx);
          buffer = buffer.slice(idx + 2);
          const data = block
            .split("\n")
            .filter((line) => line.startsWith("data:"))
            .map((line) => line.slice(5).trimStart())
            .join("\n");
          if (data) {
            try {
              onEvent(JSON.parse(data) as StreamEvent);
            } catch {
              /* ignore malformed frame */
            }
          }
          idx = buffer.indexOf("\n\n");
        }
      }
    } catch (err) {
      if (signal.aborted) return;
      onState("error");
      void err;
    }
    if (signal.aborted) return;
    onState("closed");
    await new Promise((resolve) => setTimeout(resolve, 1800));
  }
}
