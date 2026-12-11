package ntfy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/stream"
)

// Handler 暴露 ntfy 兼容的发布、订阅与附件下载路由。
type Handler struct {
	service                 *message.Service
	auth                    *auth.Service
	store                   *store.Store
	attachments             *attachment.Store
	hub                     *stream.Hub
	maxMessageBytes         int64
	maxAttachmentBytes      int64
	maxTotalAttachmentBytes int64
	subscribeKeepalive      time.Duration
	logger                  *slog.Logger
}

// New 创建协议处理器。
func New(service *message.Service, authService *auth.Service, st *store.Store, attachments *attachment.Store, hub *stream.Hub, maxMessageBytes, maxAttachmentBytes, maxTotalAttachmentBytes int64, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Handler{
		service:                 service,
		auth:                    authService,
		store:                   st,
		attachments:             attachments,
		hub:                     hub,
		maxMessageBytes:         maxMessageBytes,
		maxAttachmentBytes:      maxAttachmentBytes,
		maxTotalAttachmentBytes: maxTotalAttachmentBytes,
		subscribeKeepalive:      defaultKeepalive,
		logger:                  logger,
	}
}

// Register 注册发布相关路由。
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /{$}", h.handleJSONPublish)
	mux.HandleFunc("PUT /{$}", h.handleJSONPublish)
	mux.HandleFunc("POST /{topic}", h.handleRawPublish)
	mux.HandleFunc("PUT /{topic}", h.handleRawPublish)
	mux.HandleFunc("POST /{topic}/{sequence}", h.handleSequencePublish)
	mux.HandleFunc("PUT /{topic}/{sequence}", h.handleSequencePublish)
	mux.HandleFunc("GET /{topic}/publish", h.handleQueryPublish)
	mux.HandleFunc("GET /{topic}/send", h.handleQueryPublish)
	mux.HandleFunc("GET /{topic}/trigger", h.handleQueryPublish)
	mux.HandleFunc("GET /{topic}/json", h.handleSubscribe(formatJSON))
	mux.HandleFunc("GET /{topic}/sse", h.handleSubscribe(formatSSE))
	mux.HandleFunc("GET /{topic}/raw", h.handleSubscribe(formatRaw))
	mux.HandleFunc("GET /{topic}/ws", h.handleSubscribe(formatWebSocket))
	mux.HandleFunc("DELETE /{topic}/{sequence}", h.handleDeleteMessage)
	mux.HandleFunc("GET /{topic}/{sequence}/delete", h.handleDeleteMessage)
	mux.HandleFunc("GET /{topic}/{sequence}/read", h.handleReadMessage)
	mux.HandleFunc("PUT /{topic}/{sequence}/read", h.handleReadMessage)
	mux.HandleFunc("GET /{topic}/{sequence}/clear", h.handleClearMessage)
	mux.HandleFunc("PUT /{topic}/{sequence}/clear", h.handleClearMessage)
}

// FileHandler 返回附件下载路由。它不能注册进主 mux：GET /file/{key} 与 GET /{topic}/publish
// 等两段式路由重叠且互不更具体，会在注册时冲突。
func (h *Handler) FileHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /file/{key}", h.handleDownload)
	return mux
}

// handleRawPublish 处理 POST/PUT /<topic>，请求体作为消息正文。
func (h *Handler) handleRawPublish(w http.ResponseWriter, r *http.Request) {
	h.handleBodyPublish(w, r, r.PathValue("topic"), "")
}

// handleSequencePublish 处理 POST/PUT /<topic>/<sequence-id>，路径中的 sequence 优先。
func (h *Handler) handleSequencePublish(w http.ResponseWriter, r *http.Request) {
	h.handleBodyPublish(w, r, r.PathValue("topic"), r.PathValue("sequence"))
}

