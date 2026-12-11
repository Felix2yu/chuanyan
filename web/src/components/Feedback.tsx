import { RefreshIcon, ShieldIcon, SignalMark } from "./Icons";

export function BootScreen() {
  return (
    <div className="boot-screen" role="status" aria-live="polite">
      <SignalMark className="signal-mark--lg" />
      <p className="boot-brand">传言</p>
      <p className="mono boot-hint">正在接入信号…</p>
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
  return (
    <div className="fatal-screen">
      <div className="fatal-card">
        <span className="fatal-icon">
          <ShieldIcon size={22} />
        </span>
        <span className="mono eyebrow">CONNECTION LOST</span>
        <h1>信号没有接通</h1>
        <p>{message}</p>
        <button type="button" className="btn btn-primary" onClick={onRetry}>
          <RefreshIcon size={17} />
          重新连接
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
  return (
    <div className="inline-error" role="alert">
      <span>{message}</span>
      {onRetry && (
        <button type="button" className="text-button" onClick={onRetry}>
          重试
        </button>
      )}
    </div>
  );
}

export function Skeleton({ width = "100%" }: { width?: string }) {
  return <span className="skeleton" style={{ width }} aria-hidden="true" />;
}
