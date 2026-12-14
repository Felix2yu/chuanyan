package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/buildinfo"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// Server 实现 MCP 服务端语义；传输层（HTTP、stdio 桥接）只管收发 JSON-RPC。
type Server struct {
	store           *store.Store
	messages        *message.Service
	retention       int64
	maxMessageBytes int64
	logger          *slog.Logger
	version         string
	tools           map[string]*tool
	toolOrder       []string
	now             func() time.Time
}

// Option 定制 MCP 服务端可选依赖。
type Option func(*Server)

// WithLogger 注入日志器。
func WithLogger(logger *slog.Logger) Option {
	return func(s *Server) {
		if logger != nil {
			s.logger = logger
		}
	}
}

// WithMaxMessageBytes 设置单条正文上限，与投递入口保持一致。
func WithMaxMessageBytes(limit int64) Option {
	return func(s *Server) {
		if limit > 0 {
			s.maxMessageBytes = limit
		}
	}
}

// WithVersion 覆盖 serverInfo 中的版本串，测试用。
func WithVersion(version string) Option {
	return func(s *Server) {
		if version != "" {
			s.version = version
		}
	}
}

// New 创建 MCP 服务端；retentionSeconds 为全局保留回退值。
func New(st *store.Store, messages *message.Service, retentionSeconds int64, options ...Option) *Server {
	server := &Server{
		store:           st,
		messages:        messages,
		retention:       retentionSeconds,
		maxMessageBytes: 256 * 1024,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		version:         buildinfo.String(),
		now:             time.Now,
	}
	for _, option := range options {
		option(server)
	}
	server.registerTools()
	return server
}

// instructions 是返回给客户端的用法提示，帮助模型选择正确的工具。
const instructions = "传言是个人通知中枢：publish_message 把消息投递到主题，list_messages 读取收件箱，" +
	"set_message_read / set_message_archived 维护已读与归档状态。令牌权限与主题范围决定可见数据：" +
	"publish 仅能发送，subscribe 才能读取与管理收件箱。"

// capabilities 声明服务端支持的能力。
func capabilities() map[string]any {
	return map[string]any{
		"tools":     map[string]any{"listChanged": false},
		"resources": map[string]any{"subscribe": false, "listChanged": false},
	}
}

// serverInfo 是自报的服务端标识。
func (s *Server) serverInfo() map[string]any {
	return map[string]any{"name": "chuanyan", "title": "传言", "version": s.version}
}

// Handle 处理一条 JSON-RPC 消息；通知或客户端响应返回 nil，无需回写。
func (s *Server) Handle(ctx context.Context, identity *auth.Identity, request Request) *Response {
	if request.Method == "" {
		// 服务端不接收客户端发来的响应，直接丢弃。
		return nil
	}
	if strings.HasPrefix(request.Method, "notifications/") {
		// initialized、cancelled 等通知无需结果；未声明的通知也按协议忽略。
		return nil
	}
	if request.JSONRPC != "" && request.JSONRPC != "2.0" {
		return newErrorResponse(request.ID, codeInvalidRequest, "仅支持 JSON-RPC 2.0")
	}
	if identity == nil {
		return newErrorResponse(request.ID, codeInvalidRequest, "缺少调用者身份")
	}

	switch request.Method {
	case "initialize":
		result, err := s.initialize(request.Params)
		if err != nil {
			return newErrorResponse(request.ID, codeInvalidParams, err.Error())
		}
		return newResponse(request.ID, result)
	case "server/discover":
		return newResponse(request.ID, map[string]any{
			"supportedVersions": SupportedProtocolVersions,
			"capabilities":      capabilities(),
			"instructions":      instructions,
			"ttlMs":             3600000,
			"cacheScope":        "public",
			"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": s.serverInfo()},
		})
	case "ping":
		return newResponse(request.ID, map[string]any{})
	case "tools/list":
		return newResponse(request.ID, map[string]any{"tools": s.toolList()})
	case "tools/call":
		return s.handleToolCall(ctx, identity, request)
	case "resources/list":
		return newResponse(request.ID, map[string]any{"resources": s.resourceList()})
	case "resources/templates/list":
		return newResponse(request.ID, map[string]any{"resourceTemplates": []any{}})
	case "resources/read":
		return s.handleResourceRead(ctx, identity, request)
	case "prompts/list":
		// 未声明 prompts 能力，但对探测型客户端返回空列表比报错更友好。
		return newResponse(request.ID, map[string]any{"prompts": []any{}})
	case "logging/setLevel":
		return newResponse(request.ID, map[string]any{})
	default:
		return newErrorResponse(request.ID, codeMethodNotFound, "不支持的方法："+request.Method)
	}
}