func (h *Handler) handleBodyPublish(w http.ResponseWriter, r *http.Request, topic, sequence string) {
	if err := requireTopic(topic); err != nil {
		h.fail(w, err)
		return
	}
	if sequence != "" {
		if err := requireSequenceID(sequence); err != nil {
			h.fail(w, err)
			return
		}
	}
	if err := checkUnsupported(r); err != nil {
		h.fail(w, err)
		return
	}
	params, err := parseHeaderAndQuery(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	params.topic = topic
	if sequence != "" {
		params.sequenceID = sequence
	}
	if err := params.validateLocalAttachment(); err != nil {
		h.fail(w, err)
		return
	}
	if params.hasLocal {
		h.publishWithAttachment(w, r, params)
		return
	}
	body, err := readMessageBody(r, h.maxMessageBytes)
	if err != nil {
		h.fail(w, err)
		return
	}
	// 请求体非空时覆盖 X-Message，与 ntfy 行为一致。
	if body != "" {
		params.message = body
	}
	h.publish(w, r, params)
}

// handleQueryPublish 处理 GET /<topic>/publish|send|trigger。
func (h *Handler) handleQueryPublish(w http.ResponseWriter, r *http.Request) {
	topic := r.PathValue("topic")
	if err := requireTopic(topic); err != nil {
		h.fail(w, err)
		return
	}
	if err := checkUnsupported(r); err != nil {
		h.fail(w, err)
		return
	}
	params, err := parseHeaderAndQuery(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	params.topic = topic
	if params.hasLocal {
		h.fail(w, newPublishError(http.StatusBadRequest, codeAttachmentsUnsupported, "invalid request: local file uploads must use PUT with a filename header"))
		return
	}
	h.publish(w, r, params)
}

// publishJSON 是 POST / 的 JSON 发布体，字段与 ntfy 对齐。
type publishJSON struct {
	Topic       string          `json:"topic"`
	SequenceID  string          `json:"sequence_id"`
	Title       string          `json:"title"`
	Message     string          `json:"message"`
	Priority    int             `json:"priority"`
	Tags        []string        `json:"tags"`
	Click       string          `json:"click"`
	Icon        string          `json:"icon"`
	Actions     []*model.Action `json:"actions"`
	Attach      string          `json:"attach"`
	Filename    string          `json:"filename"`
	Markdown    bool            `json:"markdown"`
	ContentType string          `json:"content_type"`
	Cache       *stringBool     `json:"cache"`
	// 以下字段已知但 v1 不支持，显式报错而不是静默忽略。
	Delay       string `json:"delay"`
	Email       string `json:"email"`
	Call        string `json:"call"`
	Firebase    string `json:"firebase"`
	UnifiedPush string `json:"unifiedpush"`
	Template    string `json:"template"`
	PollID      string `json:"poll_id"`
}

type stringBool bool

func (b *stringBool) UnmarshalJSON(data []byte) error {
	value := strings.Trim(strings.TrimSpace(string(data)), `"`)
	*b = stringBool(model.ParseBool(value))
	return nil
}

// handleJSONPublish 处理 POST / 的 JSON 发布。
func (h *Handler) handleJSONPublish(w http.ResponseWriter, r *http.Request) {
	if err := checkUnsupported(r); err != nil {
		h.fail(w, err)
		return
	}
	base, err := parseHeaderAndQuery(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	var body publishJSON
	reader := http.MaxBytesReader(w, r.Body, h.maxMessageBytes*2)
	if err := json.NewDecoder(reader).Decode(&body); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			h.fail(w, newPublishError(http.StatusRequestEntityTooLarge, codeMessageTooLarge, "message too large"))
			return
		}
		h.fail(w, newPublishError(http.StatusBadRequest, codeMessageJSONInvalid, "invalid request: request body must be message JSON"))
		return
	}
	if err := checkUnsupportedJSON(body); err != nil {
		h.fail(w, err)
		return
	}
	params := mergeJSONPublish(base, body)
	if err := params.finish(); err != nil {
		h.fail(w, err)
		return
	}
	if err := requireTopic(params.topic); err != nil {
		h.fail(w, err)
		return
	}
	if params.sequenceID != "" {
		if err := requireSequenceID(params.sequenceID); err != nil {
			h.fail(w, err)
			return
		}
	}
	if err := model.ValidateTags(params.tags); err != nil {
		h.fail(w, newPublishError(http.StatusBadRequest, codeTagsTooLong, err.Error()))
		return
	}
	if err := model.ValidateActions(params.actions); err != nil {
		h.fail(w, newPublishError(http.StatusBadRequest, codeActionsInvalid, "invalid request: "+err.Error()))
		return
	}
	if err := params.validateLocalAttachment(); err != nil {
		h.fail(w, err)
		return
	}
	if params.hasLocal {
		h.fail(w, newPublishError(http.StatusBadRequest, codeAttachmentsUnsupported, "invalid request: filename requires an attach URL"))
		return
	}
	h.publish(w, r, params)
}

// mergeJSONPublish 把 header/query 参数与 JSON 正文合并：JSON 中明确出现的字段优先，
// 未出现的字段保留 header/query 值。Apprise 等客户端即便用 JSON 发布，也会通过
// X-Priority、X-Tags、X-Click、X-Icon、X-Markdown 传递这些字段。
func mergeJSONPublish(base *publishParams, body publishJSON) *publishParams {
	params := *base
	if topic := strings.TrimSpace(body.Topic); topic != "" {
		params.topic = topic
	}
	if sequenceID := strings.TrimSpace(body.SequenceID); sequenceID != "" {
		params.sequenceID = sequenceID
	}
	if body.Title != "" {
		params.title = body.Title
	}
	if body.Message != "" {
		params.message = body.Message
	}
	if body.Priority != 0 {
		params.priority = body.Priority
	}
	if body.Tags != nil {
		params.tags = body.Tags
	}
	if body.Click != "" {
		params.click = body.Click
	}
	if body.Icon != "" {
		params.icon = body.Icon
	}
	if body.Actions != nil {
		params.actions = body.Actions
	}
	if body.Attach != "" {
		params.attach = body.Attach
	}
	if body.Filename != "" {
		params.filename = body.Filename
	}
	if body.ContentType != "" {
		params.contentType = body.ContentType
		params.markdown = params.markdown || isMarkdownContentType(body.ContentType)
	}
	if body.Markdown {
		params.markdown = true
	}
	if params.markdown {
		params.contentType = model.ContentTypeMarkdown
	}
	if body.Cache != nil {
		params.cacheable = bool(*body.Cache)
	}
	return &params
}

func checkUnsupportedJSON(body publishJSON) error {
	switch {
	case body.Delay != "":
		return newPublishError(http.StatusBadRequest, codeDelayUnsupported, "scheduled delivery is not supported")
	case body.Email != "":
		return newPublishError(http.StatusBadRequest, codeEmailUnsupported, "e-mail notifications are not supported")
	case body.Call != "":
		return newPublishError(http.StatusBadRequest, codeCallUnsupported, "phone calls are not supported")
	case body.Firebase != "":
		return newPublishError(http.StatusBadRequest, codeInvalidRequest, "firebase delivery is not supported")
	case body.UnifiedPush != "":
		return newPublishError(http.StatusBadRequest, codeInvalidRequest, "unifiedpush delivery is not supported")
	case body.Template != "":
		return newPublishError(http.StatusBadRequest, codeInvalidRequest, "message templates are not supported")
	case body.PollID != "":
		return newPublishError(http.StatusBadRequest, codeInvalidRequest, "poll requests are not supported")
	}
	return nil
}

// publish 鉴权、调用领域服务并输出 ntfy 形状的消息 JSON。
func (h *Handler) publish(w http.ResponseWriter, r *http.Request, params *publishParams) {
	if int64(len(params.message)) > h.maxMessageBytes {
		h.fail(w, newPublishError(http.StatusRequestEntityTooLarge, codeMessageTooLarge, "message too large"))
		return
	}
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		h.fail(w, newPublishError(http.StatusUnauthorized, codeUnauthorized, "unauthorized"))
		return
	}
	if !identity.Can(auth.PermissionPublish) || !identity.CanTopic(params.topic) {
		h.fail(w, newPublishError(http.StatusForbidden, codeForbidden, "forbidden"))
		return
	}
	result, err := h.service.Publish(r.Context(), message.PublishInput{
		Topic:         params.topic,
		Title:         params.title,
		Message:       params.message,
		Priority:      params.priority,
		Tags:          params.tags,
		Click:         params.click,
		Icon:          params.icon,
		Actions:       params.actions,
		Attachment:    params.attachment,
		ContentType:   params.contentType,
		Cacheable:     params.cacheable,
		SequenceID:    params.sequenceID,
		OriginTokenID: identity.TokenID,
	})
	if err != nil {
		if errors.Is(err, message.ErrInvalid) {
			h.fail(w, newPublishError(http.StatusBadRequest, codeInvalidRequest, err.Error()))
			return
		}
		h.logger.Error("发布消息失败", "topic", params.topic, "err", err)
		h.fail(w, newPublishError(http.StatusInternalServerError, codeInternalError, "internal server error"))
		return
	}
	h.writeMessage(w, result)
}

