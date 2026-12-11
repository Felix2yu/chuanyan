package ntfy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// streamFormat 是 ntfy 订阅输出格式。
type streamFormat int

const (
	formatJSON streamFormat = iota
	formatSSE
	formatRaw
	formatWebSocket
)

const (
	replayLimit       = 1024
	defaultKeepalive  = 45 * time.Second
	websocketReadSize = 1024
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

// sinceSpec 描述订阅回放起点。
type sinceSpec struct {
	kind sinceKind
	when int64
	id   string
}

type sinceKind int

const (
	sinceAll sinceKind = iota
	sinceNone
	sinceLatest
	sinceTime
	sinceID
)

// handleSubscribe 返回指定格式的订阅处理函数。
func (h *Handler) handleSubscribe(format streamFormat) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.serveSubscription(w, r, format)
	}
}

func (h *Handler) serveSubscription(w http.ResponseWriter, r *http.Request, format streamFormat) {
	topics, err := parseTopics(r.PathValue("topic"))
	if err != nil {
		h.fail(w, err)
		return
	}
	applyQueryToken(r)
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		writeNtfyError(w, http.StatusUnauthorized, codeUnauthorized, "unauthorized")
		return
	}
	if !identity.Can(auth.PermissionSubscribe) {
		writeNtfyError(w, http.StatusForbidden, codeForbidden, "forbidden")
		return
	}
	for _, topic := range topics {
		if !identity.CanTopic(topic) {
			writeNtfyError(w, http.StatusForbidden, codeForbidden, "forbidden")
			return
		}
	}
	now := time.Now().Unix()
	spec := parseSince(r.URL.Query().Get("since"), now)
	poll := model.ParseBool(r.URL.Query().Get("poll"))

	if format == formatWebSocket {
		h.serveWebSocket(w, r, topics, spec, poll)
		return
	}
	writer, ok := newHTTPSubWriter(w, format)
	if !ok {
		writeNtfyError(w, http.StatusInternalServerError, codeInternalError, "streaming is not supported")
		return
	}
	h.streamEvents(r.Context(), writer, topics, spec, poll, nil)
}

func (h *Handler) serveWebSocket(w http.ResponseWriter, r *http.Request, topics []string, spec sinceSpec, poll bool) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.logger.Error("升级 WebSocket 失败", "err", err)
		return
	}
	writer := &wsSubWriter{conn: conn}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		defer conn.Close()
		conn.SetReadLimit(websocketReadSize)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	h.streamEvents(r.Context(), writer, topics, spec, poll, closed)
}

// streamEvents 先回放历史再衔接实时事件，按消息 ID 去重。
func (h *Handler) streamEvents(ctx context.Context, writer subWriter, topics []string, spec sinceSpec, poll bool, extraDone <-chan struct{}) {
	defer writer.Close()
	sub := h.hub.Subscribe(topics)
	defer sub.Close()

	now := time.Now().Unix()
	if err := writer.Open(now, topics); err != nil {
		return
	}
	writer.Flush()

	seen := make(map[string]struct{})
	replayed, err := h.replay(ctx, topics, spec)
	if err != nil {
		h.logger.Error("订阅回放失败", "topics", strings.Join(topics, ","), "err", err)
		return
	}
	for _, stored := range replayed {
		seen[stored.Message.ID] = struct{}{}
		if err := writer.Message(stored.Message.ForJSON()); err != nil {
			return
		}
	}
	writer.Flush()
	if poll {
		return
	}

	// 先清空订阅建立到回放完成之间缓冲的事件，避免与回放重复。
	for {
		select {
		case msg, ok := <-sub.Messages():
			if !ok {
				return
			}
			if _, duplicate := seen[msg.ID]; duplicate {
				continue
			}
			seen[msg.ID] = struct{}{}
			if err := writer.Message(msg.ForJSON()); err != nil {
				return
			}
		default:
			goto live
		}
	}

live:
	// 回放完成后不再需要去重集合：实时事件 ID 不会与已回放消息重复。
	seen = nil
	keepalive := h.subscribeKeepalive
	if keepalive <= 0 {
		keepalive = defaultKeepalive
	}
	ticker := time.NewTicker(keepalive)
	defer ticker.Stop()
	for {
		select {
		case msg, ok := <-sub.Messages():
			if !ok {
				return
			}
			if _, duplicate := seen[msg.ID]; duplicate {
				continue
			}
			if err := writer.Message(msg.ForJSON()); err != nil {
				return
			}
			writer.Flush()
		case <-ticker.C:
			if err := writer.Keepalive(); err != nil {
				return
			}
			writer.Flush()
		case <-extraDone:
			return
		case <-ctx.Done():
			return
		}
	}
}

