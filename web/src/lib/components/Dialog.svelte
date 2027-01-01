<script lang="ts">
  // 模态对话框：焦点陷阱、Esc 关闭、滚动锁、焦点归还（原 Dialog.tsx 逐条对应）。
  import type { Snippet } from 'svelte';
  import { t } from '../i18n.svelte';
  import { portal } from '../portal';
  import Icon from './Icon.svelte';

  let {
    open = false,
    eyebrow = undefined,
    title,
    description = undefined,
    onClose,
    children,
    footer = undefined,
    size = 'md',
    role = 'dialog'
  }: {
    open: boolean;
    eyebrow?: string;
    title: string;
    description?: string;
    onClose: () => void;
    children: Snippet;
    footer?: Snippet;
    size?: 'md' | 'sm';
    role?: 'dialog' | 'alertdialog';
  } = $props();

  let card = $state<HTMLDivElement | null>(null);
  // 触发对话框的元素，关闭时把焦点还回去（不参与渲染，普通变量即可）。
  let restore: Element | null = null;

  $effect(() => {
    if (!open) return;
    restore = document.activeElement;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    // 确认框按危险/非危险在按钮上标 data-autofocus；普通对话框没有该标记时聚焦卡片本身
    // （保留批次 1 行为），避免打开即把焦点落进某个表单控件。
    const autofocusTarget = card?.querySelector<HTMLElement>('[data-autofocus]');
    (autofocusTarget ?? card)?.focus();

    const handleKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.stopPropagation();
        onClose();
        return;
      }
      if (event.key !== 'Tab' || !card) return;
      const focusable = card.querySelectorAll<HTMLElement>(
        'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
      );
      if (focusable.length === 0) return;
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };

    document.addEventListener('keydown', handleKey, true);
    return () => {
      document.removeEventListener('keydown', handleKey, true);
      document.body.style.overflow = previousOverflow;
      if (restore instanceof HTMLElement) {
        restore.focus();
      }
    };
  });
</script>

{#if open}
  <div
    class="dialog-backdrop"
    role="presentation"
    {@attach portal}
    onmousedown={(event) => {
      if (event.target !== event.currentTarget) return;
      // 阻止遮罩的默认 mousedown 把焦点重置到 body，确保卸载清理能把焦点还给触发按钮。
      event.preventDefault();
      onClose();
    }}
  >
    <div
      bind:this={card}
      class="dialog-card dialog-{size}"
      {role}
      aria-modal="true"
      aria-label={title}
      tabindex="-1"
    >
      <header class="dialog-head">
        <div>
          {#if eyebrow}<span class="mono eyebrow">{eyebrow}</span>{/if}
          <h2>{title}</h2>
          {#if description}<p>{description}</p>{/if}
        </div>
        <button type="button" class="icon-button" onclick={onClose} aria-label={t('dialog.close')}>
          <Icon name="Close" size={18} />
        </button>
      </header>
      <div class="dialog-body">{@render children()}</div>
      {#if footer}
        <footer class="dialog-actions">{@render footer()}</footer>
      {/if}
    </div>
  </div>
{/if}
