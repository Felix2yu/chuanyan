// Package ingress 实现 Apprise ntfy/ntfys 地址对应的投递入口。
// 这里只接受 Apprise 实际发出的请求形状，不实现官方 ntfy 服务的协议面。
package ingress

import (
	"encoding/json"
	"net/http"
)

// publishError 携带 HTTP 状态与面向调用方的错误信息。
type publishError struct {
	status  int
	message string
}

func (e *publishError) Error() string {
	return e.message
}

func newPublishError(status int, message string) *publishError {
	return &publishError{status: status, message: message}
}

// writeError 输出简单 JSON 错误；Apprise 只依赖 HTTP 状态码，不解析特定错误字段。
func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
