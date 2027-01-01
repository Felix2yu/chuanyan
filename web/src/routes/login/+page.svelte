<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { resolve } from '$app/paths';
  import { ApiError } from '../../api/client';
  import { auth } from '../../lib/auth.svelte';
  import BootScreen from '../../lib/components/BootScreen.svelte';
  import FatalScreen from '../../lib/components/FatalScreen.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import SignalMark from '../../lib/components/SignalMark.svelte';
  import ThemeQuickToggle from '../../lib/components/ThemeQuickToggle.svelte';
  import { t } from '../../lib/i18n.svelte';
  import LanguageSwitch from '../../lib/components/LanguageSwitch.svelte';

  function resolveFrom(value: string | null): string {
    if (value && value.startsWith('/') && !value.startsWith('//')) {
      return value;
    }
    return '/inbox';
  }

  const from = $derived(resolveFrom(page.url.searchParams.get('from')));

  let token = $state('');
  let visible = $state(false);
  let submitting = $state(false);
  let error = $state('');
  let tokenInput = $state<HTMLInputElement | null>(null);

  // 原 autofocus 属性改为编程式聚焦：输入框挂载后自动获得焦点（等效但不触发 a11y 警告）。
  $effect(() => {
    tokenInput?.focus();
  });

  // 已登录（含登录成功后）跳回来源页。
  $effect(() => {
    if (auth.status === 'authenticated') {
      void goto(resolve(from), { replace: true });
    }
  });

  async function handleSubmit(event: SubmitEvent) {
    event.preventDefault();
    const value = token.trim();
    if (!value) {
      error = t('login.tokenRequired');
      return;
    }
    submitting = true;
    error = '';
    try {
      await auth.login(value);
      // 登录成功后由上面的 $effect 统一跳转。
    } catch (caught) {
      error = caught instanceof ApiError ? caught.message : t('login.failed');
    } finally {
      submitting = false;
    }
  }
</script>

{#if auth.status === 'loading'}
  <BootScreen />
{:else if auth.status === 'error'}
  <FatalScreen message={auth.error} onRetry={auth.retry} />
{:else if auth.status !== 'authenticated'}
  <div class="login-page">
    <div class="login-theme">
      <LanguageSwitch compact />
      <ThemeQuickToggle />
    </div>

    <section class="login-hero">
      <div class="brand brand--hero">
        <SignalMark />
        <div class="brand-copy">
          <span class="brand-name">{t('app.name')}</span>
          <span class="mono brand-sub">{t('brand.subtitle')}</span>
        </div>
      </div>

      <div class="hero-copy">
        <span class="mono eyebrow">{t('brand.tagline')}</span>
        <h1>
          {t('login.headlineA')}
          <br />
          {t('login.headlineB')}
        </h1>
        <p>{t('login.intro')}</p>
      </div>

      <ol class="hero-steps">
        <li>
          <span class="mono">01</span>
          <div>
            <h3>{t('login.step1.title')}</h3>
            <p>{t('login.step1.body')}</p>
          </div>
        </li>
        <li>
          <span class="mono">02</span>
          <div>
            <h3>{t('login.step2.title')}</h3>
            <p>{t('login.step2.body')}</p>
          </div>
        </li>
        <li>
          <span class="mono">03</span>
          <div>
            <h3>{t('login.step3.title')}</h3>
            <p>{t('login.step3.body')}</p>
          </div>
        </li>
      </ol>

      <p class="mono login-foot">{t('login.foot')}</p>
    </section>

    <section class="login-panel">
      <div class="login-card">
        <span class="mono eyebrow">{t('login.adminAccess')}</span>
        <h2>{t('login.title')}</h2>
        <p class="login-intro">{t('login.intro2')}</p>

        <form onsubmit={handleSubmit} class="login-form" novalidate>
          <label class="field-label" for="admin-token">{t('login.tokenLabel')}</label>
          <div class="token-field">
            <input
              id="admin-token"
              name="token"
              type={visible ? 'text' : 'password'}
              class="text-input"
              bind:value={token}
              bind:this={tokenInput}
              placeholder="tk_…"
              autocomplete="current-password"
              spellcheck="false"
            />
            <button
              type="button"
              class="icon-button token-visibility"
              onclick={() => (visible = !visible)}
              aria-label={visible ? t('login.hideToken') : t('login.showToken')}
              title={visible ? t('login.hideToken') : t('login.showToken')}
            >
              {#if visible}
                <Icon name="EyeOff" size={18} />
              {:else}
                <Icon name="Eye" size={18} />
              {/if}
            </button>
          </div>

          {#if error}
            <div class="form-error" role="alert">{error}</div>
          {/if}

          <button type="submit" class="btn btn-primary login-submit" disabled={submitting}>
            {#if submitting}
              <span class="spinner" aria-hidden="true"></span>
              {t('login.verifying')}
            {:else}
              {t('login.submit')}
              <Icon name="ArrowRight" size={17} />
            {/if}
          </button>
        </form>

        <div class="login-note">
          <Icon name="Shield" size={17} />
          <span>{t('login.note')}</span>
        </div>
      </div>
    </section>
  </div>
{/if}
