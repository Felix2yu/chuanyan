<script lang="ts">
  import { t } from '../i18n.svelte';
  import { modeOptions } from '../theme-options';
  import { theme } from '../theme.svelte';
  import Icon from './Icon.svelte';

  let { compact = false }: { compact?: boolean } = $props();
</script>

<div
  class="mode-switch{compact ? ' is-compact' : ''}"
  role="group"
  aria-label={t('theme.modeGroupAria')}
>
  {#each modeOptions as option (option.value)}
    <button
      type="button"
      class="mode-option"
      aria-pressed={theme.mode === option.value}
      onclick={() => theme.setMode(option.value)}
      title={t(option.labelKey)}
    >
      <Icon name={option.icon} size={compact ? 15 : 17} />
      <span>{t(compact ? option.shortKey : option.labelKey)}</span>
    </button>
  {/each}
</div>
