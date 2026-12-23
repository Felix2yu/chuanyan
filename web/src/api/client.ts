import { translate, type MessageKey } from '../i18n/messages';
import { ApiError as HttpApiError, createHttpClient, type ResponseContext } from './http-client';

interface ErrorBody {
  code?: string;
  message?: string;
}

interface Envelope<T> {
  data?: T;
  error?: ErrorBody;
}

const defaultMessages: Record<number, MessageKey> = {
  400: 'api.badRequest',
  401: 'api.unauthorized',
  403: 'api.forbidden',
  404: 'api.notFound',
  413: 'api.tooLarge',
  429: 'api.tooMany',
  500: 'api.serverError',
  503: 'api.unavailable'
};

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(message: string, status: number, code = 'request_failed') {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

export interface ApiOptions extends RequestInit {
  json?: unknown;
}

function readEnvelope(ctx: ResponseContext): Envelope<unknown> | null {
  return ctx.jsonOk ? (ctx.json as Envelope<unknown>) : null;
}

// 传输层统一走批次 2 标准副本：超时/信号合并/读 body/credentials 由它负责，
// 这里只做传言自己的 {data,error:{code,message}} envelope 与 i18n 文案适配。
const apiHttpClient = createHttpClient({
  baseUrl: '/api/v1',
  // 旧实现固定 30s 超时，标准客户端默认值相同，显式写出表明这是契约而非巧合。
  timeoutMs: 30_000,
  credentials: 'same-origin',
  resolveErrorMessage: (ctx) => {
    const backendMessage = readEnvelope(ctx)?.error?.message;
    if (backendMessage) return backendMessage;
    const fallbackKey = defaultMessages[ctx.status];
    return fallbackKey ? translate(fallbackKey) : translate('api.failed');
  },
  resolveErrorCode: (ctx) => readEnvelope(ctx)?.error?.code ?? 'request_failed',
  normalize: <T>(ctx: ResponseContext): T => {
    // 旧实现无条件 response.json()，解析失败时 payload=null，成功分支返回 undefined；
    // 空体（204）同理。合法 envelope 则拆出 data，保持 apiRequest<T> 的 T 语义。
    if (ctx.text === '' || !ctx.jsonOk) return undefined as T;
    return (ctx.json as Envelope<T>).data as T;
  }
});

function toLocalApiError(error: HttpApiError): ApiError {
  if (error.status === 0) {
    // 标准客户端把断网/超时归一为 status=0；保留旧的 i18n 文案与机器码。
    if (error.code === 'TIMEOUT') {
      return new ApiError(translate('api.timeout'), 0, 'timeout');
    }
    return new ApiError(translate('api.network'), 0, 'network_error');
  }
  return new ApiError(error.message, error.status, String(error.code ?? 'request_failed'));
}

export async function apiRequest<T>(path: string, options: ApiOptions = {}): Promise<T> {
  const { json, headers: rawHeaders, ...rest } = options;
  const headers = new Headers(rawHeaders);
  let body = rest.body;
  if (json !== undefined) {
    headers.set('Content-Type', 'application/json');
    body = JSON.stringify(json);
  }
  try {
    return await apiHttpClient.request<T>(path, { ...rest, body, headers });
  } catch (error) {
    if (error instanceof HttpApiError) {
      // 登录接口自身的 401 交给 LoginPage 内联报错，不广播全局失效事件（旧契约）。
      if (error.status === 401 && path !== '/auth/login') {
        window.dispatchEvent(new Event('chuanyan:unauthorized'));
      }
      throw toLocalApiError(error);
    }
    // 调用方主动 abort 等非 HttpApiError 保持原生错误向外传播。
    throw error;
  }
}

export async function checkHealth(): Promise<boolean> {
  // 存活探针刻意保留裸 fetch：它只取布尔结果，不能走 envelope/401 事件链路。
  try {
    const response = await fetch('/healthz', {
      cache: 'no-store',
      credentials: 'same-origin',
      signal: AbortSignal.timeout(5_000)
    });
    return response.ok;
  } catch {
    return false;
  }
}
