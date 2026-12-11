// 临时 TLS 终止代理：让 Apprise 的 ntfys:// 指向本地明文测试实例。
// 仅用于互操作验证，不作为产品组件。
package main

import (
	"flag"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:18443", "监听地址")
	target := flag.String("target", "", "上游实例地址，例如 http://127.0.0.1:18080")
	cert := flag.String("cert", "", "服务端证书")
	key := flag.String("key", "", "服务端私钥")
	flag.Parse()

	if *target == "" || *cert == "" || *key == "" {
		log.Fatal("必须提供 -target、-cert 与 -key")
	}
	targetURL, err := url.Parse(*target)
	if err != nil {
		log.Fatalf("解析上游地址失败: %v", err)
	}
	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, proxyErr error) {
		log.Printf("代理请求失败: %v", proxyErr)
		w.WriteHeader(http.StatusBadGateway)
	}
	server := &http.Server{
		Addr: *listen,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 让传言按 https 生成附件绝对地址。
			r.Header.Set("X-Forwarded-Proto", "https")
			proxy.ServeHTTP(w, r)
		}),
	}
	log.Printf("TLS 代理已启动 %s -> %s", *listen, *target)
	log.Fatal(server.ListenAndServeTLS(*cert, *key))
}
