<script lang="ts">
  import { t } from '../i18n.svelte';
  import { accentOptions } from '../theme-options';
  import { theme } from '../theme.svelte';

  let { compact = false }: { compact?: boolean } = $props();
</script>

<div
  class="accent-picker{compact ? ' is-compact' : ''}"
  role="radiogroup"
  aria-label={t('theme.accentGroupAria')}
>
  {#each accentOptions as option (option.value)}
    <button
      type="button"
      role="radio"
      aria-checked={theme.accent === option.value}
      class="accent-option"
      onclick={() => theme.setAccent(option.value)}
      title={t(option.labelKey)}
    >
      <span class="accent-dot {option.className}"></span>
      {#if !compact}<span>{t(option.labelKey)}</span>{/if}
      <span class="sr-only">{t(option.labelKey)}</span>
    </button>
  {/each}
</div>
