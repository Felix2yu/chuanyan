<script lang="ts">
  import { t } from '../i18n.svelte';
  import { modeOptions } from '../theme-options';
  import { theme } from '../theme.svelte';
  import AccentPicker from './AccentPicker.svelte';
  import FontFamilyPicker from './FontFamilyPicker.svelte';
  import FontSizePicker from './FontSizePicker.svelte';
  import ThemeModeSwitch from './ThemeModeSwitch.svelte';

  let { compact = false, showHeading = true }: { compact?: boolean; showHeading?: boolean } =
    $props();

  const current = $derived(
    modeOptions.find((option) => option.value === theme.mode) ?? modeOptions[0]
  );
</script>

<section class="appearance-panel{compact ? ' is-compact' : ''}" aria-label={t('theme.appearance')}>
  {#if !compact && showHeading}
    <div class="appearance-head">
      <span class="mono eyebrow">{t('theme.appearance')}</span>
      <span class="appearance-current">
        {t(current.labelKey)}{theme.mode === 'system'
          ? ` · ${theme.resolved === 'dark' ? t('theme.resolved.dark') : t('theme.resolved.light')}`
          : ''}
      </span>
    </div>
  {/if}
  <ThemeModeSwitch {compact} />
  <div class="appearance-types">
    <div class="appearance-type-row">
      <span class="mono appearance-type-label">{t('theme.fontSize')}</span>
      <FontSizePicker />
    </div>
    <div class="appearance-type-row">
      <span class="mono appearance-type-label">{t('theme.fontFamily')}</span>
      <FontFamilyPicker />
    </div>
  </div>
  <AccentPicker {compact} />
</section>