// publishWithAttachment 处理原始字节附件上传：先落盘，再发布消息，失败时删除已写入的文件。
func (h *Handler) publishWithAttachment(w http.ResponseWriter, r *http.Request, params *publishParams) {
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		h.fail(w, newPublishError(http.StatusUnauthorized, codeUnauthorized, "unauthorized"))
		return
	}
	if !identity.Can(auth.PermissionPublish) || !identity.CanTopic(params.topic) {
		h.fail(w, newPublishError(http.StatusForbidden, codeForbidden, "forbidden"))
		return
	}
	if int64(len(params.message)) > h.maxMessageBytes {
		h.fail(w, newPublishError(http.StatusRequestEntityTooLarge, codeMessageTooLarge, "message too large"))
		return
	}
	if h.maxTotalAttachmentBytes > 0 && r.ContentLength > 0 {
		_, used, err := h.store.AttachmentUsage(r.Context())
		if err != nil {
			h.logger.Error("统计附件占用失败", "topic", params.topic, "err", err)
			h.fail(w, newPublishError(http.StatusInternalServerError, codeInternalError, "internal server error"))
			return
		}
		if used+r.ContentLength > h.maxTotalAttachmentBytes {
			h.fail(w, newPublishError(http.StatusRequestEntityTooLarge, codeAttachmentQuotaExceeded, "attachment quota exceeded"))
			return
		}
	}
	messageID := model.NewID()
	stored, err := h.attachments.Save(messageID, params.filename, r.Body, h.maxAttachmentBytes)
	if err != nil {
		if errors.Is(err, attachment.ErrTooLarge) {
			h.fail(w, newPublishError(http.StatusRequestEntityTooLarge, codeAttachmentTooLarge, "attachment too large"))
			return
		}
		h.logger.Error("保存附件失败", "topic", params.topic, "err", err)
		h.fail(w, newPublishError(http.StatusInternalServerError, codeInternalError, "internal server error"))
		return
	}
	if h.maxTotalAttachmentBytes > 0 {
		_, used, err := h.store.AttachmentUsage(r.Context())
		if err != nil {
			h.logger.Error("统计附件占用失败", "topic", params.topic, "err", err)
			if deleteErr := h.attachments.Delete(stored.Key); deleteErr != nil {
				h.logger.Error("回滚附件失败", "key", stored.Key, "err", deleteErr)
			}
			h.fail(w, newPublishError(http.StatusInternalServerError, codeInternalError, "internal server error"))
			return
		}
		if used+stored.Size > h.maxTotalAttachmentBytes {
			if deleteErr := h.attachments.Delete(stored.Key); deleteErr != nil {
				h.logger.Error("回滚超配额附件失败", "key", stored.Key, "err", deleteErr)
			}
			h.fail(w, newPublishError(http.StatusRequestEntityTooLarge, codeAttachmentQuotaExceeded, "attachment quota exceeded"))
			return
		}
	}
	params.attachment = &model.Attachment{
		Name: stored.Name,
		Type: stored.MIMEType,
		Size: stored.Size,
		URL:  absoluteURL(r, "/file/"+stored.Key),
	}
	if params.message == "" {
		params.message = "You received a file: " + stored.Name
	}
	result, err := h.service.Publish(r.Context(), message.PublishInput{
		ID:         messageID,
		Topic:      params.topic,
		Title:      params.title,
		Message:    params.message,
		Priority:   params.priority,
		Tags:       params.tags,
		Click:      params.click,
		Icon:       params.icon,
		Actions:    params.actions,
		Attachment: params.attachment,
		AttachmentFile: &message.PublishAttachment{
			StorageKey: stored.Key,
			Name:       stored.Name,
			MIMEType:   stored.MIMEType,
			Size:       stored.Size,
			SHA256:     stored.SHA256,
		},
		ContentType:   params.contentType,
		Cacheable:     params.cacheable,
		SequenceID:    params.sequenceID,
		OriginTokenID: identity.TokenID,
	})
	if err != nil {
		if deleteErr := h.attachments.Delete(stored.Key); deleteErr != nil {
			h.logger.Error("回滚附件失败", "key", stored.Key, "err", deleteErr)
		}
		if errors.Is(err, message.ErrInvalid) {
			h.fail(w, newPublishError(http.StatusBadRequest, codeInvalidRequest, err.Error()))
			return
		}
		h.logger.Error("发布附件消息失败", "topic", params.topic, "err", err)
		h.fail(w, newPublishError(http.StatusInternalServerError, codeInternalError, "internal server error"))
		return
	}
	h.writeMessage(w, result)
}

