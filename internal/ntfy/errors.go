// Package ntfy 实现 ntfy 兼容的发布面：header/query/JSON 解析、短别名与错误形状。
package ntfy

import (
	"encoding/json"
	"net/http"
)

// 与 ntfy 接近的错误码，便于现有客户端按 code 处理。
const (
	codeUnauthorized            = 40101
	codeForbidden               = 40301
	codeNotFound                = 40401
	codeInvalidRequest          = 40000
	codeEmailUnsupported        = 40001
	codeDelayUnsupported        = 40004
	codePriorityInvalid         = 40007
	codeTopicInvalid            = 40009
	codeMessageNotUTF8          = 40011
	codeAttachmentURLInvalid    = 40013
	codeAttachmentsUnsupported  = 40014
	codeMessageJSONInvalid      = 40017
	codeActionsInvalid          = 40018
	codeIconInvalid             = 40021
	codeCallUnsupported         = 40032
	codeSequenceIDInvalid       = 40049
	codeTitleTooLong            = 40057
	codeTagsTooLong             = 40058
	codeMessageTooLarge         = 41301
	codeAttachmentTooLarge      = 41302
	codeAttachmentQuotaExceeded = 41303
	codeInternalError           = 50001
)

// publishError 是协议层错误，携带 ntfy 形状所需的 HTTP 状态与错误码。
type publishError struct {
	status  int
	code    int
	message string
}

func (e *publishError) Error() string {
	return e.message
}

func newPublishError(status, code int, message string) *publishError {
	return &publishError{status: status, code: code, message: message}
}

// writeNtfyError 输出 ntfy 形状的错误：{"code":40009,"error":"..."}。
func writeNtfyError(w http.ResponseWriter, status, code int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "error": message})
}
