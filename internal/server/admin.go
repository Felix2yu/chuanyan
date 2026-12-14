package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/bridge"
	"github.com/Felix2yu/chuanyan/internal/buildinfo"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// overviewView 是概览统计的响应形状。
type overviewView struct {
	Topics            int64  `json:"topics"`
	Messages          int64  `json:"messages"`
	Unread            int64  `json:"unread"`
	Pinned            int64  `json:"pinned"`
	Attachments       int64  `json:"attachments"`
	AttachmentBytes   int64  `json:"attachment_bytes"`
	Tokens            int64  `json:"tokens"`
	Rules             int64  `json:"rules"`
	PendingDeliveries int64  `json:"pending_deliveries"`
	LastMessageAt     *int64 `json:"last_message_at,omitempty"`
	// Version 与 Commit 暴露当前运行版本，便于运维确认部署结果。
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// topicView 是主题配置与统计的响应形状。
type topicView struct {
	Name             string `json:"name"`
	DisplayName      string `json:"display_name"`
	Description      string `json:"description"`
	RetentionMode    string `json:"retention_mode"`
	RetentionSeconds int64  `json:"retention_seconds"`
	EffectiveSeconds int64  `json:"effective_retention_seconds"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
	LastMessageAt    *int64 `json:"last_message_at,omitempty"`
	MessageCount     int64  `json:"message_count"`
	UnreadCount      int64  `json:"unread_count"`
	PinnedCount      int64  `json:"pinned_count"`
}

// originView 标识消息来源应用令牌。
type originView struct {
	TokenID int64  `json:"token_id"`
	Name    string `json:"name"`
}

// messageView 是管理端消息列表项的响应形状。
type messageView struct {
	ID            string            `json:"id"`
	SequenceID    string            `json:"sequence_id,omitempty"`
	Topic         string            `json:"topic"`
	Title         string            `json:"title"`
	Message       string            `json:"message"`
	Priority      int               `json:"priority"`
	Tags          []string          `json:"tags"`
	Click         string            `json:"click,omitempty"`
	Icon          string            `json:"icon,omitempty"`
	Actions       []*model.Action   `json:"actions,omitempty"`
	Attachment    *model.Attachment `json:"attachment,omitempty"`
	ContentType   string            `json:"content_type,omitempty"`
	Kind          string            `json:"kind,omitempty"`
	CorrelationID string            `json:"correlation_id,omitempty"`
	Time          int64             `json:"time"`
	ExpiresAt     *int64            `json:"expires_at,omitempty"`
	Read          bool              `json:"read"`
	ReadAt        *int64            `json:"read_at,omitempty"`
	Pinned        bool              `json:"pinned"`
	Archived      bool              `json:"archived"`
	Origin        *originView       `json:"origin,omitempty"`
	Cursor        int64             `json:"cursor"`
}

// retentionView 描述消息所在主题的保留策略。
type retentionView struct {
	Mode             string `json:"mode"`
	Seconds          int64  `json:"seconds"`
	EffectiveSeconds int64  `json:"effective_seconds"`
}

// messageDetailView 在列表字段上附加主题保留信息。
type messageDetailView struct {
	messageView
	Retention retentionView `json:"retention"`
}

// ruleView 是转发规则的响应形状；不包含任何请求头内容。
type ruleView struct {
	ID                int64             `json:"id"`
	Name              string            `json:"name"`
	Enabled           bool              `json:"enabled"`
	SourcePattern     string            `json:"source_pattern"`
	MinPriority       int               `json:"min_priority"`
	RequiredTags      []string          `json:"required_tags"`
	ActionType        string            `json:"action_type"`
	TargetTopic       string            `json:"target_topic,omitempty"`
	WebhookURL        string            `json:"webhook_url,omitempty"`
	Method            string            `json:"method,omitempty"`
	HeadersConfigured bool              `json:"headers_configured"`
	Headers           map[string]string `json:"headers,omitempty"`
	SigningConfigured bool              `json:"signing_configured"`
	CreatedAt         int64             `json:"created_at"`
	UpdatedAt         int64             `json:"updated_at"`
}

// deliveryView 是投递记录的响应形状。
type deliveryView struct {
	ID             int64  `json:"id"`
	RuleID         int64  `json:"rule_id"`
	RuleName       string `json:"rule_name"`
	MessageID      string `json:"message_id"`
	Status         string `json:"status"`
	Attempts       int    `json:"attempts"`
	MaxAttempts    int    `json:"max_attempts"`
	NextAttemptAt  *int64 `json:"next_attempt_at,omitempty"`
	LastHTTPStatus *int64 `json:"last_http_status,omitempty"`
	LastError      string `json:"last_error,omitempty"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
	CompletedAt    *int64 `json:"completed_at,omitempty"`
}

// settingsView 是运行时设置的响应形状；环境变量项只读并标注来源。
type settingsView struct {
	RetentionSeconds        int64    `json:"retention_seconds"`
	MaxMessageBytes         int64    `json:"max_message_bytes"`
	MaxAttachmentBytes      int64    `json:"max_attachment_bytes"`
	MaxTotalAttachmentBytes int64    `json:"max_total_attachment_bytes"`
	CleanupIntervalSeconds  int64    `json:"cleanup_interval_seconds"`
	RetentionEditable       bool     `json:"retention_editable"`
	EnvironmentControlled   []string `json:"environment_controlled"`
}

func toTopicView(topic store.TopicSummary) topicView {
	return topicView{
		Name:             topic.Name,
		DisplayName:      topic.DisplayName,
		Description:      topic.Description,
		RetentionMode:    topic.RetentionMode,
		RetentionSeconds: topic.RetentionSeconds,
		EffectiveSeconds: topic.EffectiveSeconds,
		CreatedAt:        topic.CreatedAt,
		UpdatedAt:        topic.UpdatedAt,
		LastMessageAt:    topic.LastMessageAt,
		MessageCount:     topic.MessageCount,
		UnreadCount:      topic.UnreadCount,
		PinnedCount:      topic.PinnedCount,
	}
}

func toMessageView(item store.MessageListItem) messageView {
	view := messageView{
		ID:            item.Message.ID,
		SequenceID:    item.Message.SequenceID,
		Topic:         item.Message.Topic,
		Title:         item.Message.Title,
		Message:       item.Message.Message,
		Priority:      item.Message.Priority,
		Tags:          item.Message.Tags,
		Click:         item.Message.Click,
		Icon:          item.Message.Icon,
		Actions:       item.Message.Actions,
		Attachment:    item.Message.Attachment,
		ContentType:   item.Message.ContentType,
		Kind:          item.Message.Kind,
		CorrelationID: item.Message.CorrelationID,
		Time:          item.Message.Time,
		Read:          item.ReadAt != nil,
		ReadAt:        item.ReadAt,
		Pinned:        item.Pinned,
		Archived:      item.Archived,
		Cursor:        item.Seq,
	}
	if item.Message.Expires > 0 {
		expires := item.Message.Expires
		view.ExpiresAt = &expires
	}
	if item.OriginTokenID != nil {
		view.Origin = &originView{TokenID: *item.OriginTokenID, Name: item.OriginName}
	}
	return view
}

func toRuleView(rule store.Rule) ruleView {
	return ruleView{
		ID:                rule.ID,
		Name:              rule.Name,
		Enabled:           rule.Enabled,
		SourcePattern:     rule.SourcePattern,
		MinPriority:       rule.MinPriority,
		RequiredTags:      rule.RequiredTags,
		ActionType:        rule.ActionType,
		TargetTopic:       rule.TargetTopic,
		WebhookURL:        rule.WebhookURL,
		Method:            rule.Method,
		HeadersConfigured: rule.HasHeaders,
		SigningConfigured: rule.HasSigningSecret,
		CreatedAt:         rule.CreatedAt,
		UpdatedAt:         rule.UpdatedAt,
	}
}

func toDeliveryView(delivery store.Delivery) deliveryView {
	return deliveryView{
		ID:             delivery.ID,
		RuleID:         delivery.RuleID,
		RuleName:       delivery.RuleName,
		MessageID:      delivery.MessageID,
		Status:         delivery.Status,
		Attempts:       delivery.Attempts,
		MaxAttempts:    delivery.MaxAttempts,
		NextAttemptAt:  delivery.NextAttemptAt,
		LastHTTPStatus: delivery.LastHTTPStatus,
		LastError:      delivery.LastError,
		CreatedAt:      delivery.CreatedAt,
		UpdatedAt:      delivery.UpdatedAt,
		CompletedAt:    delivery.CompletedAt,
	}
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	overview, err := s.store.Overview(r.Context())
	if err != nil {
		s.logger.Error("统计概览失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "统计概览失败")
		return
	}
	writeData(w, http.StatusOK, overviewView{
		Topics:            overview.Topics,
		Messages:          overview.Messages,
		Unread:            overview.Unread,
		Pinned:            overview.Pinned,
		Attachments:       overview.Attachments,
		AttachmentBytes:   overview.AttachmentBytes,
		Tokens:            overview.Tokens,
		Rules:             overview.Rules,
		PendingDeliveries: overview.PendingDeliveries,
		LastMessageAt:     overview.LastMessageAt,
		Version:           buildinfo.Version,
		Commit:            buildinfo.Commit,
	})
}

func (s *Server) handleListTopics(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	topics, err := s.store.ListTopics(r.Context(), s.cfg.RetentionSeconds)
	if err != nil {
		s.logger.Error("查询主题列表失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询主题列表失败")
		return
	}
	views := make([]topicView, 0, len(topics))
	for _, topic := range topics {
		views = append(views, toTopicView(topic))
	}
	writeData(w, http.StatusOK, map[string]any{"topics": views})
}

func (s *Server) handleGetTopic(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	name := r.PathValue("name")
	if !model.ValidTopicName(name) {
		writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
		return
	}
	topic, err := s.store.GetTopic(r.Context(), name, s.cfg.RetentionSeconds)
	if err != nil {
		s.topicError(w, err, "查询主题失败")
		return
	}
	writeData(w, http.StatusOK, toTopicView(*topic))
}

// topicPatch 是主题配置的部分更新请求；缺省字段保持不变。
type topicPatch struct {
	DisplayName      *string `json:"display_name"`
	Description      *string `json:"description"`
	RetentionMode    *string `json:"retention_mode"`
	RetentionSeconds *int64  `json:"retention_seconds"`
}

func (s *Server) handleUpdateTopic(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	name := r.PathValue("name")
	if !model.ValidTopicName(name) {
		writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
		return
	}
	var patch topicPatch
	if err := decodeJSON(w, r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	if patch.DisplayName != nil && utf8.RuneCountInString(*patch.DisplayName) > 120 {
		writeError(w, http.StatusBadRequest, "invalid_request", "显示名称不能超过 120 个字符")
		return
	}
	if patch.Description != nil && utf8.RuneCountInString(*patch.Description) > 2000 {
		writeError(w, http.StatusBadRequest, "invalid_request", "说明不能超过 2000 个字符")
		return
	}
	if patch.RetentionMode != nil && !model.ValidRetentionMode(*patch.RetentionMode) {
		writeError(w, http.StatusBadRequest, "invalid_request", "保留模式无效")
		return
	}
	if patch.RetentionSeconds != nil && *patch.RetentionSeconds < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "保留秒数不能为负数")
		return
	}
	err := s.store.UpdateTopic(r.Context(), name, store.TopicUpdate{
		DisplayName:      patch.DisplayName,
		Description:      patch.Description,
		RetentionMode:    patch.RetentionMode,
		RetentionSeconds: patch.RetentionSeconds,
	}, time.Now().Unix(), s.cfg.RetentionSeconds)
	if err != nil {
		s.topicError(w, err, "更新主题失败")
		return
	}
	topic, err := s.store.GetTopic(r.Context(), name, s.cfg.RetentionSeconds)
	if err != nil {
		s.topicError(w, err, "查询主题失败")
		return
	}
	writeData(w, http.StatusOK, toTopicView(*topic))
}

func (s *Server) handleClearTopic(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	name := r.PathValue("name")
	if !model.ValidTopicName(name) {
		writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
		return
	}
	cleared, err := s.message.ClearTopic(r.Context(), name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "主题不存在")
			return
		}
		s.logger.Error("清空主题失败", "topic", name, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "清空主题失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"cleared": cleared})
}

func (s *Server) topicError(w http.ResponseWriter, err error, message string) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "主题不存在")
		return
	}
	s.logger.Error(message, "err", err)
	writeError(w, http.StatusInternalServerError, "internal_error", message)
}

