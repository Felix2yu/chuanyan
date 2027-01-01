// 工作台概览与健康状态（替代 WorkspaceProvider）：
// 概览 30s 轮询 + 全局刷新事件，健康探针 15s 轮询；由 AppShell 布局 start/stop。
import { apiRequest, checkHealth } from '../api/client';
import type { Overview } from '../api/types';
import { translate } from '../i18n/messages';

export type RequestStatus = 'loading' | 'ready' | 'error';
export type HealthStatus = 'checking' | 'online' | 'offline';

export interface OverviewState {
  status: RequestStatus;
  data: Overview | null;
  error: string;
}

class WorkspaceStore {
  overview = $state<OverviewState>({ status: 'loading', data: null, error: '' });
  health = $state<HealthStatus>('checking');

  #started = false;
  #overviewTimer: number | null = null;
  #healthTimer: number | null = null;

  #onRefresh = () => void this.refresh(true);

  start(): void {
    if (this.#started) return;
    this.#started = true;
    void this.refresh(true);
    this.#overviewTimer = window.setInterval(() => void this.refresh(true), 30_000);
    window.addEventListener('chuanyan:refresh', this.#onRefresh);
    void this.#checkHealth();
    this.#healthTimer = window.setInterval(() => void this.#checkHealth(), 15_000);
  }

  stop(): void {
    if (!this.#started) return;
    this.#started = false;
    if (this.#overviewTimer !== null) window.clearInterval(this.#overviewTimer);
    if (this.#healthTimer !== null) window.clearInterval(this.#healthTimer);
    this.#overviewTimer = null;
    this.#healthTimer = null;
    window.removeEventListener('chuanyan:refresh', this.#onRefresh);
  }

  async refresh(silent: boolean): Promise<void> {
    if (!silent) {
      if (!this.overview.data) {
        this.overview = { status: 'loading', data: null, error: '' };
      }
    }
    try {
      const data = await apiRequest<Overview>('/overview');
      this.overview = { status: 'ready', data, error: '' };
    } catch (error) {
      const message =
        error instanceof Error ? error.message : translate('workspace.overviewFailed');
      this.overview = this.overview.data
        ? { ...this.overview, error: message }
        : { status: 'error', data: null, error: message };
    }
  }

  async #checkHealth(): Promise<void> {
    const ok = await checkHealth();
    // 探针可能在 stop() 之后返回，不能把过期结果写回已停用的 store。
    if (!this.#started) return;
    this.health = ok ? 'online' : 'offline';
  }
}

export const workspace = new WorkspaceStore();
