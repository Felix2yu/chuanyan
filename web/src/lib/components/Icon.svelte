<script lang="ts">
  // 统一图标外壳：路径数据在 src/lib/icons.ts（原样迁自 Icons.tsx）。
  import { iconPaths, type IconName } from '../icons';

  let {
    name,
    size = 20,
    class: className = '',
    strokeWidth = 1.7
  }: {
    name: IconName;
    size?: number;
    class?: string;
    strokeWidth?: number;
  } = $props();
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width={strokeWidth}
  stroke-linecap="round"
  stroke-linejoin="round"
  aria-hidden="true"
  class={className}
>
  <!-- 路径数据是本仓静态可信内容（非用户输入），{@html} 直接注入 -->
  <!-- eslint-disable-next-line svelte/no-at-html-tags -->
  {@html iconPaths[name]}
</svg>
