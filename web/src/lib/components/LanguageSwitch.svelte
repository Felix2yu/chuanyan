<script lang="ts">
  import { i18n, t } from '../i18n.svelte';
  import type { Lang } from '../../i18n/messages';

  let { compact = false }: { compact?: boolean } = $props();

  const options: Array<{ value: Lang; label: string }> = [
    { value: 'zh', label: '中文' },
    { value: 'en', label: 'EN' }
  ];
</script>

<!-- 语言选择：界面只显示一种语言，切换后立即生效。 -->
<div
  class="language-switch{compact ? ' is-compact' : ''}"
  role="group"
  aria-label={t('language.aria')}
>
  {#each options as option (option.value)}
    <button
      type="button"
      class="language-option"
      aria-pressed={i18n.lang === option.value}
      title={option.value === 'zh' ? t('language.zh') : t('language.en')}
      onclick={() => i18n.setLang(option.value)}
    >
      {option.label}
    </button>
  {/each}
</div>