// initializeParams 是旧版握手参数；新修订改由每条请求的 _meta 携带版本。
type initializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
}

// initialize 完成版本协商：支持则原样回显，否则回退到部署最广的修订。
func (s *Server) initialize(params json.RawMessage) (map[string]any, error) {
	var request initializeParams
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &request); err != nil {
			return nil, errors.New("initialize 参数不是合法 JSON 对象")
		}
	}
	version := ProtocolLegacyFallback
	if request.ProtocolVersion != "" && supportedVersion(request.ProtocolVersion) {
		version = request.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    capabilities(),
		"serverInfo":      s.serverInfo(),
		"instructions":    instructions,
	}, nil
}

// supportedVersion 判断客户端请求的版本是否在支持列表内。
func supportedVersion(version string) bool {
	for _, candidate := range SupportedProtocolVersions {
		if candidate == version {
			return true
		}
	}
	return false
}

// handleToolCall 解析 tools/call 并执行对应工具；业务失败以 isError 结果返回。
func (s *Server) handleToolCall(ctx context.Context, identity *auth.Identity, request Request) *Response {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := decodeJSONParams(request.Params, &params); err != nil {
		return newErrorResponse(request.ID, codeInvalidParams, err.Error())
	}
	if strings.TrimSpace(params.Name) == "" {
		return newErrorResponse(request.ID, codeInvalidParams, "缺少工具名称")
	}
	return newResponse(request.ID, s.callTool(ctx, identity, params.Name, params.Arguments))
}

// callTool 执行工具并把结果包装成 MCP 内容块。
func (s *Server) callTool(ctx context.Context, identity *auth.Identity, name string, args json.RawMessage) map[string]any {
	tool, ok := s.tools[name]
	if !ok {
		return toolFailure(fmt.Sprintf("未知工具 %q；可用工具：%s", name, strings.Join(s.toolOrder, "、")))
	}
	value, err := tool.handler(ctx, identity, args)
	if err != nil {
		var expected *toolError
		if errors.As(err, &expected) {
			s.logger.Debug("MCP 工具调用被拒绝", "tool", name, "err", err)
		} else {
			s.logger.Error("MCP 工具调用失败", "tool", name, "err", err)
		}
		return toolFailure(err.Error())
	}
	encoded, marshalErr := json.MarshalIndent(value, "", "  ")
	if marshalErr != nil {
		s.logger.Error("序列化工具结果失败", "tool", name, "err", marshalErr)
		return toolFailure("序列化工具结果失败")
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(encoded)}},
		"structuredContent": value,
		"isError":           false,
	}
}

// toolFailure 构造 isError 结果；错误以纯文本返回，便于模型直接阅读。
func toolFailure(message string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": message}},
		"isError": true,
	}
}

// handleResourceRead 读取静态资源；权限与工具保持一致。
func (s *Server) handleResourceRead(ctx context.Context, identity *auth.Identity, request Request) *Response {
	var params struct {
		URI string `json:"uri"`
	}
	if err := decodeJSONParams(request.Params, &params); err != nil {
		return newErrorResponse(request.ID, codeInvalidParams, err.Error())
	}
	resource, err := s.readResource(ctx, identity, strings.TrimSpace(params.URI))
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) {
			return &Response{JSONRPC: "2.0", ID: request.ID, Error: rpcErr}
		}
		var expected *toolError
		if errors.As(err, &expected) {
			return newErrorResponse(request.ID, codeInvalidParams, err.Error())
		}
		s.logger.Error("读取 MCP 资源失败", "uri", params.URI, "err", err)
		return newErrorResponse(request.ID, codeInternalError, "读取资源失败")
	}
	return newResponse(request.ID, map[string]any{"contents": []any{resource}})
}

// decodeJSONParams 把可选参数解析到目标结构，空参数视为空对象。
func decodeJSONParams(params json.RawMessage, dst any) error {
	if len(params) == 0 || string(params) == "null" {
		params = json.RawMessage("{}")
	}
	if err := json.Unmarshal(params, dst); err != nil {
		return errors.New("参数不是合法的 JSON 对象")
	}
	return nil
}

// toolError 表示可预期的调用失败（参数、权限、范围），与内部错误区分日志级别。
type toolError struct {
	message string
}

// Error 实现 error 接口。
func (e *toolError) Error() string { return e.message }

// invalidTool 构造参数类错误。
func invalidTool(format string, args ...any) error {
	return &toolError{message: fmt.Sprintf(format, args...)}
}
