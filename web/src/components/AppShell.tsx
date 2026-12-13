import { Link, NavLink, Outlet, useLocation } from "react-router-dom";

import { useAuth } from "../auth/AuthProvider";
import { useI18n } from "../i18n/I18nProvider";
import { LanguageSwitch } from "../i18n/LanguageSwitch";
import type { MessageKey } from "../i18n/messages";
import { WorkspaceProvider, useWorkspace, type HealthStatus } from "../hooks/useWorkspace";
import { ThemeQuickToggle } from "./ThemeControls";
import {
  BranchIcon,
  HashIcon,
  InboxIcon,
  KeyIcon,
  LogOutIcon,
  SendIcon,
  SignalMark,
  SlidersIcon,
} from "./Icons";

const navItems: Array<{
  to: string;
  labelKey: MessageKey;
  icon: typeof InboxIcon;
  unread: boolean;
}> = [
  { to: "/inbox", labelKey: "nav.inbox", icon: InboxIcon, unread: true },
  { to: "/topics", labelKey: "nav.topics", icon: HashIcon, unread: false },
  { to: "/rules", labelKey: "nav.rules", icon: BranchIcon, unread: false },
  { to: "/deliveries", labelKey: "nav.deliveries", icon: SendIcon, unread: false },
  { to: "/tokens", labelKey: "nav.tokens", icon: KeyIcon, unread: false },
  { to: "/settings", labelKey: "nav.settings", icon: SlidersIcon, unread: false },
];

const mobileNav = navItems;

const pageMeta: Array<{ to: string; titleKey: MessageKey }> = navItems.map((item) => ({
  to: item.to,
  titleKey: item.labelKey,
}));

const healthLabels: Record<HealthStatus, MessageKey> = {
  checking: "health.checking",
  online: "health.online",
  offline: "health.offline",
};

function formatCount(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—";
  return value > 99 ? "99+" : String(value);
}

function resolveMeta(pathname: string): { titleKey: MessageKey } {
  return (
    pageMeta.find((item) => pathname === item.to || pathname.startsWith(`${item.to}/`)) ?? {
      titleKey: "nav.brandRoot",
    }
  );
}

export function AppShell() {
  return (
    <WorkspaceProvider>
      <AppFrame />
    </WorkspaceProvider>
  );
}

function AppFrame() {
  const location = useLocation();
  const { user, logout } = useAuth();
  const { overview, health } = useWorkspace();
  const { t } = useI18n();
  const unread = overview.data?.unread ?? null;
  const meta = resolveMeta(location.pathname);
  const initial =
    user?.name?.trim().slice(0, 1).toUpperCase() || t("app.name").slice(0, 1).toUpperCase();

  return (
    <div className="app-frame">
      <a className="skip-link" href="#main">
        {t("nav.skip")}
      </a>

      <aside className="sidebar">
        <div className="brand">
          <SignalMark />
          <div className="brand-copy">
            <span className="brand-name">{t("app.name")}</span>
            <span className="mono brand-sub">{t("brand.subtitle")}</span>
          </div>
        </div>

        <nav className="side-nav" aria-label={t("nav.main")}>
          {navItems.map((item) => {
            const Icon = item.icon;
            return (
              <NavLink
                key={item.to}
                to={item.to}
                className={({ isActive }) => `nav-link${isActive ? " is-active" : ""}`}
              >
                <span className="nav-icon">
                  <Icon size={18} />
                </span>
                <span className="nav-label">{t(item.labelKey)}</span>
                {item.unread && unread !== null && unread > 0 && (
                  <span className="nav-badge">{formatCount(unread)}</span>
                )}
              </NavLink>
            );
          })}
        </nav>

        <div className="sidebar-bottom">
          <div className={`connection-row is-${health}`} title={t(healthLabels[health])}>
            <span className="status-dot" />
            <span>{t(healthLabels[health])}</span>
          </div>

          <div className="user-card">
            <span className="avatar" aria-hidden="true">
              {initial}
            </span>
            <span className="user-copy">
              <span className="user-name">{user?.name || t("auth.defaultAdmin")}</span>
              <span className="mono user-role">
                {user?.isAdmin ? t("user.admin") : t("user.member")}
              </span>
            </span>
            <button
              type="button"
              className="icon-button"
              onClick={() => void logout()}
              title={t("user.logout")}
              aria-label={t("user.logout")}
            >
              <LogOutIcon size={17} />
            </button>
          </div>
        </div>
      </aside>

      <div className="app-main">
        <header className="topbar">
          <div className="topbar-title">
            <div className="topbar-brand-mobile">
              <SignalMark />
              <span className="brand-name">{t("app.name")}</span>
            </div>
            <nav className="topbar-breadcrumb" aria-label={t("nav.current")}>
              <span className="crumb-root">{t("nav.brandRoot")}</span>
              <span className="crumb-sep" aria-hidden="true">
                /
              </span>
              <span className="crumb-current">{t(meta.titleKey)}</span>
            </nav>
          </div>

          <div className="topbar-actions">
            <Link
              to="/inbox"
              className="unread-pill"
              aria-label={t("user.unreadAria", { count: formatCount(unread) })}
            >
              <InboxIcon size={15} />
              <span className="unread-count">{formatCount(unread)}</span>
              <span className="unread-label">{t("user.unread")}</span>
            </Link>
            <span className={`connection-chip is-${health}`} title={t(healthLabels[health])}>
              <span className="status-dot" />
              <span className="connection-text">{t(healthLabels[health])}</span>
            </span>
            <LanguageSwitch compact />
            <ThemeQuickToggle />
            <button
              type="button"
              className="icon-button mobile-only"
              onClick={() => void logout()}
              aria-label={t("user.logout")}
              title={t("user.logout")}
            >
              <LogOutIcon size={18} />
            </button>
          </div>
        </header>

        <main id="main" className="app-content">
          <div
            className={`route-frame${location.pathname === "/inbox" ? " route-frame-wide" : ""}`}
            key={location.pathname}
          >
            <Outlet />
          </div>
        </main>
      </div>

      <nav className="mobile-nav" aria-label={t("nav.mobile")}>
        {mobileNav.map((item) => {
          const Icon = item.icon;
          return (
            <NavLink
              key={item.to}
              to={item.to}
              className={({ isActive }) => `mobile-nav-link${isActive ? " is-active" : ""}`}
            >
              <span className="mobile-nav-icon">
                <Icon size={19} />
                {item.unread && unread !== null && unread > 0 && (
                  <span className="mobile-nav-dot" aria-hidden="true" />
                )}
              </span>
              <span>{t(item.labelKey)}</span>
            </NavLink>
          );
        })}
      </nav>
    </div>
  );
}
