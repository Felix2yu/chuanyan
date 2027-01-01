package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// 中枢面：面向应用令牌的事件/状态读写与订阅。与 Apprise 投递入口分开，
// 避免把「应用间通信」塞进为文本通知设计的契约。

const hubProtocolVersion = "1"

// hubProgress 记录每个主题各订阅连接最后送达的序号，用于估算消费滞后。
type hubProgress struct {
	mu   sync.Mutex
	last map[string]map[string]int64
}

func newHubProgress() *hubProgress {
	return &hubProgress{last: make(map[string]map[string]int64)}
}

func (p *hubProgress) start(topic, conn string, seq int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last[topic] == nil {
		p.last[topic] = make(map[string]int64)
	}
	p.last[topic][conn] = seq
}

func (p *hubProgress) advance(topic, conn string, seq int64) {
	if seq <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last[topic] != nil {
		p.last[topic][conn] = seq
	}
}

func (p *hubProgress) done(topic, conn string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last[topic] != nil {
		delete(p.last[topic], conn)
		if len(p.last[topic]) == 0 {
			delete(p.last, topic)
		}
	}
}

// min 返回该主题所有活跃订阅中最小（最落后）的序号。
func (p *hubProgress) min(topic string) (int64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	conns := p.last[topic]
	if len(conns) == 0 {
		return 0, false
	}
	var minSeq int64
	first := true
	for _, seq := range conns {
		if first || seq < minSeq {
			minSeq = seq
			first = false
		}
	}
	return minSeq, true
}

type hubTopicStats struct {
	Topic             string `json:"topic"`
	Messages          int64  `json:"messages"`
	Unread            int64  `json:"unread"`
	Subscribers       int    `json:"subscribers"`
	LastSeq           int64  `json:"last_seq"`
	DeliveredSeq      int64  `json:"delivered_seq"`
	Lag               int64  `json:"lag"`
	PublishedLastHour int64  `json:"published_last_hour"`
	PublishedLastDay  int64  `json:"published_last_day"`
}

// handleHubStats 汇总中枢的订阅数、最新序号与消费滞后。
func (s *Server) handleHubStats(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	topics, err := s.store.ListTopics(r.Context(), s.cfg.RetentionSeconds)
	if err != nil {
		s.logger.Error("统计中枢主题失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "统计失败")
		return
	}
	now := time.Now().Unix()
	hour, err := s.store.PublishActivity(r.Context(), now-3600)
	if err != nil {
		hour = map[string]int64{}
	}
	day, err := s.store.PublishActivity(r.Context(), now-86400)
	if err != nil {
		day = map[string]int64{}
	}
	views := make([]hubTopicStats, 0, len(topics))
	for _, topic := range topics {
		lastSeq, seqErr := s.store.LatestSeq(r.Context(), topic.Name)
		if seqErr != nil {
			lastSeq = 0
		}
		delivered := lastSeq
		if minSeq, ok := s.hubProgress.min(topic.Name); ok {
			delivered = minSeq
		}
		lag := lastSeq - delivered
		if lag < 0 {
			lag = 0
		}
		views = append(views, hubTopicStats{
			Topic:             topic.Name,
			Messages:          topic.MessageCount,
			Unread:            topic.UnreadCount,
			Subscribers:       s.hub.TopicCount(topic.Name),
			LastSeq:           lastSeq,
			DeliveredSeq:      delivered,
			Lag:               lag,
			PublishedLastHour: hour[topic.Name],
			PublishedLastDay:  day[topic.Name],
		})
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, map[string]any{
		"topics":       views,
		"subscribers":  s.hub.Count(),
		"generated_at": now,
	})
}

type hubAppView struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	Permissions     []string `json:"permissions"`
	Patterns        []string `json:"topic_patterns"`
	Revoked         bool     `json:"revoked"`
	LastUsedAt      *int64   `json:"last_used_at,omitempty"`
	Published       int64    `json:"published"`
	LastPublishedAt int64    `json:"last_published_at,omitempty"`
	Topics          []string `json:"topics"`
}

// handleHubApps 从令牌与主题约定推导已知生产者/消费者。
func (s *Server) handleHubApps(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	tokens, err := s.store.ListTokens(r.Context())
	if err != nil {
		s.logger.Error("查询应用注册表失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询应用失败")
		return
	}
	topicNames, err := s.store.TopicNames(r.Context())
	if err != nil {
		s.logger.Error("查询主题失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询主题失败")
		return
	}
	activity, err := s.store.TokenActivity(r.Context())
	if err != nil {
		activity = map[int64]store.TokenPublishActivity{}
	}
	apps := make([]hubAppView, 0, len(tokens))
	for _, token := range tokens {
		topics := make([]string, 0, 4)
		for _, name := range topicNames {
			if auth.TopicMatches(token.TopicPatterns, name) {
				topics = append(topics, name)
			}
		}
		published := activity[token.ID]
		apps = append(apps, hubAppView{
			ID:              token.ID,
			Name:            token.Name,
			Permissions:     token.Permissions,
			Patterns:        token.TopicPatterns,
			Revoked:         token.RevokedAt != nil,
			LastUsedAt:      token.LastUsedAt,
			Published:       published.Count,
			LastPublishedAt: published.LastAt,
			Topics:          topics,
		})
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, map[string]any{"apps": apps})
}

