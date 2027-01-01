<script lang="ts">
  // 根路径等价于原 App.tsx 的 index 路由：登录后重定向到收件箱。
  import { goto } from '$app/navigation';
  import { resolve } from '$app/paths';
  import { auth } from '../lib/auth.svelte';

  $effect(() => {
    if (auth.status === 'authenticated') {
      void goto(resolve('/inbox'), { replace: true });
    }
  });
</script>
