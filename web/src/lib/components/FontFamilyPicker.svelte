<script lang="ts">
  import { t } from '../i18n.svelte';
  import { fontFamilyOptions } from '../theme-options';
  import { theme } from '../theme.svelte';
</script>

<div class="type-switch" role="group" aria-label={t('theme.fontFamilyGroupAria')}>
  {#each fontFamilyOptions as option (option.value)}
    <button
      type="button"
      class="type-option"
      aria-pressed={theme.fontFamily === option.value}
      onclick={() => theme.setFontFamily(option.value)}
      title={t(option.labelKey)}
    >
      <span class="type-sample {option.sampleClass}">Ag</span>
      <span>{t(option.labelKey)}</span>
    </button>
  {/each}
</div>
