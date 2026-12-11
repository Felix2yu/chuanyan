import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";

import { CheckIcon, ShieldIcon } from "./Icons";

export type ToastTone = "default" | "success" | "danger";

export interface ToastItem {
  id: number;
  message: string;
  tone: ToastTone;
}

/** 轻量提示：用于复制、动作执行等即时反馈，自动消失。 */
export function useToast() {
  const [toast, setToast] = useState<ToastItem | null>(null);
  const timerRef = useRef<number | null>(null);
  const counterRef = useRef(0);

  const push = useCallback((message: string, tone: ToastTone = "default") => {
    counterRef.current += 1;
    setToast({ id: counterRef.current, message, tone });
    if (timerRef.current) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setToast(null), 3600);
  }, []);

  useEffect(
    () => () => {
      if (timerRef.current) window.clearTimeout(timerRef.current);
    },
    [],
  );

  return { toast, push };
}

export function ToastViewport({ toast }: { toast: ToastItem | null }) {
  if (!toast) return null;
  return createPortal(
    <div className="toast-viewport" role="status" aria-live="polite">
      <div key={toast.id} className={`toast toast-${toast.tone}`}>
        <span className="toast-icon">
          {toast.tone === "success" ? <CheckIcon size={16} /> : <ShieldIcon size={16} />}
        </span>
        <span>{toast.message}</span>
      </div>
    </div>,
    document.body,
  );
}