type hubPublishRequest struct {
	Kind           string          `json:"kind"`
	Key            string          `json:"key"`
	Title          string          `json:"title"`
	Message        string          `json:"message"`
	Payload        json.RawMessage `json:"payload"`
	CorrelationID  string          `json:"correlation_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Priority       *int            `json:"priority"`
	Tags           []string        `json:"tags"`
	Click          string          `json:"click"`
}

func (s *Server) hubAuthorize(w http.ResponseWriter, r *http.Request, permission, topic string) (*auth.Identity, bool) {
	identity, ok := s.hubAuthed(w, r, permission)
	if !ok {
		return nil, false
	}
	if !identity.CanTopic(topic) {
		writeError(w, http.StatusForbidden, "forbidden", "令牌不能访问该主题或缺少权限")
		return nil, false
	}
	return identity, true
}

// hubAuthed 解析应用令牌并校验操作权限；不涉及具体主题时使用。
func (s *Server) hubAuthed(w http.ResponseWriter, r *http.Request, permission string) (*auth.Identity, bool) {
	identity, err := s.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "需要有效的应用令牌")
		return nil, false
	}
	if !identity.Can(permission) {
		writeError(w, http.StatusForbidden, "forbidden", "令牌缺少所需权限")
		return nil, false
	}
	return identity, true
}

// handleHubTopics 列出令牌主题范围内的主题，供消费端发现可订阅的主题。
func (s *Server) handleHubTopics(w http.ResponseWriter, r *http.Request) {
	identity, ok := s.hubAuthed(w, r, auth.PermissionSubscribe)
	if !ok {
		return
	}
	topics, err := s.store.ListTopics(r.Context(), s.cfg.RetentionSeconds)
	if err != nil {
		s.logger.Error("查询中枢主题列表失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询主题列表失败")
		return
	}
	views := make([]topicView, 0, len(topics))
	for _, topic := range topics {
		if identity.CanTopic(topic.Name) {
			views = append(views, toTopicView(topic))
		}
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, map[string]any{"topics": views})
}

// handleHubSearch 在令牌主题范围内搜索消息，按消息时间倒序返回。
func (s *Server) handleHubSearch(w http.ResponseWriter, r *http.Request) {
	identity, ok := s.hubAuthed(w, r, auth.PermissionSubscribe)
	if !ok {
		return
	}
	query := r.URL.Query()
	topic := strings.TrimSpace(query.Get("topic"))
	if topic != "" {
		if !model.ValidTopicName(topic) {
			writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
			return
		}
		if !identity.CanTopic(topic) {
			writeError(w, http.StatusForbidden, "forbidden", "令牌不能访问该主题或缺少权限")
			return
		}
	}
	keyword := strings.TrimSpace(query.Get("q"))
	if len(keyword) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_request", "搜索关键词不能超过 200 字节")
		return
	}
	limit := 50
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 200 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 必须在 1-200 之间")
			return
		}
		limit = value
	}
	filter := store.MessageFilter{Topic: topic, Query: keyword, Limit: limit}
	if !identity.IsAdmin {
		names, err := s.store.TopicNames(r.Context())
		if err != nil {
			s.logger.Error("查询主题名失败", "err", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "查询主题失败")
			return
		}
		allowed := make([]string, 0, len(names))
		for _, name := range names {
			if identity.CanTopic(name) {
				allowed = append(allowed, name)
			}
		}
		filter.Topics = allowed
	}
	page, err := s.store.QueryMessages(r.Context(), filter)
	if err != nil {
		s.logger.Error("中枢搜索消息失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "搜索消息失败")
		return
	}
	views := make([]messageView, 0, len(page.Items))
	for _, item := range page.Items {
		views = append(views, toMessageView(item))
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, map[string]any{"messages": views})
}

// handleHubDeleteMessage 允许消费端令牌删除其主题范围内的消息。
func (s *Server) handleHubDeleteMessage(w http.ResponseWriter, r *http.Request) {
	topic, ok := hubTopic(w, r)
	if !ok {
		return
	}
	if _, ok := s.hubAuthorize(w, r, auth.PermissionSubscribe, topic); !ok {
		return
	}
	id := r.PathValue("id")
	if !model.ValidMessageID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "消息 ID 无效")
		return
	}
	actualTopic, sequenceID, err := s.store.MessageTarget(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		s.logger.Error("解析消息目标失败", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "解析消息失败")
		return
	}
	if actualTopic != topic {
		writeError(w, http.StatusNotFound, "not_found", "消息不存在")
		return
	}
	if _, err := s.message.DeleteMessage(r.Context(), topic, sequenceID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		s.logger.Error("中枢删除消息失败", "topic", topic, "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "删除消息失败")
		return
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}

func hubTopic(w http.ResponseWriter, r *http.Request) (string, bool) {
	topic := strings.TrimSpace(r.PathValue("topic"))
	if !model.ValidTopicName(topic) {
		writeError(w, http.StatusBadRequest, "invalid_request", "主题名无效")
		return "", false
	}
	return topic, true
}

// handleHubPublish 发布事件、状态、命令或回执。
func (s *Server) handleHubPublish(w http.ResponseWriter, r *http.Request) {
	topic, ok := hubTopic(w, r)
	if !ok {
		return
	}
	identity, ok := s.hubAuthorize(w, r, auth.PermissionPublish, topic)
	if !ok {
		return
	}
	var request hubPublishRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	kind := strings.TrimSpace(request.Kind)
	if kind == "" {
		kind = model.KindEvent
	}
	if !model.ValidKind(kind) {
		writeError(w, http.StatusBadRequest, "invalid_request", "kind 必须是 event、state、command 或 result")
		return
	}
	body := strings.TrimSpace(request.Message)
	contentType := ""
	if len(request.Payload) > 0 && string(request.Payload) != "null" {
		if body != "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "message 与 payload 只能选一个")
			return
		}
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, request.Payload); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "payload 不是合法 JSON")
			return
		}
		body = compacted.String()
		contentType = model.ContentTypeJSON
	}
	if int64(len(body)) > s.cfg.MaxMessageBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "正文超过大小限制")
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		idempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	}
	priority := 3
	if request.Priority != nil {
		priority = *request.Priority
	}
	result, err := s.message.Publish(r.Context(), message.PublishInput{
		Topic:          topic,
		Title:          request.Title,
		Message:        body,
		Priority:       priority,
		Tags:           request.Tags,
		Click:          request.Click,
		ContentType:    contentType,
		Kind:           kind,
		Key:            strings.TrimSpace(request.Key),
		CorrelationID:  strings.TrimSpace(request.CorrelationID),
		IdempotencyKey: idempotencyKey,
		Cacheable:      true,
		OriginTokenID:  identity.TokenID,
	})
	if err != nil {
		if errors.Is(err, message.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		s.logger.Error("中枢发布失败", "topic", topic, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "发布消息失败")
		return
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, toMessageView(store.MessageListItem{Message: result}))
}

// handleHubMessages 返回 seq > after 且消息时间 >= since_time 的消息，按时间顺序，用于拉取与补拉。
func (s *Server) handleHubMessages(w http.ResponseWriter, r *http.Request) {
	topic, ok := hubTopic(w, r)
	if !ok {
		return
	}
	if _, ok := s.hubAuthorize(w, r, auth.PermissionSubscribe, topic); !ok {
		return
	}
	after := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("after")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "after 必须是非负整数")
			return
		}
		after = value
	}
	// since_time 是 Unix 秒级时间过滤（与 /events?since=<seq> 的序号语义不同）；
	// 与 after 同时给出时取交集，便于按时间窗口补拉后再按序号续页。
	sinceTime := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("since_time")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "since_time 必须是非负整数")
			return
		}
		sinceTime = value
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 1000 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 必须在 1-1000 之间")
			return
		}
		limit = value
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind != "" && !model.ValidKind(kind) {
		writeError(w, http.StatusBadRequest, "invalid_request", "kind 无效")
		return
	}
	items, err := s.store.HubMessages(r.Context(), topic, after, sinceTime, kind, limit)
	if err != nil {
		s.logger.Error("查询中枢消息失败", "topic", topic, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询消息失败")
		return
	}
	views := make([]messageView, 0, len(items))
	next := after
	for _, item := range items {
		views = append(views, toMessageView(item))
		next = item.Seq
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, map[string]any{"messages": views, "next": next})
}

// handleHubStates 返回主题下全部状态槽位的最新值。
func (s *Server) handleHubStates(w http.ResponseWriter, r *http.Request) {
	topic, ok := hubTopic(w, r)
	if !ok {
		return
	}
	if _, ok := s.hubAuthorize(w, r, auth.PermissionSubscribe, topic); !ok {
		return
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 1000 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 必须在 1-1000 之间")
			return
		}
		limit = value
	}
	items, err := s.store.HubStates(r.Context(), topic, limit)
	if err != nil {
		s.logger.Error("查询状态快照失败", "topic", topic, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询状态失败")
		return
	}
	views := make([]messageView, 0, len(items))
	for _, item := range items {
		views = append(views, toMessageView(item))
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, map[string]any{"states": views, "count": len(views)})
}

// handleHubState 返回某个状态槽位的最新值。
func (s *Server) handleHubState(w http.ResponseWriter, r *http.Request) {
	topic, ok := hubTopic(w, r)
	if !ok {
		return
	}
	if _, ok := s.hubAuthorize(w, r, auth.PermissionSubscribe, topic); !ok {
		return
	}
	key := strings.TrimSpace(r.PathValue("key"))
	if !model.ValidSequenceID(key) {
		writeError(w, http.StatusBadRequest, "invalid_request", "状态键无效")
		return
	}
	current, err := s.store.CurrentMessageBySequence(r.Context(), topic, key)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "状态槽位不存在")
			return
		}
		s.logger.Error("查询状态失败", "topic", topic, "key", key, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询状态失败")
		return
	}
	if current.Message.Kind != model.KindState {
		writeError(w, http.StatusNotFound, "not_found", "该键不是状态槽位")
		return
	}
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	writeData(w, http.StatusOK, toMessageView(store.MessageListItem{
		Message: current.Message,
		ReadAt:  current.ReadAt,
		Pinned:  current.Pinned,
	}))
}

// handleHubEvents 提供机器订阅：先按 since/Last-Event-ID 回放，再推送实时事件。
func (s *Server) handleHubEvents(w http.ResponseWriter, r *http.Request) {
	topic, ok := hubTopic(w, r)
	if !ok {
		return
	}
	if _, ok := s.hubAuthorize(w, r, auth.PermissionSubscribe, topic); !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal_error", "当前连接不支持流式响应")
		return
	}

	// 不带 since/Last-Event-ID 时只推实时；since=0 才从最早开始回放。
	since := int64(0)
	replay := false
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "since 必须是非负整数")
			return
		}
		since = value
		replay = true
	}
	if lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastID != "" {
		if seq, err := s.store.MessageSeqByID(r.Context(), lastID); err == nil {
			since = seq
			replay = true
		}
	}

	sub := s.hub.Subscribe([]string{topic})
	defer sub.Close()
	connID := fmt.Sprintf("c%d", atomic.AddInt64(&s.hubConnSeq, 1))
	startSeq := int64(0)
	if replay {
		startSeq = since
	}
	s.hubProgress.start(topic, connID, startSeq)
	defer s.hubProgress.done(topic, connID)

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("X-Chuanyan-Protocol", hubProtocolVersion)
	controller := http.NewResponseController(w)
	refreshDeadline := func() {
		_ = controller.SetWriteDeadline(time.Now().Add(35 * time.Second))
	}
	refreshDeadline()
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, "event: open\ndata: {\"protocol\":1}\n\n")
	flusher.Flush()

	writeMessage := func(payload any, id string, seq int64) bool {
		data, err := json.Marshal(payload)
		if err != nil {
			return true
		}
		refreshDeadline()
		if id != "" {
			if _, err := fmt.Fprintf(w, "id: %s\nevent: message\ndata: %s\n\n", id, data); err != nil {
				return false
			}
		} else if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		if seq > 0 {
			s.hubProgress.advance(topic, connID, seq)
		}
		return true
	}

	if replay {
		items, err := s.store.HubMessages(r.Context(), topic, since, 0, "", 1000)
		if err == nil {
			for _, item := range items {
				wire := item.Message.ForJSON()
				wire.Seq = item.Seq
				if !writeMessage(wire, item.Message.ID, item.Seq) {
					return
				}
			}
		}
	}

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case msg, ok := <-sub.Messages():
			if !ok {
				return
			}
			// 普通消息与状态控制事件都要推：控制事件自带语义（已读 / 取消已读 / 钉住 /
			// 归档 / 删除），订阅端据此就地更新，不必回查。历史 `/messages` 只含普通消息，
			// 所以这些事件只存在于实时流里。
			if msg.Event == model.EventMessage {
				if !writeMessage(msg.ForJSON(), msg.ID, msg.Seq) {
					return
				}
				continue
			}
			if msg.IsControl() {
				// 控制事件没有中枢序号（它是广播，不是可续传的消息），不能推进消费进度。
				if !writeMessage(msg.ForJSON(), "", 0) {
					return
				}
			}
		case <-ticker.C:
			refreshDeadline()
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}
