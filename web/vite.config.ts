import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { VitePWA } from 'vite-plugin-pwa';

const apiTarget = process.env.VITE_API_TARGET || 'http://127.0.0.1:8090';

export default defineConfig({
  plugins: [
    react(),
    VitePWA({
      // manifest 由 public/manifest.webmanifest 静态提供（head 里显式挂 link），
      // 这里只负责生成 Service Worker 与注册脚本。
      manifest: false,
      registerType: 'autoUpdate',
      workbox: {
        // glob 已覆盖 public/ 下的图标、manifest 与 index.html，无需再 includeAssets（会重复预缓存）
        globPatterns: ['**/*.{js,css,html,ico,png,svg,webmanifest,woff2}'],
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
  },
  build: {
    outDir: '../internal/static/dist',
    emptyOutDir: true
  }
});
