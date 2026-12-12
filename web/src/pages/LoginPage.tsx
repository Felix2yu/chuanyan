import { useState, type FormEvent } from "react";
import { Navigate, useLocation, useNavigate } from "react-router-dom";

import { ApiError } from "../api/client";
import { useAuth } from "../auth/AuthProvider";
import { BootScreen, FatalScreen } from "../components/Feedback";
import {
  ArrowRightIcon,
  EyeIcon,
  EyeOffIcon,
  ShieldIcon,
  SignalMark,
} from "../components/Icons";
import { ThemeQuickToggle } from "../components/ThemeControls";

function resolveFrom(state: unknown): string {
  const from = (state as { from?: unknown } | null)?.from;
  if (typeof from === "string" && from.startsWith("/") && !from.startsWith("//")) {
    return from;
  }
  return "/inbox";
}

export function LoginPage() {
  const { status, error: sessionError, login, retry } = useAuth();
  const location = useLocation();
  const navigate = useNavigate();
  const from = resolveFrom(location.state);
  const [token, setToken] = useState("");
  const [visible, setVisible] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");

  if (status === "loading") {
    return <BootScreen />;
  }
  if (status === "error") {
    return <FatalScreen message={sessionError} onRetry={retry} />;
  }
  if (status === "authenticated") {
    return <Navigate to={from} replace />;
  }

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const value = token.trim();
    if (!value) {
      setError("请输入管理员令牌");
      return;
    }
    setSubmitting(true);
    setError("");
    try {
      await login(value);
      navigate(from, { replace: true });
    } catch (caught) {
      setError(
        caught instanceof ApiError ? caught.message : "登录失败，请稍后重试",
      );
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="login-page">
      <div className="login-theme">
        <ThemeQuickToggle />
      </div>

      <section className="login-hero">
        <div className="brand brand--hero">
          <SignalMark />
          <div className="brand-copy">
            <span className="brand-name">传言</span>
            <span className="mono brand-sub">CHUANYAN · SIGNAL DESK</span>
          </div>
        </div>

        <div className="hero-copy">
          <span className="mono eyebrow">PERSONAL SIGNAL STATION</span>
          <h1>
            把散落的提醒，
            <br />
            收进同一条信号。
          </h1>
          <p>
            Apprise 负责送达，传言负责留下现场。发布、筛选、转发和追踪，
            都在这一处安静的个人信号台完成。
          </p>
        </div>

        <ol className="hero-steps">
          <li>
            <span className="mono">01</span>
            <div>
              <h3>任意应用发布</h3>
              <p>沿用 Apprise 的 ntfys:// 地址，不改造现有通知链路。</p>
            </div>
          </li>
          <li>
            <span className="mono">02</span>
            <div>
              <h3>规则决定去向</h3>
              <p>按主题、优先级和标签转发到 Webhook 或另一个主题。</p>
            </div>
          </li>
          <li>
            <span className="mono">03</span>
            <div>
              <h3>现场始终可查</h3>
              <p>已读、钉住、附件与投递记录都保留在本地 SQLite。</p>
            </div>
          </li>
        </ol>

        <p className="mono login-foot">LOCAL FIRST · DEFAULT 127.0.0.1</p>
      </section>

      <section className="login-panel">
        <div className="login-card">
          <span className="mono eyebrow">ADMIN ACCESS</span>
          <h2>回到信号台</h2>
          <p className="login-intro">
            使用管理员令牌登录。首次启动时，它来自环境变量{" "}
            <code>CHUANYAN_ADMIN_TOKEN</code>。
          </p>

          <form onSubmit={handleSubmit} className="login-form" noValidate>
            <label className="field-label" htmlFor="admin-token">
              管理员令牌
            </label>
            <div className="token-field">
              <input
                id="admin-token"
                name="token"
                type={visible ? "text" : "password"}
                className="text-input"
                value={token}
                onChange={(event) => setToken(event.target.value)}
                placeholder="tk_…"
                autoComplete="current-password"
                autoFocus
                spellCheck={false}
              />
              <button
                type="button"
                className="icon-button token-visibility"
                onClick={() => setVisible((current) => !current)}
                aria-label={visible ? "隐藏令牌" : "显示令牌"}
                title={visible ? "隐藏令牌" : "显示令牌"}
              >
                {visible ? <EyeOffIcon size={18} /> : <EyeIcon size={18} />}
              </button>
            </div>

            {error && (
              <div className="form-error" role="alert">
                {error}
              </div>
            )}

            <button type="submit" className="btn btn-primary login-submit" disabled={submitting}>
              {submitting ? (
                <>
                  <span className="spinner" aria-hidden="true" />
                  正在验证
                </>
              ) : (
                <>
                  进入传言
                  <ArrowRightIcon size={17} />
                </>
              )}
            </button>
          </form>

          <div className="login-note">
            <ShieldIcon size={17} />
            <span>令牌仅用于本次登录，服务端以 HttpOnly 会话保存状态，不写入浏览器存储。</span>
          </div>
        </div>
      </section>
    </div>
  );
}
