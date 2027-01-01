<script lang="ts">
  let { width = '100%' }: { width?: string } = $props();
</script>

<span class="skeleton" style="width: {width}" aria-hidden="true"></span>
