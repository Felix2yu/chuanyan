import js from '@eslint/js';
import prettier from 'eslint-config-prettier';
import svelte from 'eslint-plugin-svelte';
import { defineConfig } from 'eslint/config';
import globals from 'globals';
import ts from 'typescript-eslint';

export default defineConfig(
  // 构建产物与依赖不参与检查：dist/ 是 adapter-static 的真实输出目录，漏掉它会把压缩产物
  // 当源码扫出上千条假错误。本仓产物目录实际在 ../internal/static/dist（vite 配置），
  // 但 web/dist 仍按统一约定忽略，避免本地临时产物污染 lint。
  { ignores: ['dist/', 'node_modules/', '.svelte-kit/', '.svelte-check/'] },
  js.configs.recommended,
  ts.configs.recommended,
  svelte.configs.recommended,
  prettier,
  svelte.configs.prettier,
  {
    languageOptions: { globals: { ...globals.browser, ...globals.node } },
    rules: {
      // 类型由 svelte-check 负责，no-undef 在 TS 项目里会误报全局类型
      'no-undef': 'off',
      // 存量放宽：any 在既有代码里成片存在，一次性改造等于重写前端。
      // 降为 warn 保留可见性，新代码不应再引入。
      '@typescript-eslint/no-explicit-any': 'warn',
      'svelte/prefer-svelte-reactivity': 'warn',
      // 该规则要求 $derived.writable，但本仓 svelte 5.64 的编译器尚无此 rune
      // （用则报 rune_invalid_name）；URL 同步保持 $state + $effect 写法。
      'svelte/prefer-writable-derived': 'off',
      // 存量写法：catch 分支回写初始值（api/messages.ts），eslint 10 的 js recommended
      // 才把它列为 error；框架无关的 api 层不动，按 diarum 先例整体关闭。
      'no-useless-assignment': 'off',
      // `_` 是「有意丢弃」的约定写法（忽略的回调参数）
      '@typescript-eslint/no-unused-vars': [
        'error',
        { argsIgnorePattern: '^_', varsIgnorePattern: '^_', caughtErrors: 'none' }
      ]
    }
  },
  {
    files: ['**/*.svelte', '**/*.svelte.ts', '**/*.svelte.js'],
    languageOptions: {
      parserOptions: {
        extraFileExtensions: ['.svelte'],
        parser: ts.parser
      }
    }
  }
);
