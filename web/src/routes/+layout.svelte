<script lang="ts">
  // 根布局 = 全局样式 / 模块单例初始化 / Service Worker / 全局异常兜底
  // （原 main.tsx 的 ErrorBoundary 语义：任一处渲染/回调异常时不整站白屏）
  // + 认证守卫与应用外壳（原 RequireAuth.tsx 与 AppShell.tsx）：
  // 未登录跳登录页，登录后渲染侧边导航 + 顶栏 + 路由出口；/login 单独裸渲染。
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { resolve } from '$app/paths';
  import { onMount } from 'svelte';
  import '../app.css';
  import '../lib/auth.svelte';
  import '../lib/theme.svelte';
  import BootScreen from '../lib/components/BootScreen.svelte';
  import FatalScreen from '../lib/components/FatalScreen.svelte';
  import Icon from '../lib/components/Icon.svelte';
  import LanguageSwitch from '../lib/components/LanguageSwitch.svelte';
  import SignalMark from '../lib/components/SignalMark.svelte';
  import ThemeQuickToggle from '../lib/components/ThemeQuickToggle.svelte';
  import { auth } from '../lib/auth.svelte';
  import type { IconName } from '../lib/icons';
  import { t } from '../lib/i18n.svelte';
  import type { MessageKey } from '../i18n/messages';
  import { workspace, type HealthStatus } from '../lib/workspace.svelte';

  let { children } = $props();

  let fatal = $state<string | null>(null);

  const navItems: Array<{ to: string; labelKey: MessageKey; icon: IconName; unread: boolean }> = [
    { to: '/inbox', labelKey: 'nav.inbox', icon: 'Inbox', unread: true },
    { to: '/topics', labelKey: 'nav.topics', icon: 'Hash', unread: false },
    { to: '/rules', labelKey: 'nav.rules', icon: 'Branch', unread: false },
    { to: '/deliveries', labelKey: 'nav.deliveries', icon: 'Send', unread: false },
    { to: '/tokens', labelKey: 'nav.tokens', icon: 'Key', unread: false },
    { to: '/settings', labelKey: 'nav.settings', icon: 'Sliders', unread: false }
  ];

  const healthLabels: Record<HealthStatus, MessageKey> = {
    checking: 'health.checking',
    online: 'health.online',
    offline: 'health.offline'
  };

  function formatCount(value: number | null | undefined): string {
    if (value === null || value === undefined) return '—';
    return value > 99 ? '99+' : String(value);
  }

  const pathname = $derived(page.url.pathname);
  // /login 及其子路径裸渲染（登录页自管 loading/error），不进外壳也不守卫。
  const isLogin = $derived(pathname === '/login' || pathname.startsWith('/login/'));
  const meta = $derived(
    navItems.find((item) => pathname === item.to || pathname.startsWith(`${item.to}/`)) ?? {
      to: '',
      labelKey: 'nav.brandRoot' as MessageKey
    }
  );
  const unread = $derived(workspace.overview.data?.unread ?? null);
  const initial = $derived(
    auth.user?.name?.trim().slice(0, 1).toUpperCase() || t('app.name').slice(0, 1).toUpperCase()
  );

  // 守卫：会话失效时回登录页，并记住来源路径（登录后跳回）。
  $effect(() => {
    if (isLogin || auth.status !== 'anonymous') return;
    const from = `${page.url.pathname}${page.url.search}`;
    void goto(resolve(`/login?from=${encodeURIComponent(from)}`), { replace: true });
  });

  // 工作台概览/健康探针的轮询跟随外壳（原 WorkspaceProvider 的挂载/卸载语义）。
  $effect(() => {
    if (isLogin || auth.status !== 'authenticated') return;
    workspace.start();
    return () => workspace.stop();
  });

  onMount(() => {
    const handleError = (event: ErrorEvent) => {
      const error = event.error instanceof Error ? event.error : event.message;
      console.error('界面渲染失败', error);
      fatal = error instanceof Error ? error.message : String(error);
    };
    const handleRejection = (event: PromiseRejectionEvent) => {
      const reason = event.reason;
      console.error('界面渲染失败', reason);
      fatal = reason instanceof Error ? reason.message : String(reason);
    };
    window.addEventListener('error', handleError);
    window.addEventListener('unhandledrejection', handleRejection);

    // 仅生产构建注册：dev 下无预缓存产物，注册只会带来噪音。
    // SvelteKit 3 不再走 transformIndexHtml，vite-plugin-pwa 的自动注入脚本
    // 不会进 HTML，注册必须由应用代码显式完成。
    if (import.meta.env.PROD && window.isSecureContext && 'serviceWorker' in navigator) {
      void import('virtual:pwa-register')
        .then(({ registerSW }) => registerSW({ immediate: true }))
        .catch((error) => console.warn('Service Worker 注册失败', error));
    }

    return () => {
      window.removeEventListener('error', handleError);
      window.removeEventListener('unhandledrejection', handleRejection);
    };
  });
