import { useCallback, useEffect, useRef, useState } from 'react';

import { deleteMessage, listMessages, setMessagePinned, setMessageRead } from '../api/messages';
import type { MessageItem } from '../api/types';
import { translate } from '../i18n/messages';
import { notifyWorkspace } from './useEventStream';

export type ListStatus = 'loading' | 'ready' | 'error';

export interface InboxFilters {
  topic: string;
  q: string;
  status: '' | 'unread' | 'read' | 'archived';
  priority: number | null;
  tag: string;
  pinned: boolean | null;
}

export const defaultFilters: InboxFilters = {
  topic: '',
  q: '',
  status: '',
  priority: null,
  tag: '',
  pinned: null
};

const pageSize = 40;

export interface InboxListState {
  status: ListStatus;
  items: MessageItem[];
  nextCursor: string;
  pages: number;
  error: string;
}

const initialState: InboxListState = {
  status: 'loading',
  items: [],
  nextCursor: '',
  pages: 0,
  error: ''
};

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : translate('inbox.listFailed');
}

function filterKeyOf(filters: InboxFilters): string {
  return [
    filters.topic,
    filters.q,
    filters.status,
    filters.priority ?? '',
    filters.tag,
    filters.pinned === null ? '' : String(filters.pinned)
  ].join('\u0000');
}

function toQuery(filters: InboxFilters, cursor = '') {
  return {
    topic: filters.topic || undefined,
    q: filters.q || undefined,
    status: filters.status,
    priority: filters.priority,
    tag: filters.tag || undefined,
    pinned: filters.pinned,
    limit: pageSize,
    cursor
  };
}

/**
 * 收件箱列表状态：筛选变化时重置分页，事件到达时按当前浏览位置决定静默刷新或提示。
 */
export function useInbox(filters: InboxFilters, notifySync: (type: string) => void) {
  const [state, setState] = useState<InboxListState>(initialState);
  const [loadingMore, setLoadingMore] = useState(false);
  const [pendingSignal, setPendingSignal] = useState(0);

  const filtersRef = useRef(filters);
  filtersRef.current = filters;
  const stateRef = useRef(state);
  stateRef.current = state;
  const ticketRef = useRef(0);
  const loadingMoreRef = useRef(false);
  const filterKey = filterKeyOf(filters);

  const loadFirst = useCallback(async (mode: 'initial' | 'silent') => {
    const ticket = ++ticketRef.current;
    if (mode === 'initial') {
      setState(initialState);
    }
    try {
      const page = await listMessages(toQuery(filtersRef.current));
      if (ticket !== ticketRef.current) return;
      setState({
        status: 'ready',
        items: page.items,
        nextCursor: page.next_cursor,
        pages: 1,
        error: ''
      });
      setPendingSignal(0);
    } catch (error) {
      if (ticket !== ticketRef.current) return;
      const message = errorMessage(error);
      setState((current) =>
        current.items.length
          ? { ...current, status: 'ready', error: message }
          : { status: 'error', items: [], nextCursor: '', pages: 0, error: message }
      );
    }
  }, []);

  useEffect(() => {
    void loadFirst('initial');
  }, [filterKey, loadFirst]);

  const refresh = useCallback(() => {
    setPendingSignal(0);
    void loadFirst('silent');
  }, [loadFirst]);

  const loadMore = useCallback(async () => {
    const current = stateRef.current;
    if (loadingMoreRef.current || !current.nextCursor || current.status !== 'ready') return;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    const ticket = ticketRef.current;
    try {
      const page = await listMessages(toQuery(filtersRef.current, current.nextCursor));
      if (ticket !== ticketRef.current) return;
      setState((latest) => {
        const seen = new Set(latest.items.map((item) => item.id));
        return {
          ...latest,
          items: [...latest.items, ...page.items.filter((item) => !seen.has(item.id))],
          nextCursor: page.next_cursor,
          pages: latest.pages + 1,
          error: ''
        };
      });
    } catch (error) {
      setState((latest) => ({ ...latest, error: errorMessage(error) }));
    } finally {
      loadingMoreRef.current = false;
      setLoadingMore(false);
    }
  }, []);

  // newMessage 为 false 时（已读/删除/清理等控制事件）只刷新，不计入“N 条新信号”。
  const handleSignal = useCallback(
    (newMessage = true) => {
      const current = stateRef.current;
      if (newMessage && current.status === 'ready' && current.pages > 1) {
        setPendingSignal((count) => count + 1);
      } else {
        void loadFirst('silent');
      }
      notifyWorkspace();
    },
    [loadFirst]
  );

  const patchItem = useCallback((id: string, patch: Partial<MessageItem>) => {
    setState((current) => ({
      ...current,
      items: current.items.map((item) => (item.id === id ? { ...item, ...patch } : item))
    }));
  }, []);

  const removeItem = useCallback((id: string) => {
    setState((current) => ({
      ...current,
      items: current.items.filter((item) => item.id !== id)
    }));
  }, []);

  const markRead = useCallback(
    async (id: string, read: boolean) => {
      await setMessageRead(id, read);
      patchItem(id, {
        read,
        read_at: read ? Math.floor(Date.now() / 1000) : undefined
      });
      notifyWorkspace();
      notifySync('inbox');
    },
    [notifySync, patchItem]
  );

  const togglePin = useCallback(
    async (item: MessageItem) => {
      const pinned = !item.pinned;
      await setMessagePinned(item.id, pinned);
      patchItem(item.id, { pinned });
      notifyWorkspace();
      notifySync('inbox');
    },
    [notifySync, patchItem]
  );

  const deleteItem = useCallback(
    async (id: string) => {
      await deleteMessage(id);
      removeItem(id);
      notifyWorkspace();
      notifySync('inbox');
    },
    [notifySync, removeItem]
  );

  return {
    state,
    loadingMore,
    pendingSignal,
    refresh,
    loadMore,
    handleSignal,
    patchItem,
    removeItem,
    markRead,
    togglePin,
    deleteItem
  };
}