func (h *Handler) writeMessage(w http.ResponseWriter, result model.Message) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(result)
}

// handleDownload 校验令牌与主题后流式返回附件，支持 Range 与 Last-Modified。
func (h *Handler) handleDownload(w http.ResponseWriter, r *http.Request) {
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		writeNtfyError(w, http.StatusUnauthorized, codeUnauthorized, "unauthorized")
		return
	}
	if !identity.Can(auth.PermissionSubscribe) {
		writeNtfyError(w, http.StatusForbidden, codeForbidden, "forbidden")
		return
	}
	key := r.PathValue("key")
	record, err := h.store.AttachmentByKey(r.Context(), key)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeNtfyError(w, http.StatusNotFound, codeNotFound, "attachment not found")
			return
		}
		h.logger.Error("查询附件失败", "key", key, "err", err)
		writeNtfyError(w, http.StatusInternalServerError, codeInternalError, "internal server error")
		return
	}
	if !identity.CanTopic(record.Topic) {
		writeNtfyError(w, http.StatusForbidden, codeForbidden, "forbidden")
		return
	}
	file, err := h.attachments.Open(record.StorageKey)
	if err != nil {
		if errors.Is(err, attachment.ErrNotFound) || errors.Is(err, attachment.ErrInvalidKey) {
			writeNtfyError(w, http.StatusNotFound, codeNotFound, "attachment not found")
			return
		}
		h.logger.Error("打开附件失败", "key", key, "err", err)
		writeNtfyError(w, http.StatusInternalServerError, codeInternalError, "internal server error")
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", record.MIMEType)
	w.Header().Set("Content-Disposition", contentDisposition(record.Name, record.MIMEType))
	// 附件按不可信内容处理：即使被浏览器内联渲染，也禁止脚本、插件与外部资源。
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(w, r, record.Name, time.Unix(record.CreatedAt, 0), file)
}

