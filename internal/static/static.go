// Package static 提供嵌入的前端构建产物与 SPA 回退。
package static

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var embedded embed.FS

const devFallbackHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>传言</title>
  <style>
    :root { color-scheme: light dark; }
    body { margin: 0; min-height: 100vh; display: grid; place-items: center; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: Canvas; color: CanvasText; }
    main { max-width: 32rem; padding: 2rem; text-align: center; }
    h1 { font-size: 1.75rem; margin: 0 0 0.75rem; }
    p { line-height: 1.7; margin: 0.5rem 0; opacity: 0.8; }
    code { font-size: 0.9em; padding: 0.15rem 0.35rem; border-radius: 0.3rem; background: color-mix(in srgb, CanvasText 10%, transparent); }
  </style>
</head>
<body>
  <main>
    <h1>传言</h1>
    <p>后端已启动，但前端尚未构建。</p>
    <p>开发时在 <code>web/</code> 下运行 <code>pnpm dev</code>，或执行 <code>make web</code> 后重新启动。</p>
  </main>
</body>
</html>
`

// Handler 返回静态资源处理器；未嵌入 index.html 时回退到开发提示页。
func Handler() http.Handler {
	files, err := fs.Sub(embedded, "dist")
	if err != nil {
		return http.HandlerFunc(serveDevFallback)
	}
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return http.HandlerFunc(serveDevFallback)
	}
	fileServer := http.FileServer(http.FS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" || name == "." {
			serveIndex(w, index)
			return
		}
		if info, err := fs.Stat(files, name); err == nil && !info.IsDir() {
			switch {
			case name == "index.html":
				w.Header().Set("Cache-Control", "no-store")
			case name == "sw.js" || name == "registerSW.js":
				// SW 与其注册脚本必须每次回源校验，不能进长期缓存
				w.Header().Set("Cache-Control", "no-cache")
			case name == "manifest.webmanifest":
				// Go 内置 MIME 表不认 .webmanifest，不显式声明会被嗅探成普通文本
				w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
			case strings.HasPrefix(name, "assets/"):
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// 非静态文件路径交给 SPA 路由。
		serveIndex(w, index)
	})
}

func serveIndex(w http.ResponseWriter, index []byte) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write(index)
}

func serveDevFallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(devFallbackHTML))
}
