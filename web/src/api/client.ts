interface ErrorBody {
  code?: string;
  message?: string;
}

interface Envelope<T> {
  data?: T;
  error?: ErrorBody;
}

const defaultMessages: Record<number, string> = {
  400: "请求内容不完整",
  401: "登录已过期，请重新登录",
  403: "没有执行此操作的权限",
  404: "请求的资源不存在",
  413: "内容超过了大小限制",
  429: "尝试过于频繁，请稍后再试",
  500: "服务暂时不可用",
  503: "服务正在恢复中",
};

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(message: string, status: number, code = "request_failed") {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

export interface ApiOptions extends RequestInit {
  json?: unknown;
}

export async function apiRequest<T>(path: string, options: ApiOptions = {}): Promise<T> {
  const { json, headers: rawHeaders, ...rest } = options;
  const headers = new Headers(rawHeaders);
  let body = rest.body;
  if (json !== undefined) {
    headers.set("Content-Type", "application/json");
    body = JSON.stringify(json);
  }
  // 请求最多等 30 秒：没有超时的 fetch 会无限挂起，页面只能靠手动刷新。
  const timeout = AbortSignal.timeout(30_000);
  const signal = rest.signal ? AbortSignal.any([rest.signal, timeout]) : timeout;
  let response: Response;
  try {
    response = await fetch(`/api/v1${path}`, {
      ...rest,
      body,
      headers,
      credentials: "same-origin",
      signal,
    });
  } catch (error) {
    if (error instanceof DOMException && error.name === "TimeoutError") {
      throw new ApiError("请求超时，请稍后重试", 0, "timeout");
    }
    throw new ApiError("无法连接传言服务，请检查服务是否在运行", 0, "network_error");
  }

  let payload: Envelope<T> | null = null;
  try {
    payload = (await response.json()) as Envelope<T>;
  } catch {
    payload = null;
  }

  if (!response.ok) {
    if (response.status === 401 && path !== "/auth/login") {
      window.dispatchEvent(new Event("chuanyan:unauthorized"));
    }
    throw new ApiError(
      payload?.error?.message || defaultMessages[response.status] || "请求失败",
      response.status,
      payload?.error?.code || "request_failed",
    );
  }
  return payload?.data as T;
}

export async function checkHealth(): Promise<boolean> {
  try {
    const response = await fetch("/healthz", { cache: "no-store", credentials: "same-origin" });
    return response.ok;
  } catch {
    return false;
  }
}
