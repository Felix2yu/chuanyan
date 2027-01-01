<script lang="ts">
  import type { Snippet } from 'svelte';
  import { t } from '../i18n.svelte';
  import Dialog from './Dialog.svelte';

  let {
    open,
    eyebrow = undefined,
    title,
    description,
    confirmLabel = undefined,
    cancelLabel = undefined,
    danger = false,
    busy = false,
    onCancel,
    onConfirm
  }: {
    open: boolean;
    eyebrow?: string;
    title: string;
    description: string | Snippet;
    confirmLabel?: string;
    cancelLabel?: string;
    danger?: boolean;
    busy?: boolean;
    onCancel: () => void;
    onConfirm: () => void;
  } = $props();

  const text = $derived(typeof description === 'string' ? description : null);
  const note = $derived(typeof description === 'string' ? null : description);
</script>

{#snippet footerSnippet()}
  <button
    type="button"
    class="btn btn-secondary"
    onclick={onCancel}
    disabled={busy}
    data-confirm-cancel=""
    // 危险操作初始焦点给取消，防止回车/误触直接执行破坏性动作。
    data-autofocus={danger ? 'true' : undefined}
  >
    {cancelLabel ?? t('common.cancel')}
  </button>
  <button
    type="button"
    class={danger ? 'btn btn-danger' : 'btn btn-primary'}
    onclick={onConfirm}
    disabled={busy}
    data-confirm-ok=""
    // 非危险确认（保存设置、重试等）初始焦点给主按钮，符合回车确认习惯。
    data-autofocus={danger ? undefined : 'true'}
  >
    {busy ? t('dialog.busy') : (confirmLabel ?? t('common.confirm'))}
  </button>
{/snippet}

<Dialog
  {open}
  eyebrow={eyebrow ?? t('dialog.confirmEyebrow')}
  {title}
  description={text ?? undefined}
  onClose={busy ? () => {} : onCancel}
  size="sm"
  role="alertdialog"
  footer={footerSnippet}
>
  {#if note}
    <div class="dialog-note">{@render note()}</div>
  {/if}
</Dialog>
