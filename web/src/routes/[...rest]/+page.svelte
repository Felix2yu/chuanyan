<script lang="ts">
  // 通配路由（原 App.tsx 的 `*` → NotFoundPage），在应用外壳内渲染。
  import { resolve } from '$app/paths';
  import { t } from '../../lib/i18n.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import SignalMark from '../../lib/components/SignalMark.svelte';
</script>

<div class="page">
  <div class="panel not-found">
    <SignalMark className="signal-mark--lg" />
    <span class="mono eyebrow">{t('notFound.eyebrow')}</span>
    <h1>{t('notFound.title')}</h1>
    <p>{t('notFound.body')}</p>
    <a href={resolve('/inbox')} class="btn btn-primary">
      {t('notFound.back')}
      <Icon name="ArrowRight" size={16} />
    </a>
  </div>
</div>
