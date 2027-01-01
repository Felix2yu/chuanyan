<script lang="ts">
  import { portal } from '../portal';
  import type { ToastItem } from '../toast.svelte';
  import Icon from './Icon.svelte';

  let { toast }: { toast: ToastItem | null } = $props();
</script>

{#if toast}
  <div class="toast-viewport" role="status" aria-live="polite" {@attach portal}>
    {#key toast.id}
      <div class="toast toast-{toast.tone}">
        <span class="toast-icon">
          {#if toast.tone === 'success'}
            <Icon name="Check" size={16} />
          {:else}
            <Icon name="Shield" size={16} />
          {/if}
        </span>
        <span>{toast.message}</span>
      </div>
    {/key}
  </div>
{/if}
