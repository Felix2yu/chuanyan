import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  base: "./",
  plugins: [react()],
  build: {
    // 产物落 web/dist，由 scripts/build.sh（或 CI 的 frontend-stage-command）
    // 搬到 internal/web/dist 供 go:embed。不要直接写 embed 位：
    // emptyOutDir 会连 tracked 的 .gitkeep 一起删，空目录随即让 go build 失败。
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    port: 5173,
    proxy: {
      "/api": "http://127.0.0.1:8787",
      "/v1": "http://127.0.0.1:8787",
      "/file": "http://127.0.0.1:8787",
    },
  },
});
