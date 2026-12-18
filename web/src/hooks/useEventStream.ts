import { useCallback, useEffect, useRef, useState } from 'react';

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
 */
export function useEventStream(handlers: StreamHandlers): StreamStatus {
  const [status, setStatus] = useState<StreamStatus>('connecting');
  const handlersRef = useRef(handlers);
  // 在 effect 中同步最新回调，避免渲染期写 ref（react-hooks/refs）。
  // EventSource 回调只在提交后触发，届时 ref 已更新，读到的始终是最新引用。
  useEffect(() => {
    handlersRef.current = handlers;
  });

  useEffect(() => {
    let source: EventSource | null = null;
    let stopped = false;
    let everOpened = false;
    let lastProbe = 0;

    const connect = () => {
      source = new EventSource('/api/v1/events');
      source.addEventListener('open', () => {
        if (stopped) return;
        setStatus('open');
        handlersRef.current.onOpen?.(everOpened);
        everOpened = true;
      });
      source.addEventListener('message', (event) => {
        if (stopped) return;
        try {
          const payload = JSON.parse((event as MessageEvent<string>).data) as StreamEvent;
          handlersRef.current.onEvent?.(payload);
        } catch {
          // 忽略无法解析的心跳或第三方事件。
        }
      });
      source.addEventListener('error', () => {
        if (stopped) return;
        setStatus(source?.readyState === EventSource.CLOSED ? 'closed' : 'reconnecting');
        // EventSource 不暴露状态码；重新连接失败时轻探一次会话，
        // 401 会触发全局 unauthorized 事件跳到登录页。限频避免重连风暴。
        const now = Date.now();
        if (everOpened && now - lastProbe > 10_000) {
          lastProbe = now;
          void apiRequest('/auth/me').catch(() => undefined);
        }
      });
    };

    connect();
    return () => {
      stopped = true;
      source?.close();
    };
  }, []);

  return status;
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
export function useTabSync(onSync: () => void): (type: string) => void {
  const callbackRef = useRef(onSync);
  useEffect(() => {
    callbackRef.current = onSync;
  });
  const channelRef = useRef<SyncChannel | null>(null);

  useEffect(() => {
    if (typeof BroadcastChannel === 'undefined') return;
    const channel = new BroadcastChannel(syncChannelName) as unknown as SyncChannel;
    channel.onmessage = () => callbackRef.current();
    channelRef.current = channel;
    return () => {
      channel.onmessage = null;
      channel.close();
      channelRef.current = null;
    };
  }, []);

  return useCallback((type: string) => {
    channelRef.current?.postMessage({ type, at: Date.now() });
  }, []);
}

/** 通知外壳刷新概览统计；任何写操作后都应调用。 */
export function notifyWorkspace(): void {
  window.dispatchEvent(new Event('chuanyan:refresh'));
}