</script>

{#if fatal}
  <div class="page">
    <div class="panel">
      <h2>{t('errorBoundary.title')}</h2>
      <p class="field-hint">{t('errorBoundary.body')}</p>
      <p class="mono field-hint">{fatal}</p>
      <button type="button" class="btn btn-primary" onclick={() => window.location.reload()}>
        {t('errorBoundary.reload')}
      </button>
    </div>
  </div>
{:else if isLogin}
  {@render children()}
{:else if auth.status === 'authenticated'}
  <div class="app-frame">
    <a class="skip-link" href="#main">{t('nav.skip')}</a>

    <aside class="sidebar">
      <div class="brand">
        <SignalMark />
        <div class="brand-copy">
          <span class="brand-name">{t('app.name')}</span>
          <span class="mono brand-sub">{t('brand.subtitle')}</span>
        </div>
      </div>

      <nav class="side-nav" aria-label={t('nav.main')}>
        {#each navItems as item (item.to)}
          <a
            href={resolve(item.to)}
            class="nav-link{pathname === item.to || pathname.startsWith(`${item.to}/`)
              ? ' is-active'
              : ''}"
          >
            <span class="nav-icon"><Icon name={item.icon} size={18} /></span>
            <span class="nav-label">{t(item.labelKey)}</span>
            {#if item.unread && unread !== null && unread > 0}
              <span class="nav-badge">{formatCount(unread)}</span>
            {/if}
          </a>
        {/each}
      </nav>

      <div class="sidebar-bottom">
        <div class="connection-row is-{workspace.health}" title={t(healthLabels[workspace.health])}>
          <span class="status-dot"></span>
          <span>{t(healthLabels[workspace.health])}</span>
        </div>

        <div class="user-card">
          <span class="avatar" aria-hidden="true">{initial}</span>
          <span class="user-copy">
            <span class="user-name">{auth.user?.name || t('auth.defaultAdmin')}</span>
            <span class="mono user-role">
              {auth.user?.isAdmin ? t('user.admin') : t('user.member')}
            </span>
          </span>
          <button
            type="button"
            class="icon-button"
            onclick={() => void auth.logout()}
            title={t('user.logout')}
            aria-label={t('user.logout')}
          >
            <Icon name="LogOut" size={17} />
          </button>
        </div>
      </div>
    </aside>

    <div class="app-main">
      <header class="topbar">
        <div class="topbar-title">
          <div class="topbar-brand-mobile">
            <SignalMark />
            <span class="brand-name">{t('app.name')}</span>
          </div>
          <nav class="topbar-breadcrumb" aria-label={t('nav.current')}>
            <span class="crumb-root">{t('nav.brandRoot')}</span>
            <span class="crumb-sep" aria-hidden="true">/</span>
            <span class="crumb-current">{t(meta.labelKey)}</span>
          </nav>
        </div>

        <div class="topbar-actions">
          <a
            href={resolve('/inbox')}
            class="unread-pill"
            aria-label={t('user.unreadAria', { count: formatCount(unread) })}
          >
            <Icon name="Inbox" size={15} />
            <span class="unread-count">{formatCount(unread)}</span>
            <span class="unread-label">{t('user.unread')}</span>
          </a>
          <span
            class="connection-chip is-{workspace.health}"
            title={t(healthLabels[workspace.health])}
          >
            <span class="status-dot"></span>
            <span class="connection-text">{t(healthLabels[workspace.health])}</span>
          </span>
          <LanguageSwitch compact />
          <ThemeQuickToggle />
          <button
            type="button"
            class="icon-button mobile-only"
            onclick={() => void auth.logout()}
            aria-label={t('user.logout')}
            title={t('user.logout')}
          >
            <Icon name="LogOut" size={18} />
          </button>
        </div>
      </header>

      <main id="main" class="app-content">
        <div class="route-frame{pathname === '/inbox' ? ' route-frame-wide' : ''}">
          {@render children()}
        </div>
      </main>
    </div>

    <nav class="mobile-nav" aria-label={t('nav.mobile')}>
      {#each navItems as item (item.to)}
        <a
          href={resolve(item.to)}
          class="mobile-nav-link{pathname === item.to || pathname.startsWith(`${item.to}/`)
            ? ' is-active'
            : ''}"
        >
          <span class="mobile-nav-icon">
            <Icon name={item.icon} size={19} />
            {#if item.unread && unread !== null && unread > 0}
              <span class="mobile-nav-dot" aria-hidden="true"></span>
            {/if}
          </span>
          <span>{t(item.labelKey)}</span>
        </a>
      {/each}
    </nav>
  </div>
{:else if auth.status === 'loading'}
  <BootScreen />
{:else if auth.status === 'error'}
  <FatalScreen message={auth.error} onRetry={auth.retry} />
{/if}
