<script lang="ts">
  let {
    kicker,
    title,
    description = undefined,
    actions = undefined
  }: {
    kicker: string;
    title: string;
    description?: string;
    actions?: import('svelte').Snippet;
  } = $props();
</script>

<header class="page-header">
  <div class="page-heading">
    <span class="mono eyebrow">{kicker}</span>
    <h1>{title}</h1>
    {#if description}<p>{description}</p>{/if}
  </div>
  {#if actions}
    <div class="page-actions">{@render actions()}</div>
  {/if}
</header>