// parseMessageFilter 解析列表查询参数，非法取值返回错误。
func parseMessageFilter(r *http.Request) (store.MessageFilter, error) {
	query := r.URL.Query()
	filter := store.MessageFilter{
		Topic: strings.TrimSpace(query.Get("topic")),
		Query: strings.TrimSpace(query.Get("q")),
		Tag:   strings.TrimSpace(query.Get("tag")),
	}
	if filter.Topic != "" && !model.ValidTopicName(filter.Topic) {
		return filter, errors.New("主题名无效")
	}
	if len(filter.Query) > 200 {
		return filter, errors.New("搜索关键词不能超过 200 字节")
	}
	if filter.Tag != "" && !utf8.ValidString(filter.Tag) {
		return filter, errors.New("标签必须是 UTF-8")
	}
	if raw := strings.TrimSpace(query.Get("priority")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 5 {
			return filter, errors.New("优先级必须是 1-5")
		}
		filter.Priority = &value
	}
	switch raw := strings.TrimSpace(query.Get("status")); raw {
	case "":
	case "unread", "read", "archived":
		filter.Status = raw
	default:
		return filter, errors.New("状态只能是 unread、read 或 archived")
	}
	if raw := strings.TrimSpace(query.Get("pinned")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return filter, errors.New("pinned 必须是 true 或 false")
		}
		filter.Pinned = &value
	}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 200 {
			return filter, errors.New("limit 必须是 1-200")
		}
		filter.Limit = value
	}
	if raw := strings.TrimSpace(query.Get("cursor")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			return filter, errors.New("cursor 无效")
		}
		filter.Cursor = value
	}
	return filter, nil
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	filter, err := parseMessageFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	page, err := s.store.QueryMessages(r.Context(), filter)
	if err != nil {
		s.logger.Error("查询消息列表失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询消息列表失败")
		return
	}
	items := make([]messageView, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, toMessageView(item))
	}
	// 游标是 (time<<32|seq) 复合编码，可能超过 JS 安全整数，必须以字符串传输。
	nextCursor := ""
	if page.NextCursor > 0 {
		nextCursor = strconv.FormatInt(page.NextCursor, 10)
	}
	writeData(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nextCursor})
}

