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
import { useI18n } from "../i18n/I18nProvider";
import { LanguageSwitch } from "../i18n/LanguageSwitch";

function resolveFrom(state: unknown): string {
  const from = (state as { from?: unknown } | null)?.from;
  if (typeof from === "string" && from.startsWith("/") && !from.startsWith("//")) {
    return from;
  }
  return "/inbox";
}

export function LoginPage() {
  const { status, error: sessionError, login, retry } = useAuth();
  const { t } = useI18n();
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
      setError(t("login.tokenRequired"));
      return;
    }
    setSubmitting(true);
    setError("");
    try {
      await login(value);
      navigate(from, { replace: true });
    } catch (caught) {
      setError(
        caught instanceof ApiError ? caught.message : t("login.failed"),
      );
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="login-page">
      <div className="login-theme">
        <LanguageSwitch compact />
        <ThemeQuickToggle />
      </div>

      <section className="login-hero">
        <div className="brand brand--hero">
          <SignalMark />
          <div className="brand-copy">
            <span className="brand-name">{t("app.name")}</span>
            <span className="mono brand-sub">{t("brand.subtitle")}</span>
          </div>
        </div>

        <div className="hero-copy">
          <span className="mono eyebrow">{t("brand.tagline")}</span>
          <h1>
            {t("login.headlineA")}
            <br />
            {t("login.headlineB")}
          </h1>
          <p>{t("login.intro")}</p>
        </div>

        <ol className="hero-steps">
          <li>
            <span className="mono">01</span>
            <div>
              <h3>{t("login.step1.title")}</h3>
              <p>{t("login.step1.body")}</p>
            </div>
          </li>
          <li>
            <span className="mono">02</span>
            <div>
              <h3>{t("login.step2.title")}</h3>
              <p>{t("login.step2.body")}</p>
            </div>
          </li>
          <li>
            <span className="mono">03</span>
            <div>
              <h3>{t("login.step3.title")}</h3>
              <p>{t("login.step3.body")}</p>
            </div>
          </li>
        </ol>

        <p className="mono login-foot">{t("login.foot")}</p>
      </section>

      <section className="login-panel">
        <div className="login-card">
          <span className="mono eyebrow">{t("login.adminAccess")}</span>
          <h2>{t("login.title")}</h2>
          <p className="login-intro">{t("login.intro2")}</p>

          <form onSubmit={handleSubmit} className="login-form" noValidate>
            <label className="field-label" htmlFor="admin-token">
              {t("login.tokenLabel")}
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
                aria-label={visible ? t("login.hideToken") : t("login.showToken")}
                title={visible ? t("login.hideToken") : t("login.showToken")}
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
                  {t("login.verifying")}
                </>
              ) : (
                <>
                  {t("login.submit")}
                  <ArrowRightIcon size={17} />
                </>
              )}
            </button>
          </form>

          <div className="login-note">
            <ShieldIcon size={17} />
            <span>{t("login.note")}</span>
          </div>
        </div>
      </section>
    </div>
  );
}
