<script lang="ts">
  import { t } from '../i18n.svelte';
  import { fontSizeOptions } from '../theme-options';
  import { theme } from '../theme.svelte';
</script>

<div class="type-switch" role="group" aria-label={t('theme.fontSizeGroupAria')}>
  {#each fontSizeOptions as option (option.value)}
    <button
      type="button"
      class="type-option"
      aria-pressed={theme.fontSize === option.value}
      onclick={() => theme.setFontSize(option.value)}
      title={t(option.labelKey)}
    >
      <span class="type-sample {option.sampleClass}">Aa</span>
      <span>{t(option.labelKey)}</span>
    </button>
  {/each}
</div>