// handleSetMessageArchived 归档或取消归档单条消息。
func (s *Server) handleSetMessageArchived(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var request struct {
		Archived *bool `json:"archived"`
	}
	if err := decodeJSON(w, r, &request); err != nil || request.Archived == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体必须包含 archived 布尔值")
		return
	}
	id := r.PathValue("id")
	topic, sequenceID, ok := s.messageTarget(w, r, id)
	if !ok {
		return
	}
	if err := s.message.SetArchived(r.Context(), topic, sequenceID, *request.Archived); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		s.logger.Error("更新归档状态失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "更新归档状态失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"id": id, "archived": *request.Archived})
}

// handleBatchMessages 对一组消息执行同一动作；逐条应用并汇总结果。
func (s *Server) handleBatchMessages(w http.ResponseWriter, r *http.Request, identity *auth.Identity) {
	var request struct {
		IDs    []string `json:"ids"`
		Action string   `json:"action"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	if len(request.IDs) == 0 || len(request.IDs) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_request", "ids 数量需在 1-200 之间")
		return
	}
	switch request.Action {
	case "read", "unread", "pin", "unpin", "archive", "unarchive", "delete":
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "不支持的动作")
		return
	}

	// 已读/取消已读对订阅者开放（按主题校验）；其余动作只给管理员。
	readAction := request.Action == "read" || request.Action == "unread"
	if !readAction && !identity.IsAdmin {
		writeError(w, http.StatusForbidden, "forbidden", "需要管理员权限")
		return
	}

	updated, failed, forbidden := 0, 0, 0
	seen := make(map[string]bool, len(request.IDs))
	for _, id := range request.IDs {
		if !model.ValidMessageID(id) || seen[id] {
			failed++
			continue
		}
		seen[id] = true
		topic, sequenceID, err := s.store.MessageTarget(r.Context(), id)
		if err != nil {
			failed++
			continue
		}
		if readAction && !canMarkRead(identity, topic) {
			failed++
			forbidden++
			continue
		}
		var opErr error
		switch request.Action {
		case "read":
			_, opErr = s.message.SetRead(r.Context(), topic, sequenceID, true)
		case "unread":
			_, opErr = s.message.SetRead(r.Context(), topic, sequenceID, false)
		case "pin":
			opErr = s.message.SetPinned(r.Context(), topic, sequenceID, true)
		case "unpin":
			opErr = s.message.SetPinned(r.Context(), topic, sequenceID, false)
		case "archive":
			opErr = s.message.SetArchived(r.Context(), topic, sequenceID, true)
		case "unarchive":
			opErr = s.message.SetArchived(r.Context(), topic, sequenceID, false)
		case "delete":
			_, opErr = s.message.DeleteMessage(r.Context(), topic, sequenceID)
		}
		if opErr != nil {
			failed++
			continue
		}
		updated++
	}
	// 整批都被主题范围挡下时如实回 403：客户端据此降级为「仅本地已读」，而不是以为同步成功。
	if updated == 0 && failed == forbidden && forbidden > 0 {
		writeError(w, http.StatusForbidden, "forbidden", "令牌不能改写这些主题的已读状态")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"updated": updated, "failed": failed})
}

// handleExportMessages 按当前筛选导出 CSV 或 JSON。
func (s *Server) handleExportMessages(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	filter, err := parseMessageFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "csv"
	}
	items, err := s.store.ExportMessages(r.Context(), filter, 100000)
	if err != nil {
		s.logger.Error("导出消息失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "导出消息失败")
		return
	}
	filename := "chuanyan-messages-" + time.Now().Format("20060102-150405")
	switch format {
	case "json":
		views := make([]messageView, 0, len(items))
		for _, item := range items {
			views = append(views, toMessageView(item))
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.json"`)
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(views)
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.csv"`)
		w.Header().Set("Cache-Control", "no-store")
		writer := csv.NewWriter(w)
		_ = writer.Write([]string{"id", "topic", "time", "title", "message", "priority", "tags", "read", "pinned", "archived", "attachment_name", "attachment_url", "origin"})
		for _, item := range items {
			var attachmentName, attachmentURL string
			if item.Message.Attachment != nil {
				attachmentName = item.Message.Attachment.Name
				attachmentURL = item.Message.Attachment.URL
			}
			_ = writer.Write([]string{
				item.Message.ID, item.Message.Topic, strconv.FormatInt(item.Message.Time, 10),
				csvSafe(item.Message.Title), csvSafe(item.Message.Message),
				strconv.Itoa(item.Message.Priority), strings.Join(item.Message.Tags, ","),
				strconv.FormatBool(item.ReadAt != nil), strconv.FormatBool(item.Pinned), strconv.FormatBool(item.Archived),
				csvSafe(attachmentName), attachmentURL, item.OriginName,
			})
		}
		writer.Flush()
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "format 只能是 csv 或 json")
	}
}

