<script lang="ts">
  import { t } from '../i18n.svelte';
  import { modeOptions } from '../theme-options';
  import { theme, type ThemeMode } from '../theme.svelte';
  import Icon from './Icon.svelte';

  const current = $derived(
    modeOptions.find((option) => option.value === theme.mode) ?? modeOptions[0]
  );
  const nextMode = $derived<ThemeMode>(
    theme.mode === 'system' ? 'light' : theme.mode === 'light' ? 'dark' : 'system'
  );
  const next = $derived(modeOptions.find((option) => option.value === nextMode) ?? modeOptions[0]);
</script>

<button
  type="button"
  class="icon-button theme-quick"
  onclick={() => theme.setMode(nextMode)}
  aria-label={t('theme.quickAria', { current: t(current.labelKey), next: t(next.labelKey) })}
  title={t('theme.quickTitle', { current: t(current.labelKey), next: t(next.labelKey) })}
>
  <Icon name={current.icon} size={18} />
</button>
