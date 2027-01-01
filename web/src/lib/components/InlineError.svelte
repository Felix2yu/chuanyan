<script lang="ts">
  import { t } from '../i18n.svelte';

  let { message, onRetry = undefined }: { message: string; onRetry?: () => void } = $props();
</script>

<div class="inline-error" role="alert">
  <span>{message}</span>
  {#if onRetry}
    <button type="button" class="text-button" onclick={onRetry}>
      {t('feedback.inline.retry')}
    </button>
  {/if}
</div>
