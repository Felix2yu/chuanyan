import { RefreshIcon, ShieldIcon, SignalMark } from "./Icons";
import { useI18n } from "../i18n/I18nProvider";

export function BootScreen() {
  const { t } = useI18n();
  return (
    <div className="boot-screen" role="status" aria-live="polite">
      <SignalMark className="signal-mark--lg" />
      <p className="boot-brand">{t("app.name")}</p>
      <p className="mono boot-hint">{t("feedback.boot")}</p>
    </div>
  );
}

export function FatalScreen({
  message,
  onRetry,
}: {
  message: string;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="fatal-screen">
      <div className="fatal-card">
        <span className="fatal-icon">
          <ShieldIcon size={22} />
        </span>
        <span className="mono eyebrow">{t("feedback.fatal.eyebrow")}</span>
        <h1>{t("feedback.fatal.title")}</h1>
        <p>{message}</p>
        <button type="button" className="btn btn-primary" onClick={onRetry}>
          <RefreshIcon size={17} />
          {t("feedback.fatal.retry")}
        </button>
      </div>
    </div>
  );
}

export function InlineError({
  message,
  onRetry,
}: {
  message: string;
  onRetry?: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="inline-error" role="alert">
      <span>{message}</span>
      {onRetry && (
        <button type="button" className="text-button" onClick={onRetry}>
          {t("feedback.inline.retry")}
        </button>
      )}
    </div>
  );
}

export function Skeleton({ width = "100%" }: { width?: string }) {
  return <span className="skeleton" style={{ width }} aria-hidden="true" />;
}