// csvSafe 防止表格公式注入：以 = + - @ 开头的单元格加前缀单引号。
func csvSafe(value string) string {
	if value == "" {
		return value
	}
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	}
	return value
}

func (s *Server) handleCreateTopic(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var request struct {
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Description string `json:"description"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if !model.ValidTopicName(request.Name) {
		writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
		return
	}
	if utf8.RuneCountInString(request.DisplayName) > 120 || utf8.RuneCountInString(request.Description) > 2000 {
		writeError(w, http.StatusBadRequest, "invalid_request", "显示名称或说明过长")
		return
	}
	if err := s.message.CreateTopic(r.Context(), request.Name, request.DisplayName, request.Description); err != nil {
		if errors.Is(err, store.ErrExists) {
			writeError(w, http.StatusConflict, "conflict", "主题已存在")
			return
		}
		if errors.Is(err, message.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
			return
		}
		s.logger.Error("创建主题失败", "name", request.Name, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "创建主题失败")
		return
	}
	writeData(w, http.StatusCreated, map[string]any{"name": request.Name})
}

func (s *Server) handleDeleteTopicAdmin(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	name := r.PathValue("name")
	if !model.ValidTopicName(name) {
		writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
		return
	}
	count, err := s.message.DeleteTopic(r.Context(), name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "主题不存在")
			return
		}
		s.logger.Error("删除主题失败", "name", name, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "删除主题失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"deleted": true, "messages": count})
}

func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id := r.PathValue("id")
	if !model.ValidMessageID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "消息 ID 无效")
		return
	}
	detail, err := s.store.MessageDetailByID(r.Context(), id, s.cfg.RetentionSeconds)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		s.logger.Error("查询消息详情失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询消息详情失败")
		return
	}
	writeData(w, http.StatusOK, messageDetailView{
		messageView: toMessageView(detail.MessageListItem),
		Retention: retentionView{
			Mode:             detail.RetentionMode,
			Seconds:          detail.RetentionSeconds,
			EffectiveSeconds: detail.EffectiveRetention,
		},
	})
}

// messageTarget 把消息 ID 解析为主题与 sequence；失败时已写出错误响应。
func (s *Server) messageTarget(w http.ResponseWriter, r *http.Request, id string) (string, string, bool) {
	if !model.ValidMessageID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "消息 ID 无效")
		return "", "", false
	}
	topic, sequenceID, err := s.store.MessageTarget(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return "", "", false
		}
		s.logger.Error("解析消息目标失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "解析消息失败")
		return "", "", false
	}
	return topic, sequenceID, true
}

// canMarkRead 判断身份能否改写某主题的已读状态：管理员，或持有 subscribe 且主题在令牌范围内。
// 已读是消费侧动作，与"管理"无关；消息状态在服务端是全局一份，所以仍按主题授权。
func canMarkRead(identity *auth.Identity, topic string) bool {
	if identity == nil {
		return false
	}
	if identity.IsAdmin {
		return true
	}
	return identity.Can(auth.PermissionSubscribe) && identity.CanTopic(topic)
}

func (s *Server) handleSetMessageRead(w http.ResponseWriter, r *http.Request, identity *auth.Identity) {
	var request struct {
		Read *bool `json:"read"`
	}
	if err := decodeJSON(w, r, &request); err != nil || request.Read == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体必须包含 read 布尔值")
		return
	}
	id := r.PathValue("id")
	topic, sequenceID, ok := s.messageTarget(w, r, id)
	if !ok {
		return
	}
	if !canMarkRead(identity, topic) {
		writeError(w, http.StatusForbidden, "forbidden", "令牌不能改写该主题的已读状态")
		return
	}
	if _, err := s.message.SetRead(r.Context(), topic, sequenceID, *request.Read); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		s.logger.Error("更新已读状态失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "更新已读状态失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"id": id, "read": *request.Read})
}

func (s *Server) handleSetMessagePinned(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var request struct {
		Pinned *bool `json:"pinned"`
	}
	if err := decodeJSON(w, r, &request); err != nil || request.Pinned == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体必须包含 pinned 布尔值")
		return
	}
	id := r.PathValue("id")
	topic, sequenceID, ok := s.messageTarget(w, r, id)
	if !ok {
		return
	}
	if err := s.message.SetPinned(r.Context(), topic, sequenceID, *request.Pinned); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		s.logger.Error("更新钉住状态失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "更新钉住状态失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"id": id, "pinned": *request.Pinned})
}

func (s *Server) handleDeleteMessageAdmin(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id := r.PathValue("id")
	topic, sequenceID, ok := s.messageTarget(w, r, id)
	if !ok {
		return
	}
	if _, err := s.message.DeleteMessage(r.Context(), topic, sequenceID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		s.logger.Error("删除消息失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "删除消息失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}

func (s *Server) handleReadAll(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var request struct {
		Topic string `json:"topic"`
	}
	if err := decodeOptionalJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	if request.Topic != "" {
		if !model.ValidTopicName(request.Topic) {
			writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
			return
		}
		marked, err := s.message.MarkTopicRead(r.Context(), request.Topic)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "主题不存在")
				return
			}
			s.logger.Error("全部已读失败", "topic", request.Topic, "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "全部已读失败")
			return
		}
		writeData(w, http.StatusOK, map[string]any{"marked": marked})
		return
	}
	marked, err := s.message.MarkAllRead(r.Context())
	if err != nil {
		s.logger.Error("全部已读失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "全部已读失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"marked": marked})
}

func (s *Server) settingsView(ctx context.Context) (*settingsView, error) {
	retention, err := s.store.GlobalRetention(ctx, s.cfg.RetentionSeconds)
	if err != nil {
		return nil, err
	}
	return &settingsView{
		RetentionSeconds:        retention,
		MaxMessageBytes:         s.cfg.MaxMessageBytes,
		MaxAttachmentBytes:      s.cfg.MaxAttachmentBytes,
		MaxTotalAttachmentBytes: s.cfg.MaxTotalAttachmentBytes,
		CleanupIntervalSeconds:  int64(s.cfg.CleanupInterval.Seconds()),
		RetentionEditable:       true,
		EnvironmentControlled: []string{
			"max_message_bytes",
			"max_attachment_bytes",
			"max_total_attachment_bytes",
			"cleanup_interval_seconds",
		},
	}, nil
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	view, err := s.settingsView(r.Context())
	if err != nil {
		s.logger.Error("读取设置失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "读取设置失败")
		return
	}
	writeData(w, http.StatusOK, view)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var request struct {
		RetentionSeconds *int64 `json:"retention_seconds"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	if request.RetentionSeconds == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体必须包含 retention_seconds")
		return
	}
	if *request.RetentionSeconds < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "保留秒数不能为负数")
		return
	}
	updated, err := s.store.SetGlobalRetention(r.Context(), *request.RetentionSeconds, time.Now().Unix())
	if err != nil {
		s.logger.Error("更新设置失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "更新设置失败")
		return
	}
	view, err := s.settingsView(r.Context())
	if err != nil {
		s.logger.Error("读取设置失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "读取设置失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"settings": view, "updated_messages": updated})
}

