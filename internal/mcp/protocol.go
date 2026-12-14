// Package mcp 把传言的消息与主题能力以模型上下文协议（MCP）暴露给 AI 客户端。
// 协议层只依赖标准库：JSON-RPC 2.0 消息、MCP 生命周期、工具与资源。
package mcp

import (
	"encoding/json"
	"strings"
)

const (
	// ProtocolLatest 是当前实现支持的最新协议修订。
	ProtocolLatest = "2026-07-28"
	// ProtocolLegacyFallback 是 initialize 协商到未知版本时的回退版本。
	// 2025-11-25 是引入无会话 Streamable HTTP 后部署最广的修订。
	ProtocolLegacyFallback = "2025-11-25"
)

// SupportedProtocolVersions 按新到旧列出支持的协议版本，供 server/discover 与版本协商使用。
var SupportedProtocolVersions = []string{
	"2026-07-28",
	"2025-11-25",
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

// JSON-RPC 2.0 标准错误码，另加 MCP 的资源不存在码。
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
	codeResourceAbsent = -32002
)

// Request 是一条客户端 JSON-RPC 请求或通知；ID 缺失或为 null 即通知。
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// IsNotification 判断消息是否不需要响应。
func (r Request) IsNotification() bool {
	trimmed := strings.TrimSpace(string(r.ID))
	return trimmed == "" || trimmed == "null"
}

// Response 是一条 JSON-RPC 响应；result 与 error 互斥。
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  map[string]any  `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError 是 JSON-RPC 错误对象。
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Error 让 RPCError 满足 error 接口，便于测试断言。
func (e *RPCError) Error() string { return e.Message }

// newResponse 构造成功响应。
func newResponse(id json.RawMessage, result map[string]any) *Response {
	if result == nil {
		result = map[string]any{}
	}
	result["resultType"] = "complete"
	return &Response{JSONRPC: "2.0", ID: id, Result: result}
}

// newErrorResponse 构造错误响应。
func newErrorResponse(id json.RawMessage, code int, message string) *Response {
	return &Response{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &RPCError{Code: code, Message: message},
	}
}
