package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/auth"
)

// defaultMaxBodyBytes 是单条 JSON-RPC 消息的上限；正文上限由工具另行校验。
const defaultMaxBodyBytes = 4 << 20

// HTTPHandler 在单个端点上提供 MCP Streamable HTTP 传输。
// 本实现不分配会话（协议允许），因此不依赖 Mcp-Session-Id，可安全地置于反向代理之后。
type HTTPHandler struct {
	server  *Server
	auth    *auth.Service
	logger  *slog.Logger
	maxBody int64
}

// NewHTTPHandler 创建 MCP HTTP 处理器。
func NewHTTPHandler(server *Server, authService *auth.Service, logger *slog.Logger) *HTTPHandler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &HTTPHandler{server: server, auth: authService, logger: logger, maxBody: defaultMaxBodyBytes}
}

// ServeHTTP 处理单条 JSON-RPC 消息：请求回 200 JSON，通知回 202。
func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeTransportError(w, http.StatusMethodNotAllowed, codeInvalidRequest, "MCP 端点只接受 POST")
		return
	}
	// DNS 重绑定防护：浏览器带来的跨站 Origin 一律拒绝；非浏览器客户端通常不带 Origin。
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !auth.SameOrigin(r) {
		writeTransportError(w, http.StatusForbidden, codeInvalidRequest, "拒绝跨站来源")
		return
	}
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="chuanyan"`)
		writeTransportError(w, http.StatusUnauthorized, codeInvalidRequest, "需要有效的令牌或登录会话")
		return
	}
	// 旧版客户端不发送 Content-Type；仅在显式给出且不是 JSON 时拒绝。
	if raw := strings.TrimSpace(r.Header.Get("Content-Type")); raw != "" {
		mediaType, _, parseErr := mime.ParseMediaType(raw)
		if parseErr != nil || mediaType != "application/json" {
			writeTransportError(w, http.StatusUnsupportedMediaType, codeInvalidRequest, "Content-Type 必须是 application/json")
			return
		}
	}
	headerVersion := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	if headerVersion != "" && !supportedVersion(headerVersion) {
		writeTransportError(w, http.StatusBadRequest, codeInvalidParams, "不支持的协议版本："+headerVersion)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, h.maxBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var limitErr *http.MaxBytesError
		if errors.As(err, &limitErr) {
			writeTransportError(w, http.StatusRequestEntityTooLarge, codeInvalidRequest, "请求体过大")
			return
		}
		writeTransportError(w, http.StatusBadRequest, codeParseError, "读取请求体失败")
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeTransportError(w, http.StatusBadRequest, codeParseError, "请求体为空")
		return
	}
	if trimmed[0] == '[' {
		writeTransportError(w, http.StatusBadRequest, codeInvalidRequest, "不支持批量消息，请逐条发送")
		return
	}
	var request Request
	if err := json.Unmarshal(trimmed, &request); err != nil {
		writeTransportError(w, http.StatusBadRequest, codeParseError, "请求体不是合法的 JSON-RPC 消息")
		return
	}

	version := headerVersion
	if version == "" {
		version = ProtocolLegacyFallback
	}
	if request.IsNotification() {
		// 通知没有响应体；仍在服务端完成状态无关的处理（当前均为无副作用通知）。
		h.server.Handle(r.Context(), identity, request)
		w.Header().Set("MCP-Protocol-Version", version)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusAccepted)
		h.logCall(identity, request.Method, http.StatusAccepted, start)
		return
	}
	response := h.server.Handle(r.Context(), identity, request)
	if response == nil {
		w.Header().Set("MCP-Protocol-Version", version)
		w.WriteHeader(http.StatusAccepted)
		h.logCall(identity, request.Method, http.StatusAccepted, start)
		return
	}
	if negotiated, ok := response.Result["protocolVersion"].(string); ok && negotiated != "" {
		version = negotiated
	}
	payload, err := json.Marshal(response)
	if err != nil {
		h.logger.Error("序列化 MCP 响应失败", "err", err)
		writeTransportError(w, http.StatusInternalServerError, codeInternalError, "序列化响应失败")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("MCP-Protocol-Version", version)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
	h.logCall(identity, request.Method, http.StatusOK, start)
}

// logCall 记录一次 MCP 调用，便于按令牌回溯。
func (h *HTTPHandler) logCall(identity *auth.Identity, method string, status int, start time.Time) {
	name := ""
	if identity != nil {
		name = identity.Name
	}
	h.logger.Info("mcp 调用",
		"method", method,
		"token", name,
		"status", status,
		"duration_ms", time.Since(start).Milliseconds(),
	)
}

// writeTransportError 以 JSON-RPC 错误体返回传输层失败。
func writeTransportError(w http.ResponseWriter, status, code int, message string) {
	payload, err := json.Marshal(&Response{
		JSONRPC: "2.0",
		ID:      json.RawMessage("null"),
		Error:   &RPCError{Code: code, Message: message},
	})
	if err != nil {
		http.Error(w, message, status)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}