// ruleRequest 是创建/更新规则的请求体；headers 为 nil 表示更新时保持不变。
type ruleRequest struct {
	Name          string             `json:"name"`
	Enabled       *bool              `json:"enabled"`
	SourcePattern string             `json:"source_pattern"`
	MinPriority   *int               `json:"min_priority"`
	RequiredTags  []string           `json:"required_tags"`
	ActionType    string             `json:"action_type"`
	TargetTopic   string             `json:"target_topic"`
	WebhookURL    string             `json:"webhook_url"`
	Method        string             `json:"method"`
	Headers       *map[string]string `json:"headers"`
	// SigningSecret 为 nil 表示更新时保持不变，空串表示清除。
	SigningSecret *string `json:"signing_secret"`
}

var ruleMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true}

func parseRuleRequest(request ruleRequest) (store.RuleInput, error) {
	input := store.RuleInput{
		Name:          strings.TrimSpace(request.Name),
		SourcePattern: strings.TrimSpace(request.SourcePattern),
		RequiredTags:  request.RequiredTags,
		ActionType:    strings.ToLower(strings.TrimSpace(request.ActionType)),
		TargetTopic:   strings.TrimSpace(request.TargetTopic),
		WebhookURL:    strings.TrimSpace(request.WebhookURL),
		Method:        strings.ToUpper(strings.TrimSpace(request.Method)),
	}
	input.Enabled = true
	if request.Enabled != nil {
		input.Enabled = *request.Enabled
	}
	input.MinPriority = 1
	if request.MinPriority != nil {
		input.MinPriority = *request.MinPriority
	}
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 64 {
		return input, errors.New("规则名称长度需在 1-64 个字符之间")
	}
	if !auth.ValidTopicPattern(input.SourcePattern) {
		return input, errors.New("来源主题匹配无效")
	}
	if input.MinPriority < 1 || input.MinPriority > 5 {
		return input, errors.New("最低优先级必须是 1-5")
	}
	if err := model.ValidateTags(input.RequiredTags); err != nil {
		return input, err
	}
	switch input.ActionType {
	case "webhook":
		if !model.ValidHTTPURL(input.WebhookURL) {
			return input, errors.New("Webhook 地址必须是绝对 http(s) URL")
		}
		if input.Method == "" {
			input.Method = http.MethodPost
		}
		if !ruleMethods[input.Method] {
			return input, errors.New("Webhook 方法只支持 GET/POST/PUT/PATCH/DELETE")
		}
		input.TargetTopic = ""
	case "apprise":
		// 复用 webhook_url 字段保存 Apprise API 地址。
		if !model.ValidHTTPURL(input.WebhookURL) {
			return input, errors.New("Apprise 地址必须是绝对 http(s) URL")
		}
		input.TargetTopic = ""
		input.Method = http.MethodPost
	case "topic":
		if !model.ValidTopicName(input.TargetTopic) {
			return input, errors.New("目标主题无效")
		}
		input.WebhookURL = ""
		input.Method = ""
	default:
		return input, errors.New("动作类型只能是 webhook、apprise 或 topic")
	}
	return input, nil
}

