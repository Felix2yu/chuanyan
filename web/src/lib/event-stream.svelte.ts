// 管理端事件流与多标签页同步（替代 useEventStream / useTabSync）。
import { apiRequest } from '../api/client';

export interface StreamEvent {
  event: string;
  topic: string;
  id: string;
  sequence_id?: string;
}

export type StreamStatus = 'connecting' | 'open' | 'reconnecting' | 'closed';

export interface StreamHandlers {
  onEvent?: (event: StreamEvent) => void;
  /** 首次连接或断线重连成功后触发，用于补拉缺失的数据。 */
  onOpen?: (reconnected: boolean) => void;
}

const syncChannelName = 'chuanyan.sync';

/**
 * 管理端事件流：只承载变更通知，收到后由页面重新拉取权威数据。
 * EventSource 自带重连，这里只把连接状态暴露给界面。
 * 生命周期由页面的 onMount 建立、清理时 destroy（一个页面同时只有一条连接）。
 */
export class EventStream {
  status = $state<StreamStatus>('connecting');

  #source: EventSource | null = null;
  #stopped = false;
  #everOpened = false;
  #lastProbe = 0;
  #handlers: StreamHandlers;

  constructor(handlers: StreamHandlers) {
    this.#handlers = handlers;
    this.#connect();
  }

  #connect(): void {
    const source = new EventSource('/api/v1/events');
    this.#source = source;
    source.addEventListener('open', () => {
      if (this.#stopped) return;
      this.status = 'open';
      this.#handlers.onOpen?.(this.#everOpened);
      this.#everOpened = true;
    });
    source.addEventListener('message', (event) => {
      if (this.#stopped) return;
      try {
        const payload = JSON.parse((event as MessageEvent<string>).data) as StreamEvent;
        this.#handlers.onEvent?.(payload);
      } catch {
        // 忽略无法解析的心跳或第三方事件。
      }
    });
    source.addEventListener('error', () => {
      if (this.#stopped) return;
      this.status = source.readyState === EventSource.CLOSED ? 'closed' : 'reconnecting';
      // EventSource 不暴露状态码；重新连接失败时轻探一次会话，
      // 401 会触发全局 unauthorized 事件跳到登录页。限频避免重连风暴。
      const now = Date.now();
      if (this.#everOpened && now - this.#lastProbe > 10_000) {
        this.#lastProbe = now;
        void apiRequest('/auth/me').catch(() => undefined);
      }
    });
  }

  destroy(): void {
    this.#stopped = true;
    this.#source?.close();
    this.#source = null;
  }
}

interface SyncChannel {
  postMessage: (value: unknown) => void;
  close: () => void;
  onmessage: ((event: MessageEvent) => void) | null;
}

/**
 * 多标签页同步：本标签页完成写操作后广播，其它标签页静默刷新。
 * 浏览器不支持 BroadcastChannel 时退化为仅保留当前标签页。
 */
export class TabSync {
  #channel: SyncChannel | null = null;
  #onSync: () => void;

  constructor(onSync: () => void) {
    this.#onSync = onSync;
    if (typeof BroadcastChannel === 'undefined') return;
    const channel = new BroadcastChannel(syncChannelName) as unknown as SyncChannel;
    channel.onmessage = () => this.#onSync();
    this.#channel = channel;
  }

  post(type: string): void {
    this.#channel?.postMessage({ type, at: Date.now() });
  }

  destroy(): void {
    if (!this.#channel) return;
    this.#channel.onmessage = null;
    this.#channel.close();
    this.#channel = null;
  }
}

/** 通知外壳刷新概览统计；任何写操作后都应调用。 */
export function notifyWorkspace(): void {
  window.dispatchEvent(new Event('chuanyan:refresh'));
}
