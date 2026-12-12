import { useCallback } from "react";

import { getMessage } from "../api/messages";
import { translate } from "../i18n/messages";

const storageKey = "chuanyan.notify.arrival";

export function isArrivalNotifyEnabled(): boolean {
  try {
    return window.localStorage.getItem(storageKey) === "1";
  } catch {
    return false;
  }
}

export function setArrivalNotifyEnabled(enabled: boolean): void {
  try {
    window.localStorage.setItem(storageKey, enabled ? "1" : "0");
  } catch {
    // 隐私模式下 localStorage 不可写时静默降级。
  }
}

/**
 * 页面不在前台时用系统通知提示新消息。需要用户已授予 Notification 权限，
 * 且开关打开；SSE 只带消息 ID，因此按 ID 取一次详情。
 */
export function useArrivalNotify(): (id: string) => void {
  return useCallback((id: string) => {
    if (!isArrivalNotifyEnabled()) return;
    if (document.visibilityState === "visible") return;
    if (typeof Notification === "undefined" || Notification.permission !== "granted") return;
    void getMessage(id)
      .then((detail) => {
        const body = (detail.message || detail.topic).slice(0, 160);
        new Notification(detail.title || translate("app.name"), { body, tag: detail.id });
      })
      .catch(() => {
        // 取不到详情就放弃提醒，不打断主流程。
      });
  }, []);
}
