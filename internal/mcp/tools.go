package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// tool 描述一个 MCP 工具：元数据、参数模式与执行函数。
type tool struct {
	name        string
	title       string
	description string
	schema      json.RawMessage
	readOnly    bool
	destructive bool
	handler     func(ctx context.Context, identity *auth.Identity, args json.RawMessage) (map[string]any, error)
}

// registerTools 注册全部工具；顺序即 tools/list 的输出顺序。
func (s *Server) registerTools() {
	tools := []*tool{
		{
			name:        "publish_message",
			title:       "发送通知",
			description: "向指定主题发布一条消息，成功后返回消息 ID 与序号。需要 publish 权限且主题在令牌范围内。",
			readOnly:    false,
			schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "topic": {"type": "string", "description": "目标主题名，1-64 位字母、数字、下划线或短横线"},
    "message": {"type": "string", "description": "消息正文；markdown 为 true 时按 Markdown 渲染"},
    "title": {"type": "string", "description": "标题，可省略"},
    "priority": {"type": ["integer", "string"], "minimum": 1, "maximum": 5, "description": "优先级：1-5，或 min/low/default/high/max/urgent"},
    "tags": {"type": "array", "items": {"type": "string"}, "description": "标签，用于筛选与规则匹配"},
    "click": {"type": "string", "description": "点击消息时打开的 URL"},
    "icon": {"type": "string", "description": "图标 URL"},
    "markdown": {"type": "boolean", "description": "正文是否按 Markdown 渲染"},
    "kind": {"type": "string", "enum": ["event", "state", "command", "result"], "description": "消息类别，默认 event"},
    "key": {"type": "string", "description": "state 消息的状态槽位；同一主题同一槽位后写覆盖前写"},
    "correlation_id": {"type": "string", "description": "关联 ID，便于把命令与回执配对"},
    "idempotency_key": {"type": "string", "description": "幂等键；相同键重复发布只落库一次"}
  },
  "required": ["topic", "message"],
  "additionalProperties": false
}`),
			handler: s.publishMessage,
		},
		{
			name:        "list_topics",
			title:       "列出主题",
			description: "列出当前令牌可见的主题及消息数、未读数与最近消息时间。需要 subscribe 权限。",
			readOnly:    true,
			schema:      json.RawMessage(`{"type": "object", "properties": {}, "additionalProperties": false}`),
			handler:     s.listTopicsTool,
		},
		{
			name:        "get_topic",
			title:       "查看主题",
			description: "返回单个主题的配置、保留策略与统计。需要 subscribe 权限且主题在令牌范围内。",
			readOnly:    true,
			schema: json.RawMessage(`{
  "type": "object",
  "properties": {"topic": {"type": "string", "description": "主题名"}},
  "required": ["topic"],
  "additionalProperties": false
}`),
			handler: s.getTopicTool,
		},
		{
			name:        "list_messages",
			title:       "读取收件箱",
			description: "按主题、关键词、状态等条件分页读取消息，按时间倒序返回。需要 subscribe 权限；未指定主题时只返回令牌范围内的主题。",
			readOnly:    true,
			schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "topic": {"type": "string", "description": "只看某个主题；省略则跨可见主题查询"},
    "query": {"type": "string", "description": "标题与正文的关键词"},
    "status": {"type": "string", "enum": ["unread", "read", "archived"], "description": "已读状态；省略表示未归档的全部消息"},
    "priority": {"type": "integer", "minimum": 1, "maximum": 5, "description": "只看指定优先级"},
    "tag": {"type": "string", "description": "只看带该标签的消息"},
    "kind": {"type": "string", "enum": ["event", "state", "command", "result"], "description": "只看指定类别"},
    "pinned": {"type": "boolean", "description": "只看钉住或未钉住的消息"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "description": "返回条数，默认 50"},
    "cursor": {"type": "string", "description": "上一次返回的 next_cursor，用于继续翻页"}
  },
  "additionalProperties": false
}`),
			handler: s.listMessagesTool,
		},
		{
			name:        "get_message",
			title:       "查看消息",
			description: "按消息 ID 返回完整内容、附件、来源与所在主题的保留策略。需要 subscribe 权限。",
			readOnly:    true,
			schema: json.RawMessage(`{
  "type": "object",
  "properties": {"id": {"type": "string", "description": "消息 ID"}},
  "required": ["id"],
  "additionalProperties": false
}`),
			handler: s.getMessageTool,
		},
		{
			name:        "set_message_read",
			title:       "标记已读",
			description: "把单条消息标记为已读或未读。需要 subscribe 权限且主题在令牌范围内。",
			readOnly:    false,
			schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "id": {"type": "string", "description": "消息 ID"},
    "read": {"type": "boolean", "description": "true 标记已读（默认），false 标记未读"}
  },
  "required": ["id"],
  "additionalProperties": false
}`),
			handler: s.setMessageReadTool,
		},
		{
			name:        "set_message_archived",
			title:       "归档消息",
			description: "把单条消息归档或取消归档；归档后默认不再出现在收件箱列表。需要 subscribe 权限。",
			readOnly:    false,
			schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "id": {"type": "string", "description": "消息 ID"},
    "archived": {"type": "boolean", "description": "true 归档（默认），false 取消归档"}
  },
  "required": ["id"],
  "additionalProperties": false
}`),
			handler: s.setMessageArchivedTool,
		},
		{
			name:        "get_overview",
			title:       "总览统计",
			description: "返回主题、消息、未读、附件、规则与待投递数量。仅管理员令牌可用。",
			readOnly:    true,
			schema:      json.RawMessage(`{"type": "object", "properties": {}, "additionalProperties": false}`),
			handler:     s.getOverviewTool,
		},
		{
			name:        "create_topic",
			title:       "创建主题",
			description: "创建一个空主题并可写入显示名称与说明。仅管理员令牌可用。",
			readOnly:    false,
			schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "name": {"type": "string", "description": "主题名，1-64 位字母、数字、下划线或短横线"},
    "display_name": {"type": "string", "description": "显示名称，最多 120 个字符"},
    "description": {"type": "string", "description": "主题说明，最多 2000 个字符"}
  },
  "required": ["name"],
  "additionalProperties": false
}`),
			handler: s.createTopicTool,
		},
		{
			name:        "whoami",
			title:       "当前令牌",
			description: "返回本次调用使用的令牌名称、权限与主题范围，便于确认当前可见数据边界。",
			readOnly:    true,
			schema:      json.RawMessage(`{"type": "object", "properties": {}, "additionalProperties": false}`),
			handler:     s.whoamiTool,
		},
	}
	s.tools = make(map[string]*tool, len(tools))
	s.toolOrder = make([]string, 0, len(tools))
	for _, entry := range tools {
		s.tools[entry.name] = entry
		s.toolOrder = append(s.toolOrder, entry.name)
	}
}

// toolList 把已注册工具转换成 tools/list 的响应项。
func (s *Server) toolList() []map[string]any {
	result := make([]map[string]any, 0, len(s.toolOrder))
	for _, name := range s.toolOrder {
		entry := s.tools[name]
		result = append(result, map[string]any{
			"name":        entry.name,
			"title":       entry.title,
			"description": entry.description,
			"inputSchema": entry.schema,
			"annotations": map[string]any{
				"title":           entry.title,
				"readOnlyHint":    entry.readOnly,
				"destructiveHint": entry.destructive,
				"openWorldHint":   false,
			},
		})
	}
	return result
}

// resourceList 返回可读的静态资源。
func (s *Server) resourceList() []map[string]any {
	return []map[string]any{
		{
			"uri":         topicsResourceURI,
			"name":        "topics",
			"title":       "主题清单",
			"description": "当前令牌可见的主题、消息数与未读数",
			"mimeType":    "application/json",
		},
		{
			"uri":         overviewResourceURI,
			"name":        "overview",
			"title":       "总览统计",
			"description": "主题、消息、附件与待投递的总体计数（仅管理员）",
			"mimeType":    "application/json",
		},
	}
}

// publishMessage 发布消息；校验顺序与投递入口保持一致。
func (s *Server) publishMessage(ctx context.Context, identity *auth.Identity, args json.RawMessage) (map[string]any, error) {
	var input struct {
		Topic          string        `json:"topic"`
		Message        string        `json:"message"`
		Title          string        `json:"title"`
		Priority       priorityValue `json:"priority"`
		Tags           []string      `json:"tags"`
		Click          string        `json:"click"`
		Icon           string        `json:"icon"`
		Markdown       bool          `json:"markdown"`
		Kind           string        `json:"kind"`
		Key            string        `json:"key"`
		CorrelationID  string        `json:"correlation_id"`
		IdempotencyKey string        `json:"idempotency_key"`
	}
	if err := decodeArgs(args, &input); err != nil {
		return nil, err
	}
	if err := requirePermission(identity, auth.PermissionPublish); err != nil {
		return nil, err
	}
	topic := strings.TrimSpace(input.Topic)
	if !model.ValidTopicName(topic) {
		return nil, invalidTool("主题名无效：需 1-64 位字母、数字、下划线或短横线")
	}
	if err := requireTopicScope(identity, topic); err != nil {
		return nil, err
	}
	if input.Message == "" {
		return nil, invalidTool("message 不能为空")
	}
	if s.maxMessageBytes > 0 && int64(len(input.Message)) > s.maxMessageBytes {
		return nil, invalidTool("消息正文超过上限 %d 字节", s.maxMessageBytes)
	}
	if err := model.ValidateTitle(input.Title); err != nil {
		return nil, invalidTool("标题无效：必须是 UTF-8，且不超过 %d 字节", model.MaxTitleBytes)
	}
	if err := model.ValidateTags(input.Tags); err != nil {
		return nil, invalidTool("标签无效：必须是 UTF-8，且总长度不超过 %d 字节", model.MaxTagsBytes)
	}
	if kind := strings.TrimSpace(input.Kind); kind != "" && !model.ValidKind(kind) {
		return nil, invalidTool("kind 只能是 event、state、command 或 result")
	}
	if len(input.CorrelationID) > 128 {
		return nil, invalidTool("correlation_id 不能超过 128 字节")
	}
	if len(input.IdempotencyKey) > 128 {
		return nil, invalidTool("idempotency_key 不能超过 128 字节")
	}
	contentType := ""
	if input.Markdown {
		contentType = model.ContentTypeMarkdown
	}
	published, err := s.messages.Publish(ctx, message.PublishInput{
		Topic:          topic,
		Title:          strings.TrimSpace(input.Title),
		Message:        input.Message,
		Priority:       input.Priority.value,
		Tags:           input.Tags,
		Click:          strings.TrimSpace(input.Click),
		Icon:           strings.TrimSpace(input.Icon),
		ContentType:    contentType,
		Kind:           strings.TrimSpace(input.Kind),
		Key:            strings.TrimSpace(input.Key),
		CorrelationID:  strings.TrimSpace(input.CorrelationID),
		IdempotencyKey: strings.TrimSpace(input.IdempotencyKey),
		Cacheable:      true,
		OriginTokenID:  identity.TokenID,
	})
	if err != nil {
		return nil, translatePublishError(err)
	}
	// wire 消息在 sequence_id 与 id 相同时会省略该字段，这里补回真实槽位值。
	sequenceID := published.SequenceID
	if sequenceID == "" {
		sequenceID = published.ID
	}
	return map[string]any{
		"id":          published.ID,
		"sequence_id": sequenceID,
		"seq":         published.Seq,
		"topic":       published.Topic,
		"title":       published.Title,
		"priority":    published.Priority,
		"time":        published.Time,
		"kind":        published.Kind,
	}, nil
}

// translatePublishError 把领域校验失败转成面向模型的说明。
func translatePublishError(err error) error {
	if errors.Is(err, message.ErrInvalid) {
		return invalidTool("发布参数无效：%s", strings.TrimPrefix(err.Error(), message.ErrInvalid.Error()+": "))
	}
	return fmt.Errorf("发布消息失败: %w", err)
}

// listTopicsTool 返回可见主题。
func (s *Server) listTopicsTool(ctx context.Context, identity *auth.Identity, _ json.RawMessage) (map[string]any, error) {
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
	return map[string]any{"topics": items, "count": len(items)}, nil
}

// getTopicTool 返回单个主题。
func (s *Server) getTopicTool(ctx context.Context, identity *auth.Identity, args json.RawMessage) (map[string]any, error) {
	var input struct {
		Topic string `json:"topic"`
	}
	if err := decodeArgs(args, &input); err != nil {
		return nil, err
	}
	if err := requirePermission(identity, auth.PermissionSubscribe); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(input.Topic)
	if !model.ValidTopicName(name) {
		return nil, invalidTool("主题名无效")
	}
	if err := requireTopicScope(identity, name); err != nil {
		return nil, err
	}
	topic, err := s.store.GetTopic(ctx, name, s.retention)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, invalidTool("主题 %q 不存在", name)
		}
		return nil, fmt.Errorf("查询主题失败: %w", err)
	}
	return topicPayload(*topic), nil
}

// listMessagesTool 分页读取消息。
func (s *Server) listMessagesTool(ctx context.Context, identity *auth.Identity, args json.RawMessage) (map[string]any, error) {
	var input struct {
		Topic    string `json:"topic"`
		Query    string `json:"query"`
		Status   string `json:"status"`
		Priority *int   `json:"priority"`
		Tag      string `json:"tag"`
		Kind     string `json:"kind"`
		Pinned   *bool  `json:"pinned"`
		Limit    int    `json:"limit"`
		Cursor   string `json:"cursor"`
	}
	if err := decodeArgs(args, &input); err != nil {
		return nil, err
	}
	if err := requirePermission(identity, auth.PermissionSubscribe); err != nil {
		return nil, err
	}
	filter := store.MessageFilter{
		Query:  strings.TrimSpace(input.Query),
		Tag:    strings.TrimSpace(input.Tag),
		Status: strings.TrimSpace(input.Status),
		Kind:   strings.TrimSpace(input.Kind),
		Limit:  input.Limit,
		Pinned: input.Pinned,
	}
	if len(filter.Query) > 200 {
		return nil, invalidTool("关键词不能超过 200 字节")
	}
	switch filter.Status {
	case "", "unread", "read", "archived":
	default:
		return nil, invalidTool("status 只能是 unread、read 或 archived")
	}
	if input.Priority != nil {
		if *input.Priority < 1 || *input.Priority > 5 {
			return nil, invalidTool("priority 必须是 1-5")
		}
		filter.Priority = input.Priority
	}
	if filter.Limit < 0 || filter.Limit > 200 {
		return nil, invalidTool("limit 必须是 1-200")
	}
	if cursor := strings.TrimSpace(input.Cursor); cursor != "" {
		value, err := parseCursor(cursor)
		if err != nil {
			return nil, err
		}
		filter.Cursor = value
	}
	if topic := strings.TrimSpace(input.Topic); topic != "" {
		if !model.ValidTopicName(topic) {
			return nil, invalidTool("主题名无效")
		}
		if err := requireTopicScope(identity, topic); err != nil {
			return nil, err
		}
		filter.Topic = topic
	} else if !coversAllTopics(identity.TopicPatterns) {
		names, err := s.visibleTopicNames(ctx, identity)
		if err != nil {
			return nil, err
		}
		filter.Topics = names
	}
	page, err := s.store.QueryMessages(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("查询消息列表失败: %w", err)
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, messagePayload(item))
	}
	nextCursor := ""
	if page.NextCursor > 0 {
		nextCursor = formatCursor(page.NextCursor)
	}
	return map[string]any{"items": items, "next_cursor": nextCursor, "count": len(items)}, nil
}

// getMessageTool 返回单条消息详情。
func (s *Server) getMessageTool(ctx context.Context, identity *auth.Identity, args json.RawMessage) (map[string]any, error) {
	var input struct {
		ID string `json:"id"`
	}
	if err := decodeArgs(args, &input); err != nil {
		return nil, err
	}
	if err := requirePermission(identity, auth.PermissionSubscribe); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(input.ID)
	if !model.ValidMessageID(id) {
		return nil, invalidTool("消息 ID 无效")
	}
	detail, err := s.store.MessageDetailByID(ctx, id, s.retention)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, invalidTool("消息 %q 不存在", id)
		}
		return nil, fmt.Errorf("查询消息详情失败: %w", err)
	}
	if err := requireTopicScope(identity, detail.Message.Topic); err != nil {
		return nil, err
	}
	payload := messagePayload(detail.MessageListItem)
	payload["retention"] = map[string]any{
		"mode":              detail.RetentionMode,
		"seconds":           detail.RetentionSeconds,
		"effective_seconds": detail.EffectiveRetention,
	}
	return payload, nil
}

// setMessageReadTool 更新已读状态。
func (s *Server) setMessageReadTool(ctx context.Context, identity *auth.Identity, args json.RawMessage) (map[string]any, error) {
	var input struct {
		ID   string `json:"id"`
		Read *bool  `json:"read"`
	}
	if err := decodeArgs(args, &input); err != nil {
		return nil, err
	}
	if err := requirePermission(identity, auth.PermissionSubscribe); err != nil {
		return nil, err
	}
	read := true
	if input.Read != nil {
		read = *input.Read
	}
	topic, sequenceID, err := s.messageTarget(ctx, identity, input.ID)
	if err != nil {
		return nil, err
	}
	if _, err := s.messages.SetRead(ctx, topic, sequenceID, read); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, invalidTool("消息不存在")
		}
		return nil, fmt.Errorf("更新已读状态失败: %w", err)
	}
	return map[string]any{"id": strings.TrimSpace(input.ID), "topic": topic, "read": read}, nil
}

// setMessageArchivedTool 更新归档状态。
func (s *Server) setMessageArchivedTool(ctx context.Context, identity *auth.Identity, args json.RawMessage) (map[string]any, error) {
	var input struct {
		ID       string `json:"id"`
		Archived *bool  `json:"archived"`
	}
	if err := decodeArgs(args, &input); err != nil {
		return nil, err
	}
	if err := requirePermission(identity, auth.PermissionSubscribe); err != nil {
		return nil, err
	}
	archived := true
	if input.Archived != nil {
		archived = *input.Archived
	}
	topic, sequenceID, err := s.messageTarget(ctx, identity, input.ID)
	if err != nil {
		return nil, err
	}
	if err := s.messages.SetArchived(ctx, topic, sequenceID, archived); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, invalidTool("消息不存在")
		}
		return nil, fmt.Errorf("更新归档状态失败: %w", err)
	}
	return map[string]any{"id": strings.TrimSpace(input.ID), "topic": topic, "archived": archived}, nil
}

// getOverviewTool 返回管理端总览。
func (s *Server) getOverviewTool(ctx context.Context, identity *auth.Identity, _ json.RawMessage) (map[string]any, error) {
	if identity == nil || !identity.IsAdmin {
		return nil, invalidTool("需要管理员令牌")
	}
	overview, err := s.store.Overview(ctx)
	if err != nil {
		return nil, fmt.Errorf("统计概览失败: %w", err)
	}
	return map[string]any{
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
		"version":            s.version,
	}, nil
}

// createTopicTool 创建空主题。
func (s *Server) createTopicTool(ctx context.Context, identity *auth.Identity, args json.RawMessage) (map[string]any, error) {
	var input struct {
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Description string `json:"description"`
	}
	if err := decodeArgs(args, &input); err != nil {
		return nil, err
	}
	if identity == nil || !identity.IsAdmin {
		return nil, invalidTool("需要管理员令牌")
	}
	name := strings.TrimSpace(input.Name)
	if !model.ValidTopicName(name) {
		return nil, invalidTool("主题名无效：需 1-64 位字母、数字、下划线或短横线")
	}
	displayName := strings.TrimSpace(input.DisplayName)
	if utf8.RuneCountInString(displayName) > 120 {
		return nil, invalidTool("显示名称不能超过 120 个字符")
	}
	description := strings.TrimSpace(input.Description)
	if utf8.RuneCountInString(description) > 2000 {
		return nil, invalidTool("说明不能超过 2000 个字符")
	}
	if err := s.messages.CreateTopic(ctx, name, displayName, description); err != nil {
		if errors.Is(err, store.ErrExists) {
			return nil, invalidTool("主题 %q 已存在", name)
		}
		return nil, fmt.Errorf("创建主题失败: %w", err)
	}
	return map[string]any{"name": name, "created": true}, nil
}

// whoamiTool 返回当前身份。
func (s *Server) whoamiTool(_ context.Context, identity *auth.Identity, _ json.RawMessage) (map[string]any, error) {
	if identity == nil {
		return nil, invalidTool("缺少调用者身份")
	}
	return map[string]any{
		"token_id":       identity.TokenID,
		"name":           identity.Name,
		"is_admin":       identity.IsAdmin,
		"permissions":    identity.Permissions,
		"topic_patterns": identity.TopicPatterns,
	}, nil
}

// messageTarget 把消息 ID 解析成主题与 sequence，并校验主题范围。
func (s *Server) messageTarget(ctx context.Context, identity *auth.Identity, id string) (string, string, error) {
	trimmed := strings.TrimSpace(id)
	if !model.ValidMessageID(trimmed) {
		return "", "", invalidTool("消息 ID 无效")
	}
	topic, sequenceID, err := s.store.MessageTarget(ctx, trimmed)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", "", invalidTool("消息 %q 不存在", trimmed)
		}
		return "", "", fmt.Errorf("解析消息目标失败: %w", err)
	}
	if err := requireTopicScope(identity, topic); err != nil {
		return "", "", err
	}
	return topic, sequenceID, nil
}

// visibleTopics 返回令牌范围内的主题。
func (s *Server) visibleTopics(ctx context.Context, identity *auth.Identity) ([]store.TopicSummary, error) {
	topics, err := s.store.ListTopics(ctx, s.retention)
	if err != nil {
		return nil, fmt.Errorf("查询主题列表失败: %w", err)
	}
	if coversAllTopics(identity.TopicPatterns) {
		return topics, nil
	}
	filtered := make([]store.TopicSummary, 0, len(topics))
	for _, topic := range topics {
		if identity.CanTopic(topic.Name) {
			filtered = append(filtered, topic)
		}
	}
	return filtered, nil
}

// visibleTopicNames 返回令牌范围内的主题名，供跨主题查询收窄 SQL。
func (s *Server) visibleTopicNames(ctx context.Context, identity *auth.Identity) ([]string, error) {
	topics, err := s.visibleTopics(ctx, identity)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(topics))
	for _, topic := range topics {
		names = append(names, topic.Name)
	}
	return names, nil
}

// requirePermission 校验操作权限。
func requirePermission(identity *auth.Identity, permission string) error {
	if identity == nil {
		return invalidTool("缺少调用者身份")
	}
	if !identity.Can(permission) {
		return invalidTool("当前令牌缺少 %s 权限", permission)
	}
	return nil
}

// requireTopicScope 校验主题是否落在令牌授权范围内。
func requireTopicScope(identity *auth.Identity, topic string) error {
	if identity == nil {
		return invalidTool("缺少调用者身份")
	}
	if !identity.CanTopic(topic) {
		return invalidTool("当前令牌无权访问主题 %q", topic)
	}
	return nil
}

// coversAllTopics 判断令牌是否覆盖全部主题。
func coversAllTopics(patterns []string) bool {
	for _, pattern := range patterns {
		if pattern == "*" {
			return true
		}
	}
	return false
}

// topicPayload 是主题的对外形状。
func topicPayload(topic store.TopicSummary) map[string]any {
	return map[string]any{
		"name":                        topic.Name,
		"display_name":                topic.DisplayName,
		"description":                 topic.Description,
		"retention_mode":              topic.RetentionMode,
		"retention_seconds":           topic.RetentionSeconds,
		"effective_retention_seconds": topic.EffectiveSeconds,
		"message_count":               topic.MessageCount,
		"unread_count":                topic.UnreadCount,
		"pinned_count":                topic.PinnedCount,
		"last_message_at":             topic.LastMessageAt,
		"created_at":                  topic.CreatedAt,
		"updated_at":                  topic.UpdatedAt,
	}
}

// messagePayload 是消息列表项的对外形状。
func messagePayload(item store.MessageListItem) map[string]any {
	message := item.Message
	payload := map[string]any{
		"id":             message.ID,
		"sequence_id":    message.SequenceID,
		"topic":          message.Topic,
		"title":          message.Title,
		"message":        message.Message,
		"priority":       message.Priority,
		"tags":           message.Tags,
		"click":          message.Click,
		"icon":           message.Icon,
		"actions":        message.Actions,
		"attachment":     message.Attachment,
		"content_type":   message.ContentType,
		"kind":           message.Kind,
		"correlation_id": message.CorrelationID,
		"time":           message.Time,
		"read":           item.ReadAt != nil,
		"read_at":        item.ReadAt,
		"pinned":         item.Pinned,
		"archived":       item.Archived,
		"cursor":         item.Seq,
	}
	if message.Expires > 0 {
		payload["expires_at"] = message.Expires
	}
	if item.OriginTokenID != nil {
		payload["origin"] = map[string]any{"token_id": *item.OriginTokenID, "name": item.OriginName}
	}
	return payload
}

// priorityValue 接受优先级数字 1-5 或 ntfy 风格名称。
type priorityValue struct {
	value int
}

// UnmarshalJSON 实现两种写法的解析。
func (p *priorityValue) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "null" {
		return nil
	}
	if strings.HasPrefix(raw, `"`) {
		var name string
		if err := json.Unmarshal(data, &name); err != nil {
			return err
		}
		value, err := model.ParsePriority(name)
		if err != nil {
			return errors.New("priority 必须是 1-5 或 min/low/default/high/max/urgent")
		}
		p.value = value
		return nil
	}
	var number int
	if err := json.Unmarshal(data, &number); err != nil {
		return errors.New("priority 必须是 1-5 或 min/low/default/high/max/urgent")
	}
	if number < 1 || number > 5 {
		return errors.New("priority 必须是 1-5")
	}
	p.value = number
	return nil
}

// decodeArgs 解析工具参数；空参数视为空对象，错误统一为参数类错误。
func decodeArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return invalidTool("工具参数不是合法的 JSON 对象：%s", err.Error())
	}
	return nil
}

// parseCursor 解析分页游标；游标是 (time<<32|seq) 复合值，超出 JS 安全整数，
// 因此对外一律用字符串传输。
func parseCursor(raw string) (int64, error) {
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, invalidTool("cursor 无效")
	}
	return value, nil
}

// formatCursor 把游标编码成字符串。
func formatCursor(value int64) string {
	return strconv.FormatInt(value, 10)
}