// inlineSafeImageTypes 只允许不会被当作可执行文档的光栅图片内联预览。
// SVG 等 XML/HTML 派生类型必须强制下载，避免同源存储型 XSS。
var inlineSafeImageTypes = map[string]struct{}{
	"image/png":                {},
	"image/jpeg":               {},
	"image/gif":                {},
	"image/webp":               {},
	"image/avif":               {},
	"image/bmp":                {},
	"image/x-icon":             {},
	"image/vnd.microsoft.icon": {},
}

// contentDisposition 让安全的光栅图片可内联预览，其余类型强制下载。
func contentDisposition(name, mimeType string) string {
	disposition := "attachment"
	if inlineSafeImage(mimeType) {
		disposition = "inline"
	}
	return fmt.Sprintf("%s; filename*=UTF-8''%s", disposition, url.PathEscape(name))
}

// inlineSafeImage 判断 MIME 类型是否属于允许内联预览的安全图片。
func inlineSafeImage(mimeType string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0]))
	_, ok := inlineSafeImageTypes[mediaType]
	return ok
}

// absoluteURL 依据请求推断外部可访问的绝对地址。
func absoluteURL(r *http.Request, path string) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + path
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var publishErr *publishError
	if errors.As(err, &publishErr) {
		writeNtfyError(w, publishErr.status, publishErr.code, publishErr.message)
		return
	}
	h.logger.Error("发布请求处理失败", "err", err)
	writeNtfyError(w, http.StatusInternalServerError, codeInternalError, "internal server error")
}

func readMessageBody(r *http.Request, maxBytes int64) (string, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return "", newPublishError(http.StatusBadRequest, codeInvalidRequest, "invalid request: unable to read body")
	}
	if int64(len(body)) > maxBytes {
		return "", newPublishError(http.StatusRequestEntityTooLarge, codeMessageTooLarge, "message too large")
	}
	if !utf8.Valid(body) {
		return "", newPublishError(http.StatusBadRequest, codeMessageNotUTF8, "invalid request: message must be UTF-8 encoded")
	}
	return strings.TrimSpace(string(body)), nil
}
