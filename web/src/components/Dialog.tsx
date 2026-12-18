import { useEffect, useRef, type ReactNode } from 'react';
import { createPortal } from 'react-dom';

import { useI18n } from '../i18n/I18nProvider';
import { CloseIcon } from './Icons';

export function Dialog({
  open,
  eyebrow,
  title,
  description,
  onClose,
  children,
  footer,
  size = 'md',
  role = 'dialog'
}: {
  open: boolean;
  eyebrow?: string;
  title: string;
  description?: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  size?: 'md' | 'sm';
  role?: 'dialog' | 'alertdialog';
}) {
  const cardRef = useRef<HTMLDivElement>(null);
  const restoreRef = useRef<Element | null>(null);
  const { t } = useI18n();
  // onClose 每次渲染都是新的内联箭头；放进 ref，避免它变化导致下面的
  // effect 重跑、把焦点还给触发按钮再抢回对话框（表单会逐字失焦）。
  const onCloseRef = useRef(onClose);
  useEffect(() => {
    onCloseRef.current = onClose;
  });

  useEffect(() => {
    if (!open) return;
    restoreRef.current = document.activeElement;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    // 确认框按危险/非危险在按钮上标 data-autofocus；普通对话框没有该标记时聚焦卡片本身
    // （保留批次 1 行为），避免打开即把焦点落进某个表单控件。
    const autofocusTarget = cardRef.current?.querySelector<HTMLElement>('[data-autofocus]');
    (autofocusTarget ?? cardRef.current)?.focus();

    const handleKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.stopPropagation();
        onCloseRef.current();
        return;
      }
      if (event.key !== 'Tab' || !cardRef.current) return;
      const focusable = cardRef.current.querySelectorAll<HTMLElement>(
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
      if (restoreRef.current instanceof HTMLElement) {
        restoreRef.current.focus();
      }
    };
  }, [open]);

  if (!open) return null;

  return createPortal(
    <div
      className="dialog-backdrop"
      onMouseDown={(event) => {
        if (event.target !== event.currentTarget) return;
        // 阻止遮罩的默认 mousedown 把焦点重置到 body，确保卸载清理能把焦点还给触发按钮。
        event.preventDefault();
        onClose();
      }}
    >
      <div
        ref={cardRef}
        className={`dialog-card dialog-${size}`}
        role={role}
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
      >
        <header className="dialog-head">
          <div>
            {eyebrow && <span className="mono eyebrow">{eyebrow}</span>}
            <h2>{title}</h2>
            {description && <p>{description}</p>}
          </div>
          <button
            type="button"
            className="icon-button"
            onClick={onClose}
            aria-label={t('dialog.close')}
          >
            <CloseIcon size={18} />
          </button>
        </header>
        <div className="dialog-body">{children}</div>
        {footer && <footer className="dialog-actions">{footer}</footer>}
      </div>
    </div>,
    document.body
  );
}

export function ConfirmDialog({
  open,
  eyebrow,
  title,
  description,
  confirmLabel,
  cancelLabel,
  danger = false,
  busy = false,
  onCancel,
  onConfirm
}: {
  open: boolean;
  eyebrow?: string;
  title: string;
  description: ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
  busy?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const { t } = useI18n();
  return (
    <Dialog
      open={open}
      eyebrow={eyebrow ?? t('dialog.confirmEyebrow')}
      title={title}
      description={typeof description === 'string' ? description : undefined}
      onClose={busy ? () => {} : onCancel}
      size="sm"
      role="alertdialog"
      footer={
        <>
          <button
            type="button"
            className="btn btn-secondary"
            onClick={onCancel}
            disabled={busy}
            data-confirm-cancel=""
            // 危险操作初始焦点给取消，防止回车/误触直接执行破坏性动作。
            data-autofocus={danger ? 'true' : undefined}
          >
            {cancelLabel ?? t('common.cancel')}
          </button>
          <button
            type="button"
            className={danger ? 'btn btn-danger' : 'btn btn-primary'}
            onClick={onConfirm}
            disabled={busy}
            data-confirm-ok=""
            // 非危险确认（保存设置、重试等）初始焦点给主按钮，符合回车确认习惯。
            data-autofocus={danger ? undefined : 'true'}
          >
            {busy ? t('dialog.busy') : (confirmLabel ?? t('common.confirm'))}
          </button>
        </>
      }
    >
      {typeof description !== 'string' ? <div className="dialog-note">{description}</div> : null}
    </Dialog>
  );
}
