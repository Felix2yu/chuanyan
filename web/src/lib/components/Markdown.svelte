<script lang="ts">
  import { renderMarkdown } from '../markdown';

  let { text }: { text: string } = $props();

  const html = $derived(renderMarkdown(text));
</script>

<!-- 本组件所有 {@html} 出口均已过 DOMPurify 净化（见 ../markdown.ts） -->
<!-- eslint-disable-next-line svelte/no-at-html-tags -->
<div class="markdown">{@html html}</div>