var (
	ruleHeaderNamePattern = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+\-.^_` + "`" + `|~]+$`)
	reservedRuleHeaders   = map[string]bool{
		"host":                 true,
		"content-length":       true,
		"transfer-encoding":    true,
		"connection":           true,
		"content-type":         true,
		"user-agent":           true,
		"idempotency-key":      true,
		"x-chuanyan-timestamp": true,
		"x-chuanyan-signature": true,
	}
)

// validateRuleHeaders 校验自定义请求头，阻止换行注入与保留头覆盖。
func validateRuleHeaders(headers map[string]string) error {
	if len(headers) > 20 {
		return errors.New("自定义请求头不能超过 20 个")
	}
	for key, value := range headers {
		if key == "" || len(key) > 64 || !ruleHeaderNamePattern.MatchString(key) {
			return fmt.Errorf("请求头名称无效: %q", key)
		}
		if reservedRuleHeaders[strings.ToLower(key)] {
			return fmt.Errorf("请求头 %s 不允许自定义", key)
		}
		if len(value) > 1024 || !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("请求头 %s 的值无效", key)
		}
	}
	return nil
}

// validateSigningSecret 校验 HMAC 密钥长度与字符，防止空密钥与不可见控制字符。
func validateSigningSecret(secret string) error {
	length := utf8.RuneCountInString(secret)
	if length < 16 || length > 256 {
		return errors.New("签名密钥长度需在 16-256 个字符之间")
	}
	if !utf8.ValidString(secret) || strings.ContainsFunc(secret, func(r rune) bool {
		return r < 0x20 || r == 0x7f
	}) {
		return errors.New("签名密钥不能包含控制字符")
	}
	return nil
}

