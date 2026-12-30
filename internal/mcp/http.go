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

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// defaultMaxBodyBytes 是单条 JSON-RPC 消息的上限；正文上限由工具另行校验。
const defaultMaxBodyBytes = 4 << 20

// HTTPHandler 在单个端点上提供 MCP Streamable HTTP 传输（官方 go-sdk，无状态）。
// 外层保留传言的原有约束：仅 POST、同源校验、令牌/会话鉴权、协议版本白名单、
// 身份注入 context、响应头 MCP-Protocol-Version 与逐次调用日志。
type HTTPHandler struct {
	server  *Server
	auth    *auth.Service
	logger  *slog.Logger
	maxBody int64
	sdk     http.Handler
}

// NewHTTPHandler 创建 MCP HTTP 处理器。
func NewHTTPHandler(server *Server, authService *auth.Service, logger *slog.Logger) *HTTPHandler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	sdk := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server.sdk },
		&mcp.StreamableHTTPOptions{
			Stateless:                  true,
			JSONResponse:               true,
			MaxRequestBodyBytes:        defaultMaxBodyBytes,
			DisableLocalhostProtection: true, // 反代拓扑；跨站由 Origin 校验与令牌承担
		},
	)
	return &HTTPHandler{server: server, auth: authService, logger: logger, maxBody: defaultMaxBodyBytes, sdk: sdk}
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
	r = r.WithContext(withIdentity(r.Context(), identity))

	// 旧版客户端不发送 Content-Type；仅在显式给出且不是 JSON 时拒绝。
	if raw := strings.TrimSpace(r.Header.Get("Content-Type")); raw != "" {
		mediaType, _, parseErr := mime.ParseMediaType(raw)
		if parseErr != nil || mediaType != "application/json" {
			writeTransportError(w, http.StatusUnsupportedMediaType, codeInvalidRequest, "Content-Type 必须是 application/json")
			return
		}
	} else {
		r.Header.Set("Content-Type", "application/json")
	}
	// 旧版客户端未按 Streamable HTTP 规范带 Accept：缺省时补全，显式带错则交给 SDK 拒绝。
	if strings.TrimSpace(r.Header.Get("Accept")) == "" {
		r.Header.Set("Accept", "application/json, text/event-stream")
	}
	headerVersion := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	if headerVersion != "" && !supportedVersion(headerVersion) {
		writeTransportError(w, http.StatusBadRequest, codeInvalidParams, "不支持的协议版本："+headerVersion)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, h.maxBody))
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
	var probe struct {
		JSONRPC string          `json:"jsonrpc"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		writeTransportError(w, http.StatusBadRequest, codeParseError, "请求体不是合法的 JSON-RPC 消息")
		return
	}
	if probe.Method != "" && !knownMethod(probe.Method) {
		writeTransportError(w, http.StatusOK, codeMethodNotFound, "不支持的方法："+probe.Method)
		return
	}
	// 早期 2026-07-28 客户端可能只在 _meta 里带版本、或只带版本头不带标准头/完整 _meta：
	// 由包装层补齐，SDK 对标准客户端的要求照常生效。
	if headerVersion == "" {
		if metaVersion := bodyProtocolVersion(trimmed); metaVersion != "" {
			headerVersion = metaVersion
			r.Header.Set("MCP-Protocol-Version", metaVersion)
		}
	}
	payload := body
	if headerVersion >= ProtocolLatest {
		payload = normalizeNewProtocolBody(trimmed, headerVersion)
	}
	if headerVersion >= ProtocolLatest {
		if r.Header.Get("Mcp-Method") == "" {
			r.Header.Set("Mcp-Method", probe.Method)
		}
		if r.Header.Get("Mcp-Name") == "" {
			var named struct {
				Name string `json:"name"`
				URI  string `json:"uri"`
			}
			_ = json.Unmarshal(probe.Params, &named)
			name := named.Name
			if probe.Method == "resources/read" {
				name = named.URI
			}
			if name != "" {
				r.Header.Set("Mcp-Name", name)
			}
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(payload))

	// 缓冲 SDK 响应，用于补回 MCP-Protocol-Version 响应头与日志。
	buf := newBufferedResponse()
	h.sdk.ServeHTTP(buf, r)
	status := buf.status
	if status == 0 {
		status = http.StatusOK
	}

	version := headerVersion
	if body := buf.body.Bytes(); len(body) > 0 {
		var envelope struct {
			Result struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"result"`
		}
		if json.Unmarshal(body, &envelope) == nil && envelope.Result.ProtocolVersion != "" {
			version = envelope.Result.ProtocolVersion
		}
	}
	if version == "" {
		version = ProtocolLegacyFallback
	}
	for key, values := range buf.header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	if w.Header().Get("MCP-Protocol-Version") == "" {
		w.Header().Set("MCP-Protocol-Version", version)
	}
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_, _ = w.Write(buf.body.Bytes())
	h.logCall(identity, probe.Method, status, start)
}

// bodyProtocolVersion 从 params._meta 里取新协议版本号。
func bodyProtocolVersion(body []byte) string {
	var probe struct {
		Params struct {
			Meta map[string]any `json:"_meta"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &probe) != nil {
		return ""
	}
	version, _ := probe.Params.Meta["io.modelcontextprotocol/protocolVersion"].(string)
	return version
}

// normalizeNewProtocolBody 给 2026-07-28 请求补齐 SDK 要求的 _meta 三元组。
func normalizeNewProtocolBody(body []byte, version string) []byte {
	var doc map[string]json.RawMessage
	if json.Unmarshal(body, &doc) != nil || doc == nil {
		return body
	}
	params := map[string]any{}
	if raw, ok := doc["params"]; ok && len(raw) > 0 {
		_ = json.Unmarshal(raw, &params)
	}
	meta, _ := params["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	if _, ok := meta["io.modelcontextprotocol/protocolVersion"]; !ok {
		meta["io.modelcontextprotocol/protocolVersion"] = version
	}
	if _, ok := meta["io.modelcontextprotocol/clientInfo"]; !ok {
		meta["io.modelcontextprotocol/clientInfo"] = map[string]any{"name": "legacy-client", "version": "0"}
	}
	if _, ok := meta["io.modelcontextprotocol/clientCapabilities"]; !ok {
		meta["io.modelcontextprotocol/clientCapabilities"] = map[string]any{}
	}
	params["_meta"] = meta
	encoded, err := json.Marshal(params)
	if err != nil {
		return body
	}
	doc["params"] = encoded
	out, err := json.Marshal(doc)
	if err != nil {
		return body
	}
	return out
}

// knownMethod 列出传言暴露的 MCP 方法；未知方法回 JSON-RPC -32601（旧版行为）。
func knownMethod(method string) bool {
	switch method {
	case "initialize", "server/discover", "ping", "tools/list", "tools/call",
		"resources/list", "resources/templates/list", "resources/read",
		"prompts/list", "logging/setLevel", "subscriptions/listen":
		return true
	}
	return strings.HasPrefix(method, "notifications/")
}

// bufferedResponse 捕获 SDK 响应头、状态码与响应体，便于统一补响应头与打日志。
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newBufferedResponse() *bufferedResponse {
	return &bufferedResponse{header: make(http.Header)}
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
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