// replay 按 since 规则回放各主题的当前投影，合并后按时间与序号升序。
func (h *Handler) replay(ctx context.Context, topics []string, spec sinceSpec) ([]store.StoredMessage, error) {
	var result []store.StoredMessage
	for _, topic := range topics {
		switch spec.kind {
		case sinceNone:
			continue
		case sinceLatest:
			msg, err := h.store.LatestSubscriptionMessage(ctx, topic)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			result = append(result, *msg)
		case sinceAll:
			messages, err := h.store.SubscriptionMessages(ctx, topic, -1, 0, replayLimit)
			if err != nil {
				return nil, err
			}
			result = append(result, messages...)
		case sinceTime:
			messages, err := h.store.SubscriptionMessages(ctx, topic, spec.when, 0, replayLimit)
			if err != nil {
				return nil, err
			}
			result = append(result, messages...)
		case sinceID:
			seq, when, err := h.store.MessageSeqByID(ctx, topic, spec.id)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			messages, err := h.store.SubscriptionMessages(ctx, topic, when, seq, replayLimit)
			if err != nil {
				return nil, err
			}
			result = append(result, messages...)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Message.Time != result[j].Message.Time {
			return result[i].Message.Time < result[j].Message.Time
		}
		return result[i].Seq < result[j].Seq
	})
	return result, nil
}

// parseTopics 解析逗号分隔的多主题并逐个校验。
func parseTopics(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	topics := make([]string, 0, len(parts))
	for _, part := range parts {
		topic := strings.TrimSpace(part)
		if !model.ValidTopicName(topic) {
			return nil, newPublishError(http.StatusBadRequest, codeTopicInvalid, "invalid request: topic invalid")
		}
		topics = append(topics, topic)
	}
	return topics, nil
}

// parseSince 解析 since=all|latest|none|时长|Unix|消息 ID。
func parseSince(raw string, now int64) sinceSpec {
	value := strings.TrimSpace(raw)
	switch strings.ToLower(value) {
	case "", "all":
		return sinceSpec{kind: sinceAll}
	case "none":
		return sinceSpec{kind: sinceNone}
	case "latest":
		return sinceSpec{kind: sinceLatest}
	}
	if duration, err := time.ParseDuration(value); err == nil {
		return sinceSpec{kind: sinceTime, when: now - int64(duration.Seconds())}
	}
	if unix, err := strconv.ParseInt(value, 10, 64); err == nil {
		return sinceSpec{kind: sinceTime, when: unix}
	}
	return sinceSpec{kind: sinceID, id: value}
}

// applyQueryToken 允许浏览器通过 ?auth= 携带令牌，便于 EventSource 与 WebSocket 使用。
func applyQueryToken(r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		return
	}
	if token := strings.TrimSpace(r.URL.Query().Get("auth")); token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
}

// subWriter 抽象 json/sse/raw/ws 的输出差异。
type subWriter interface {
	Open(now int64, topics []string) error
	Message(model.Message) error
	Keepalive() error
	Flush()
	Close() error
}

type httpSubWriter struct {
	w       io.Writer
	flusher http.Flusher
	format  streamFormat
}

func newHTTPSubWriter(w http.ResponseWriter, format streamFormat) (*httpSubWriter, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	switch format {
	case formatSSE:
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
	case formatRaw:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	default:
		w.Header().Set("Content-Type", "application/x-ndjson")
	}
	w.WriteHeader(http.StatusOK)
	return &httpSubWriter{w: w, flusher: flusher, format: format}, true
}

func (w *httpSubWriter) Open(now int64, topics []string) error {
	if w.format == formatRaw {
		return nil
	}
	return w.write(model.Message{Time: now, Event: "open", Topic: strings.Join(topics, ",")}, "open")
}

func (w *httpSubWriter) Message(msg model.Message) error {
	// raw 只输出正文，控制事件没有正文，直接跳过。
	if w.format == formatRaw && msg.IsControl() {
		return nil
	}
	return w.write(msg, "message")
}

func (w *httpSubWriter) write(msg model.Message, event string) error {
	switch w.format {
	case formatRaw:
		_, err := fmt.Fprintf(w.w, "%s\n", msg.Message)
		return err
	case formatSSE:
		body, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w.w, "event: %s\ndata: %s\n\n", event, body)
		return err
	default:
		body, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w.w, "%s\n", body)
		return err
	}
}

func (w *httpSubWriter) Keepalive() error {
	if w.format != formatSSE {
		return nil
	}
	_, err := io.WriteString(w.w, ": keepalive\n\n")
	return err
}

func (w *httpSubWriter) Flush() {
	w.flusher.Flush()
}

func (w *httpSubWriter) Close() error {
	return nil
}

type wsSubWriter struct {
	conn *websocket.Conn
}

func (w *wsSubWriter) Open(now int64, topics []string) error {
	return w.conn.WriteJSON(model.Message{Time: now, Event: "open", Topic: strings.Join(topics, ",")})
}

func (w *wsSubWriter) Message(msg model.Message) error {
	return w.conn.WriteJSON(msg)
}

func (w *wsSubWriter) Keepalive() error {
	return w.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
}

func (w *wsSubWriter) Flush() {}

func (w *wsSubWriter) Close() error {
	return w.conn.Close()
}
