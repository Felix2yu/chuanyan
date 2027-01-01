<script lang="ts">
  import { t } from '../i18n.svelte';
  import Icon from './Icon.svelte';

  let { message, onRetry }: { message: string; onRetry: () => void } = $props();
</script>

<div class="fatal-screen">
  <div class="fatal-card">
    <span class="fatal-icon">
      <Icon name="Shield" size={22} />
    </span>
    <span class="mono eyebrow">{t('feedback.fatal.eyebrow')}</span>
    <h1>{t('feedback.fatal.title')}</h1>
    <p>{message}</p>
    <button type="button" class="btn btn-primary" onclick={onRetry}>
      <Icon name="Refresh" size={17} />
      {t('feedback.fatal.retry')}
    </button>
  </div>
</div>
