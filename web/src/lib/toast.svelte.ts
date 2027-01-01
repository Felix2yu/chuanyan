// 轻量提示：用于复制、动作执行等即时反馈，自动消失。
export type ToastTone = 'default' | 'success' | 'danger';

export interface ToastItem {
  id: number;
  message: string;
  tone: ToastTone;
}

export class ToastStore {
  item = $state<ToastItem | null>(null);

  #timer: number | null = null;
  #counter = 0;

  push = (message: string, tone: ToastTone = 'default'): void => {
    this.#counter += 1;
    this.item = { id: this.#counter, message, tone };
    if (this.#timer) window.clearTimeout(this.#timer);
    this.#timer = window.setTimeout(() => (this.item = null), 3600);
  };

  destroy(): void {
    if (this.#timer) window.clearTimeout(this.#timer);
    this.#timer = null;
  }
}

/** 每个页面实例各建一份，与 React 版 useToast 的组件级状态等价。 */
export function createToast(): ToastStore {
  return new ToastStore();
}
