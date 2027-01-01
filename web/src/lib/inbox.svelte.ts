// 收件箱列表状态（替代 useInbox）：筛选变化时重置分页，
// 事件到达时按当前浏览位置决定静默刷新或提示。
import { deleteMessage, listMessages, setMessagePinned, setMessageRead } from '../api/messages';
import type { MessageItem } from '../api/types';
import { translate } from '../i18n/messages';
import { notifyWorkspace } from './event-stream.svelte';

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

class InboxStore {
  state = $state<InboxListState>(initialState);
  loadingMore = $state(false);
  pendingSignal = $state(0);

  #filters: InboxFilters = { ...defaultFilters };
  #filterKey = '';
  #loaded = false;
  #ticket = 0;
  #loadingMore = false;
  #broadcast: (type: string) => void = () => {};

  /** 页面在 $effect 里同步 URL 筛选；筛选变化时重置分页并重新拉取。 */
  setFilters(filters: InboxFilters): void {
    const key = filterKeyOf(filters);
    if (this.#loaded && key === this.#filterKey) return;
    this.#loaded = true;
    this.#filterKey = key;
    this.#filters = filters;
    void this.#loadFirst('initial');
  }

  /** 多标签页广播通道由页面挂载时接入，卸载时摘除。 */
  attachBroadcast(fn: (type: string) => void): void {
    this.#broadcast = fn;
  }

  detachBroadcast(): void {
    this.#broadcast = () => {};
  }

  async #loadFirst(mode: 'initial' | 'silent'): Promise<void> {
    const ticket = ++this.#ticket;
    if (mode === 'initial') {
      this.state = initialState;
    }
    try {
      const page = await listMessages(toQuery(this.#filters));
      if (ticket !== this.#ticket) return;
      this.state = {
        status: 'ready',
        items: page.items,
        nextCursor: page.next_cursor,
        pages: 1,
        error: ''
      };
      this.pendingSignal = 0;
    } catch (error) {
      if (ticket !== this.#ticket) return;
      const message = errorMessage(error);
      this.state = this.state.items.length
        ? { ...this.state, status: 'ready', error: message }
        : { status: 'error', items: [], nextCursor: '', pages: 0, error: message };
    }
  }

  refresh = (): void => {
    this.pendingSignal = 0;
    void this.#loadFirst('silent');
  };

  loadMore = async (): Promise<void> => {
    const current = this.state;
    if (this.#loadingMore || !current.nextCursor || current.status !== 'ready') return;
    this.#loadingMore = true;
    this.loadingMore = true;
    const ticket = this.#ticket;
    try {
      const page = await listMessages(toQuery(this.#filters, current.nextCursor));
      if (ticket !== this.#ticket) return;
      const seen = new Set(this.state.items.map((item) => item.id));
      this.state = {
        ...this.state,
        items: [...this.state.items, ...page.items.filter((item) => !seen.has(item.id))],
        nextCursor: page.next_cursor,
        pages: this.state.pages + 1,
        error: ''
      };
    } catch (error) {
      this.state = { ...this.state, error: errorMessage(error) };
    } finally {
      this.#loadingMore = false;
      this.loadingMore = false;
    }
  };

  // newMessage 为 false 时（已读/删除/清理等控制事件）只刷新，不计入“N 条新信号”。
  handleSignal = (newMessage = true): void => {
    if (newMessage && this.state.status === 'ready' && this.state.pages > 1) {
      this.pendingSignal += 1;
    } else {
      void this.#loadFirst('silent');
    }
    notifyWorkspace();
  };

  patchItem(id: string, patch: Partial<MessageItem>): void {
    this.state = {
      ...this.state,
      items: this.state.items.map((item) => (item.id === id ? { ...item, ...patch } : item))
    };
  }

  removeItem(id: string): void {
    this.state = { ...this.state, items: this.state.items.filter((item) => item.id !== id) };
  }

  markRead = async (id: string, read: boolean): Promise<void> => {
    await setMessageRead(id, read);
    this.patchItem(id, {
      read,
      read_at: read ? Math.floor(Date.now() / 1000) : undefined
    });
    notifyWorkspace();
    this.#broadcast('inbox');
  };

  togglePin = async (item: MessageItem): Promise<void> => {
    const pinned = !item.pinned;
    await setMessagePinned(item.id, pinned);
    this.patchItem(item.id, { pinned });
    notifyWorkspace();
    this.#broadcast('inbox');
  };

  deleteItem = async (id: string): Promise<void> => {
    await deleteMessage(id);
    this.removeItem(id);
    notifyWorkspace();
    this.#broadcast('inbox');
  };
}

export const inbox = new InboxStore();
