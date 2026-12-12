import { Link, NavLink, Outlet, useLocation } from "react-router-dom";

import { useAuth } from "../auth/AuthProvider";
import { WorkspaceProvider, useWorkspace, type HealthStatus } from "../hooks/useWorkspace";
import { ThemeQuickToggle, AppearancePanel } from "./ThemeControls";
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

const navItems = [
  { to: "/inbox", label: "收件箱", kicker: "INBOX", icon: InboxIcon, unread: true },
  { to: "/topics", label: "主题", kicker: "TOPICS", icon: HashIcon, unread: false },
  { to: "/rules", label: "规则", kicker: "RULES", icon: BranchIcon, unread: false },
  { to: "/deliveries", label: "投递", kicker: "DELIVERIES", icon: SendIcon, unread: false },
  { to: "/tokens", label: "令牌", kicker: "TOKENS", icon: KeyIcon, unread: false },
  { to: "/settings", label: "设置", kicker: "SETTINGS", icon: SlidersIcon, unread: false },
];

const mobileNav = navItems.filter((item) =>
  ["/inbox", "/topics", "/rules", "/deliveries", "/tokens", "/settings"].includes(item.to),
);

const pageMeta = [
  { to: "/inbox", kicker: "INBOX", title: "收件箱" },
  { to: "/topics", kicker: "TOPICS", title: "主题" },
  { to: "/rules", kicker: "RULES", title: "规则" },
  { to: "/deliveries", kicker: "DELIVERIES", title: "投递" },
  { to: "/tokens", kicker: "TOKENS", title: "令牌" },
  { to: "/settings", kicker: "SETTINGS", title: "设置" },
];

const healthLabels: Record<HealthStatus, string> = {
  checking: "连接中",
  online: "服务在线",
  offline: "连接中断",
};

function formatCount(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—";
  return value > 99 ? "99+" : String(value);
}

function resolveMeta(pathname: string) {
  return (
    pageMeta.find((item) => pathname === item.to || pathname.startsWith(`${item.to}/`)) ?? {
      kicker: "SIGNAL",
      title: "传言",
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
  const unread = overview.data?.unread ?? null;
  const meta = resolveMeta(location.pathname);
  const initial = user?.name?.trim().slice(0, 1).toUpperCase() || "传";

  return (
    <div className="app-frame">
      <a className="skip-link" href="#main">
        跳到主要内容
      </a>

      <aside className="sidebar">
        <div className="brand">
          <SignalMark />
          <div className="brand-copy">
            <span className="brand-name">传言</span>
            <span className="mono brand-sub">CHUANYAN · SIGNAL DESK</span>
          </div>
        </div>

        <nav className="side-nav" aria-label="主导航">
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
                <span className="nav-copy">
                  <span className="nav-label">{item.label}</span>
                  <span className="mono nav-kicker">{item.kicker}</span>
                </span>
                {item.unread && unread !== null && unread > 0 && (
                  <span className="nav-badge">{formatCount(unread)}</span>
                )}
              </NavLink>
            );
          })}
        </nav>

        <div className="sidebar-bottom">
          <div className={`connection-row is-${health}`} title={healthLabels[health]}>
            <span className="status-dot" />
            <span>{healthLabels[health]}</span>
            <span className="mono connection-code">
              {health === "online" ? "LIVE" : health === "checking" ? "SYNC" : "OFF"}
            </span>
          </div>

          <AppearancePanel compact />

          <div className="user-card">
            <span className="avatar" aria-hidden="true">
              {initial}
            </span>
            <span className="user-copy">
              <span className="user-name">{user?.name || "管理员"}</span>
              <span className="mono user-role">{user?.isAdmin ? "ADMIN" : "MEMBER"}</span>
            </span>
            <button type="button" className="icon-button" onClick={() => void logout()} title="退出登录" aria-label="退出登录">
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
              <span className="brand-name">传言</span>
            </div>
            <nav className="topbar-breadcrumb" aria-label="当前位置">
              <span className="crumb-root">传言</span>
              <span className="crumb-sep" aria-hidden="true">
                /
              </span>
              <span className="mono crumb-current">{meta.kicker}</span>
            </nav>
          </div>

          <div className="topbar-actions">
            <Link to="/inbox" className="unread-pill" aria-label={`未读消息 ${formatCount(unread)} 条`}>
              <InboxIcon size={15} />
              <span className="unread-count">{formatCount(unread)}</span>
              <span className="unread-label">未读</span>
            </Link>
            <span className={`connection-chip is-${health}`} title={healthLabels[health]}>
              <span className="status-dot" />
              <span className="connection-text">{healthLabels[health]}</span>
            </span>
            <ThemeQuickToggle />
            <button
              type="button"
              className="icon-button mobile-only"
              onClick={() => void logout()}
              aria-label="退出登录"
              title="退出登录"
            >
              <LogOutIcon size={18} />
            </button>
          </div>
        </header>

        <main id="main" className="app-content">
          <div className="route-frame" key={location.pathname}>
            <Outlet />
          </div>
        </main>
      </div>

      <nav className="mobile-nav" aria-label="移动端导航">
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
              <span>{item.label}</span>
            </NavLink>
          );
        })}
      </nav>
    </div>
  );
}