// ruleInput 在基础校验之后把请求头与签名密钥加密写入存储字段。
func (s *Server) ruleInput(request ruleRequest) (store.RuleInput, error) {
	input, err := parseRuleRequest(request)
	if err != nil {
		return input, err
	}
	if input.ActionType == "topic" {
		if request.Headers != nil && len(*request.Headers) > 0 {
			return input, errors.New("主题转发不支持自定义请求头")
		}
		if request.SigningSecret != nil && *request.SigningSecret != "" {
			return input, errors.New("主题转发不支持签名密钥")
		}
		empty := ""
		input.HeadersEnc = &empty
		input.SigningSecretEnc = &empty
		return input, nil
	}
	if input.ActionType == "apprise" && request.SigningSecret != nil && *request.SigningSecret != "" {
		return input, errors.New("Apprise 动作不支持签名密钥")
	}
	if input.ActionType == "apprise" {
		// Apprise 动作允许自定义请求头（用于目标端认证），但不支持签名密钥。
		empty := ""
		input.SigningSecretEnc = &empty
	} else if request.SigningSecret != nil && *request.SigningSecret != "" {
		if err := validateSigningSecret(*request.SigningSecret); err != nil {
			return input, err
		}
		if s.cipher == nil {
			return input, errors.New("当前实例未启用签名密钥加密")
		}
		encrypted, err := s.cipher.Encrypt(*request.SigningSecret)
		if err != nil {
			return input, errors.New("加密签名密钥失败")
		}
		input.SigningSecretEnc = &encrypted
	} else if request.SigningSecret != nil {
		empty := ""
		input.SigningSecretEnc = &empty
	}
	if request.Headers == nil {
		return input, nil
	}
	headers := *request.Headers
	if len(headers) == 0 {
		empty := ""
		input.HeadersEnc = &empty
		return input, nil
	}
	if s.cipher == nil {
		return input, errors.New("当前实例未启用请求头加密")
	}
	if err := validateRuleHeaders(headers); err != nil {
		return input, err
	}
	encoded, err := json.Marshal(headers)
	if err != nil {
		return input, errors.New("序列化请求头失败")
	}
	encrypted, err := s.cipher.Encrypt(string(encoded))
	if err != nil {
		return input, errors.New("加密请求头失败")
	}
	input.HeadersEnc = &encrypted
	return input, nil
}

// ruleView 返回可公开的规则视图；请求头只暴露名称与固定掩码。
func (s *Server) ruleView(ctx context.Context, rule store.Rule) ruleView {
	view := toRuleView(rule)
	if !rule.HasHeaders || s.cipher == nil {
		return view
	}
	encoded, err := s.store.RuleHeadersEnc(ctx, rule.ID)
	if err != nil {
		s.logger.Error("读取规则请求头失败", "rule_id", rule.ID, "err", err)
		return view
	}
	return s.maskRuleHeaders(view, rule.ID, encoded)
}

// maskRuleHeaders 解密请求头后只回显键名与掩码。
func (s *Server) maskRuleHeaders(view ruleView, ruleID int64, encoded string) ruleView {
	if encoded == "" || s.cipher == nil {
		return view
	}
	plaintext, err := s.cipher.Decrypt(encoded)
	if err != nil {
		s.logger.Error("解密规则请求头失败", "rule_id", ruleID, "err", err)
		return view
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(plaintext), &headers); err != nil {
		s.logger.Error("解析规则请求头失败", "rule_id", ruleID, "err", err)
		return view
	}
	mask := make(map[string]string, len(headers))
	for key := range headers {
		mask[key] = "******"
	}
	view.Headers = mask
	return view
}

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	rules, err := s.store.ListRules(r.Context())
	if err != nil {
		s.logger.Error("查询规则列表失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询规则列表失败")
		return
	}
	ids := make([]int64, 0, len(rules))
	for _, rule := range rules {
		if rule.HasHeaders && s.cipher != nil {
			ids = append(ids, rule.ID)
		}
	}
	encrypted := map[int64]string{}
	if len(ids) > 0 {
		var err error
		encrypted, err = s.store.RuleHeadersEncMany(r.Context(), ids)
		if err != nil {
			s.logger.Error("批量读取规则请求头失败", "err", err)
			encrypted = map[int64]string{}
		}
	}
	views := make([]ruleView, 0, len(rules))
	for _, rule := range rules {
		view := toRuleView(rule)
		if encoded, ok := encrypted[rule.ID]; ok {
			view = s.maskRuleHeaders(view, rule.ID, encoded)
		}
		views = append(views, view)
	}
	writeData(w, http.StatusOK, map[string]any{"rules": views})
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var request ruleRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	input, err := s.ruleInput(request)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	id, err := s.store.CreateRule(r.Context(), input, time.Now().Unix())
	if err != nil {
		s.logger.Error("创建规则失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "创建规则失败")
		return
	}
	rule, err := s.store.GetRule(r.Context(), id)
	if err != nil {
		s.logger.Error("查询规则失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询规则失败")
		return
	}
	writeData(w, http.StatusCreated, s.ruleView(r.Context(), *rule))
}

func (s *Server) handleGetRule(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id, ok := ruleID(w, r)
	if !ok {
		return
	}
	rule, err := s.store.GetRule(r.Context(), id)
	if err != nil {
		s.ruleError(w, err, "查询规则失败")
		return
	}
	writeData(w, http.StatusOK, s.ruleView(r.Context(), *rule))
}

