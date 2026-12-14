package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Felix2yu/chuanyan/internal/auth"
)

// 静态资源 URI；用自定义 scheme 与 HTTP 路径区分开。
const (
	topicsResourceURI   = "chuanyan://topics"
	overviewResourceURI = "chuanyan://overview"
)

// readResource 读取资源内容并按 MIME 类型编码。
func (s *Server) readResource(ctx context.Context, identity *auth.Identity, uri string) (map[string]any, error) {
	switch uri {
	case topicsResourceURI:
		if err := requirePermission(identity, auth.PermissionSubscribe); err != nil {
			return nil, err
		}
		topics, err := s.visibleTopics(ctx, identity)
		if err != nil {
			return nil, err
		}
		items := make([]map[string]any, 0, len(topics))
		for _, topic := range topics {
			items = append(items, topicPayload(topic))
		}
		return encodeResource(uri, map[string]any{"topics": items, "count": len(items)})
	case overviewResourceURI:
		if identity == nil || !identity.IsAdmin {
			return nil, invalidTool("需要管理员令牌")
		}
		overview, err := s.store.Overview(ctx)
		if err != nil {
			return nil, fmt.Errorf("统计概览失败: %w", err)
		}
		return encodeResource(uri, map[string]any{
			"topics":             overview.Topics,
			"messages":           overview.Messages,
			"unread":             overview.Unread,
			"pinned":             overview.Pinned,
			"attachments":        overview.Attachments,
			"attachment_bytes":   overview.AttachmentBytes,
			"tokens":             overview.Tokens,
			"rules":              overview.Rules,
			"pending_deliveries": overview.PendingDeliveries,
			"last_message_at":    overview.LastMessageAt,
		})
	default:
		return nil, &RPCError{Code: codeResourceAbsent, Message: "资源不存在：" + uri}
	}
}

// encodeResource 把结构化内容编码成 JSON 文本资源。
func encodeResource(uri string, payload any) (map[string]any, error) {
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("序列化资源失败: %w", err)
	}
	return map[string]any{
		"uri":      uri,
		"mimeType": "application/json",
		"text":     string(encoded),
	}, nil
}
