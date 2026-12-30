package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/buildinfo"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/store"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server 是传言 MCP 的业务容器：存储连接、工具实现与已装配的官方 SDK server。
// 传输层（HTTP）负责鉴权、跨站校验与把身份注入 context；工具层从 context 取身份。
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
	sdk             *mcp.Server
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
	server.buildSDK()
	return server
}

// instructions 是返回给客户端的用法提示，帮助模型选择正确的工具。
const instructions = "传言是个人通知中枢：publish_message 把消息投递到主题，list_messages 读取收件箱，" +
	"set_message_read / set_message_archived 维护已读与归档状态。令牌权限与主题范围决定可见数据：" +
	"publish 仅能发送，subscribe 才能读取与管理收件箱。"

// implementation 是 serverInfo 里自报的服务端标识。
func (s *Server) implementation() *mcp.Implementation {
	return &mcp.Implementation{Name: "chuanyan", Title: "传言", Version: s.version}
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

// buildSDK 装配官方 go-sdk server：工具与静态资源。
func (s *Server) buildSDK() {
	srv := mcp.NewServer(s.implementation(), &mcp.ServerOptions{
		Instructions:              instructions,
		SupportedProtocolVersions: SupportedProtocolVersions,
	})

	for _, name := range s.toolOrder {
		entry := s.tools[name]
		destructive := entry.destructive
		openWorld := false
		mcp.AddTool(srv, &mcp.Tool{
			Name:        entry.name,
			Title:       entry.title,
			Description: entry.description,
			InputSchema: entry.schema,
			Annotations: &mcp.ToolAnnotations{
				Title:           entry.title,
				ReadOnlyHint:    entry.readOnly,
				DestructiveHint: &destructive,
				OpenWorldHint:   &openWorld,
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args json.RawMessage) (*mcp.CallToolResult, any, error) {
			return s.callTool(ctx, entry, args)
		})
	}

	srv.AddResource(&mcp.Resource{
		URI:         topicsResourceURI,
		Name:        "topics",
		Title:       "主题清单",
		Description: "当前令牌可见的主题、消息数与未读数",
		MIMEType:    "application/json",
	}, s.resourceHandler(topicsResourceURI))
	srv.AddResource(&mcp.Resource{
		URI:         overviewResourceURI,
		Name:        "overview",
		Title:       "总览统计",
		Description: "主题、消息、附件与待投递的总体计数（仅管理员）",
		MIMEType:    "application/json",
	}, s.resourceHandler(overviewResourceURI))

	s.sdk = srv
}

// identityKey 在 context 中携带鉴权后的调用者身份（HTTP 层注入，工具/资源层读取）。
type identityKey struct{}

func withIdentity(ctx context.Context, identity *auth.Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, identity)
}

func identityFromContext(ctx context.Context) *auth.Identity {
	identity, _ := ctx.Value(identityKey{}).(*auth.Identity)
	return identity
}

// callTool 执行工具并把结果包装成 MCP 内容块（保持旧版的文本 + structuredContent 双输出）。
func (s *Server) callTool(ctx context.Context, entry *tool, args json.RawMessage) (*mcp.CallToolResult, any, error) {
	identity := identityFromContext(ctx)
	if identity == nil {
		return nil, nil, errors.New("缺少调用者身份")
	}
	value, err := entry.handler(ctx, identity, args)
	if err != nil {
		var expected *toolError
		if errors.As(err, &expected) {
			s.logger.Debug("MCP 工具调用被拒绝", "tool", entry.name, "err", err)
		} else {
			s.logger.Error("MCP 工具调用失败", "tool", entry.name, "err", err)
		}
		return nil, nil, errors.New(err.Error())
	}
	encoded, marshalErr := json.MarshalIndent(value, "", "  ")
	if marshalErr != nil {
		s.logger.Error("序列化工具结果失败", "tool", entry.name, "err", marshalErr)
		return nil, nil, errors.New("序列化工具结果失败")
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: value,
	}, nil, nil
}

// resourceHandler 读取资源并按 MIME 类型编码；权限与工具保持一致。
func (s *Server) resourceHandler(uri string) mcp.ResourceHandler {
	return func(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		identity := identityFromContext(ctx)
		resource, err := s.readResource(ctx, identity, uri)
		if err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				return nil, &jsonrpc.Error{Code: int64(rpcErr.Code), Message: rpcErr.Message}
			}
			var expected *toolError
			if errors.As(err, &expected) {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: err.Error()}
			}
			s.logger.Error("读取 MCP 资源失败", "uri", uri, "err", err)
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "读取资源失败"}
		}
		text, _ := resource["text"].(string)
		mimeType, _ := resource["mimeType"].(string)
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: mimeType, Text: text}},
		}, nil
	}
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