func (s *Server) handleUpdateRule(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id, ok := ruleID(w, r)
	if !ok {
		return
	}
	var request ruleRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	input, err := s.ruleInput(request)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := s.store.UpdateRule(r.Context(), id, input, time.Now().Unix()); err != nil {
		s.ruleError(w, err, "更新规则失败")
		return
	}
	rule, err := s.store.GetRule(r.Context(), id)
	if err != nil {
		s.ruleError(w, err, "查询规则失败")
		return
	}
	writeData(w, http.StatusOK, s.ruleView(r.Context(), *rule))
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id, ok := ruleID(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteRule(r.Context(), id); err != nil {
		s.ruleError(w, err, "删除规则失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) ruleError(w http.ResponseWriter, err error, message string) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "规则不存在")
		return
	}
	s.logger.Error(message, "err", err)
	writeError(w, http.StatusInternalServerError, "internal_error", message)
}

func ruleID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "规则 ID 无效")
		return 0, false
	}
	return id, true
}

// ruleTestMatchRequest 是规则匹配测试的候选消息。
type ruleTestMatchRequest struct {
	Topic       string   `json:"topic"`
	Priority    *int     `json:"priority"`
	Tags        []string `json:"tags"`
	BridgeDepth *int     `json:"bridge_depth"`
	BridgePath  []int64  `json:"bridge_path"`
}

func (s *Server) handleTestRuleMatch(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id, ok := ruleID(w, r)
	if !ok {
		return
	}
	var request ruleTestMatchRequest
	if err := decodeOptionalJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	if !model.ValidTopicName(request.Topic) {
		writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
		return
	}
	priority := 3
	if request.Priority != nil {
		priority = *request.Priority
		if priority < 1 || priority > 5 {
			writeError(w, http.StatusBadRequest, "invalid_request", "优先级必须是 1-5")
			return
		}
	}
	if err := model.ValidateTags(request.Tags); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	depth := 0
	if request.BridgeDepth != nil {
		depth = *request.BridgeDepth
		if depth < 0 || depth > bridge.MaxDepth {
			writeError(w, http.StatusBadRequest, "invalid_request", "桥接深度无效")
			return
		}
	}
	if len(request.BridgePath) > 32 {
		writeError(w, http.StatusBadRequest, "invalid_request", "桥接路径过长")
		return
	}
	for _, value := range request.BridgePath {
		if value <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "桥接路径包含无效规则 ID")
			return
		}
	}
	rule, err := s.store.GetRule(r.Context(), id)
	if err != nil {
		s.ruleError(w, err, "查询规则失败")
		return
	}
	matched, reason := bridge.Matches(*rule, bridge.Candidate{
		Topic:       request.Topic,
		Priority:    priority,
		Tags:        request.Tags,
		BridgeDepth: depth,
		BridgePath:  request.BridgePath,
	})
	writeData(w, http.StatusOK, map[string]any{
		"rule_id": rule.ID,
		"matched": matched,
		"reason":  reason,
	})
}

func (s *Server) handleTestRuleTarget(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id, ok := ruleID(w, r)
	if !ok {
		return
	}
	rule, err := s.store.GetRule(r.Context(), id)
	if err != nil {
		s.ruleError(w, err, "查询规则失败")
		return
	}
	if s.bridge == nil {
		writeError(w, http.StatusServiceUnavailable, "bridge_unavailable", "规则执行器未启用")
		return
	}
	result := s.bridge.TestTarget(r.Context(), *rule)
	writeData(w, http.StatusOK, struct {
		RuleID     int64  `json:"rule_id"`
		ActionType string `json:"action_type"`
		Success    bool   `json:"success"`
		StatusCode int    `json:"status_code,omitempty"`
		Error      string `json:"error,omitempty"`
	}{
		RuleID:     rule.ID,
		ActionType: rule.ActionType,
		Success:    result.Success,
		StatusCode: result.StatusCode,
		Error:      result.Error,
	})
}

func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	query := r.URL.Query()
	filter := store.DeliveryFilter{Status: strings.TrimSpace(query.Get("status"))}
	switch filter.Status {
	case "", "pending", "retry", "success", "dead":
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "投递状态无效")
		return
	}
	if raw := strings.TrimSpace(query.Get("rule_id")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "规则 ID 无效")
			return
		}
		filter.RuleID = value
	}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 200 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 必须是 1-200")
			return
		}
		filter.Limit = value
	}
	deliveries, err := s.store.ListDeliveries(r.Context(), filter)
	if err != nil {
		s.logger.Error("查询投递记录失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询投递记录失败")
		return
	}
	views := make([]deliveryView, 0, len(deliveries))
	for _, delivery := range deliveries {
		views = append(views, toDeliveryView(delivery))
	}
	writeData(w, http.StatusOK, map[string]any{"deliveries": views})
}

func (s *Server) handleRetryDelivery(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "投递 ID 无效")
		return
	}
	if err := s.store.RetryDelivery(r.Context(), id, time.Now().Unix()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "投递记录不存在")
			return
		}
		s.logger.Error("重置投递记录失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "重试投递失败")
		return
	}
	if s.bridge != nil {
		if err := s.bridge.RetryNow(r.Context(), id); err != nil {
			s.logger.Warn("投递已重置，等待定时扫描", "id", id, "err", err)
		}
	}
	writeData(w, http.StatusOK, map[string]any{"id": id, "status": "pending"})
}

// decodeOptionalJSON 允许空请求体，其它情况与 decodeJSON 一样严格。
func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if decoder.More() {
		return errors.New("请求体包含多余内容")
	}
	return nil
}
