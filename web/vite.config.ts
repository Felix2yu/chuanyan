import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import { VitePWA } from 'vite-plugin-pwa';
import { defineConfig } from 'vite';

const apiTarget = process.env.VITE_API_TARGET || 'http://127.0.0.1:8090';

// SvelteKit adapter-static 在 vite 构建收尾阶段才写出 index.html，
// VitePWA 生成 precache 清单时 .svelte-kit/output/client 里还没有它；
// 若不显式补进清单，SW 顶层的 createHandlerBoundToURL('index.html') 会抛
// non-precached-url，导致整个 SW 安装失败、离线完全不可用。
const BUILD_REVISION = Date.now().toString();

export default defineConfig({
  plugins: [
    // SvelteKit 3 起配置统一切入 sveltekit() 插件（svelte.config.js 已移除）
    sveltekit({
      preprocess: vitePreprocess(),
      compilerOptions: {
        // 全局强制 Svelte 5 runes 模式，锁定迁移成果，防止误写遗留语法而不报错
        runes: true
      },
      // 纯 SPA：静态产物由 Go `//go:embed all:dist` 同源托管（internal/static/dist）。
      adapter: adapter({
        pages: '../internal/static/dist',
        assets: '../internal/static/dist',
        fallback: 'index.html',
        precompress: false,
        strict: false
      })
    }),
    ...VitePWA({
      // manifest 由 static/manifest.webmanifest 静态提供（head 里显式挂 link），
      // 这里只负责生成 Service Worker 与注册脚本。
      manifest: false,
      registerType: 'autoUpdate',
      // sw.js 必须落进 kit 的 client 产物目录，才能被 adapter-static 一并复制进 dist/
      outDir: '.svelte-kit/output/client',
      workbox: {
        // kit 3 下 @vite-pwa/sveltekit 不再生成 sw（其 closeBundle 挂在已消失的 SSR 构建阶段），
        // 改由 vite-plugin-pwa 直连：globDirectory 直接指向 client 产物目录
        globDirectory: '.svelte-kit/output/client',
        // glob 覆盖 client 产物与 static/ 下的图标、manifest，无需再 includeAssets（会重复预缓存）
        globPatterns: ['**/*.{js,css,html,ico,png,svg,webmanifest,woff2}'],
        // adapter-static 产出的根入口 HTML 不在 client 目录中，必须显式补入预缓存，
        // 否则离线导航（与 SW 初始化）都会失败。
        additionalManifestEntries: [{ url: '/index.html', revision: BUILD_REVISION }],
        navigateFallback: '/index.html',
        // /api、附件与健康检查走自己的路由，不得被导航回落吞掉
        navigateFallbackDenylist: [/^\/api\//, /^\/file\//, /^\/healthz$/],
        cleanupOutdatedCaches: true,
        clientsClaim: true,
        skipWaiting: true,
        runtimeCaching: [
          {
            // 管理端 GET 数据：离线时回退到上次缓存（5s 内拿不到网络就退回缓存）
            urlPattern: ({ url, request }) =>
              url.pathname.startsWith('/api/v1/') &&
              request.method === 'GET' &&
              url.pathname !== '/api/v1/events',
            handler: 'NetworkFirst',
            options: {
              cacheName: 'chuanyan-api',
              networkTimeoutSeconds: 5,
              expiration: { maxEntries: 200, maxAgeSeconds: 60 * 60 * 24 * 7 },
              cacheableResponse: { statuses: [200] }
            }
          },
          {
            // 消息附件：看到过就能离线再读
            urlPattern: ({ url }) => url.pathname.startsWith('/file/'),
            handler: 'CacheFirst',
            options: {
              cacheName: 'chuanyan-files',
              expiration: { maxEntries: 100, maxAgeSeconds: 60 * 60 * 24 * 30 },
              cacheableResponse: { statuses: [200] }
            }
          }
        ]
      },
      devOptions: { enabled: false }
    })
  ],
  server: {
    proxy: {
      '/api': apiTarget,
      '/healthz': apiTarget,
      '/file': apiTarget
    }
  }
});
