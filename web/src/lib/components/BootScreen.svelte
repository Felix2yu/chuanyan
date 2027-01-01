<script lang="ts">
  import { t } from '../i18n.svelte';
  import SignalMark from './SignalMark.svelte';
</script>

<div class="boot-screen" role="status" aria-live="polite">
  <SignalMark className="signal-mark--lg" />
  <p class="boot-brand">{t('app.name')}</p>
  <p class="mono boot-hint">{t('feedback.boot')}</p>
</div>
