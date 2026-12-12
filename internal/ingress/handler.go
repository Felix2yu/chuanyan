package ingress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// Handler 提供 Apprise ntfy/ntfys 地址所需的投递入口与附件下载。
type Handler struct {
	service                 *message.Service
	auth                    *auth.Service
	store                   *store.Store
	attachments             *attachment.Store
	maxMessageBytes         int64
	maxAttachmentBytes      int64
	maxTotalAttachmentBytes int64
	baseURL                 string
	logger                  *slog.Logger
}

// New 创建投递入口处理器。
func New(service *message.Service, authService *auth.Service, st *store.Store, attachments *attachment.Store, maxMessageBytes, maxAttachmentBytes, maxTotalAttachmentBytes int64, baseURL string, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Handler{
		service:                 service,
		auth:                    authService,
		store:                   st,
		attachments:             attachments,
		maxMessageBytes:         maxMessageBytes,
		maxAttachmentBytes:      maxAttachmentBytes,
		maxTotalAttachmentBytes: maxTotalAttachmentBytes,
		baseURL:                 strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		logger:                  logger,
	}
}

// Register 只注册 Apprise 实际使用的两条投递路由。
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /{$}", h.handleJSONPublish)
	mux.HandleFunc("POST /{topic}", h.handleAttachmentPublish)
}

// FileHandler 返回附件下载路由。它不能注册进主 mux：GET /file/{key} 与
// POST /{topic} 的路径模式重叠且互不更具体，会在注册时冲突。
func (h *Handler) FileHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /file/{key}", h.handleDownload)
	return mux
}

// handleJSONPublish 处理无附件投递：POST /，JSON 中带 topic；支持多段 JSON 批量发布。
func (h *Handler) handleJSONPublish(w http.ResponseWriter, r *http.Request) {
	identity, err := h.authenticate(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	meta, err := parseHeaderMeta(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	bodies, err := decodePublishBodies(w, r, h.maxMessageBytes)
	if err != nil {
		h.fail(w, err)
		return
	}

	params := make([]*publishParams, 0, len(bodies))
	for index := range bodies {
		item, err := buildJSONParams(meta, &bodies[index], r.Header.Get("Idempotency-Key"))
		if err != nil {
			h.fail(w, indexedError(index, len(bodies), err))
			return
		}
		if err := requireTopic(item.topic); err != nil {
			h.fail(w, indexedError(index, len(bodies), err))
			return
		}
		if int64(len(item.message)) > h.maxMessageBytes {
			h.fail(w, indexedError(index, len(bodies), newPublishError(http.StatusRequestEntityTooLarge, "message too large")))
			return
		}
		if !identity.Can(auth.PermissionPublish) || !identity.CanTopic(item.topic) {
			h.fail(w, indexedError(index, len(bodies), newPublishError(http.StatusForbidden, "forbidden")))
			return
		}
		params = append(params, item)
	}

	results := make([]model.Message, 0, len(params))
	for _, item := range params {
		result, err := h.service.Publish(r.Context(), message.PublishInput{
			Topic:          item.topic,
			Title:          item.title,
			Message:        item.message,
			Priority:       item.priority,
			Tags:           item.tags,
			Actions:        item.actions,
			Click:          item.click,
			Icon:           item.icon,
			Attachment:     item.attachment,
			ContentType:    item.contentType(),
			Kind:           item.kind,
			Key:            item.key,
			CorrelationID:  item.correlationID,
			IdempotencyKey: item.idempotencyKey,
			Cacheable:      true,
			OriginTokenID:  identity.TokenID,
		})
		if err != nil {
			h.publishFailure(w, err, item.topic)
			return
		}
		results = append(results, result)
	}
	h.writeResults(w, results)
}

// handleAttachmentPublish 处理 Apprise 附件投递：POST /<topic>?filename=...，正文为原始字节。
func (h *Handler) handleAttachmentPublish(w http.ResponseWriter, r *http.Request) {
	params, err := parseAttachmentPublish(r, r.PathValue("topic"))
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := requireTopic(params.topic); err != nil {
		h.fail(w, err)
		return
	}
	identity, err := h.authorize(r, auth.PermissionPublish, params.topic)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.checkAttachmentQuota(r); err != nil {
		h.fail(w, err)
		return
	}
	messageID := model.NewID()
	stored, err := h.attachments.Save(messageID, params.filename, r.Body, h.maxAttachmentBytes)
	if err != nil {
		if errors.Is(err, attachment.ErrTooLarge) {
			h.fail(w, newPublishError(http.StatusRequestEntityTooLarge, "attachment too large"))
			return
		}
		h.logger.Error("保存附件失败", "topic", params.topic, "err", err)
		h.fail(w, newPublishError(http.StatusInternalServerError, "internal server error"))
		return
	}
	if err := h.checkAttachmentQuotaAfterSave(stored.Size); err != nil {
		if deleteErr := h.attachments.Delete(stored.Key); deleteErr != nil {
			h.logger.Error("回滚超配额附件失败", "key", stored.Key, "err", deleteErr)
		}
		h.fail(w, err)
		return
	}
	params.attachment = &model.Attachment{
		Name: stored.Name,
		Type: stored.MIMEType,
		Size: stored.Size,
		URL:  h.absoluteURL(r, "/file/"+stored.Key),
	}
	if params.message == "" {
		params.message = "You received a file: " + stored.Name
	}
	attachmentText := ""
	if isTextualMIME(stored.MIMEType) {
		if text, ok, err := h.attachments.ReadText(stored.Key, maxIndexedAttachmentText); err != nil {
			h.logger.Warn("读取附件文本失败", "key", stored.Key, "err", err)
		} else if ok {
			attachmentText = text
		}
	}
	result, err := h.service.Publish(r.Context(), message.PublishInput{
		ID:             messageID,
		Topic:          params.topic,
		Title:          params.title,
		Message:        params.message,
		Priority:       params.priority,
		Tags:           params.tags,
		Actions:        params.actions,
		Click:          params.click,
		Icon:           params.icon,
		Attachment:     params.attachment,
		AttachmentText: attachmentText,
		AttachmentFile: &message.PublishAttachment{
			StorageKey: stored.Key,
			Name:       stored.Name,
			MIMEType:   stored.MIMEType,
			Size:       stored.Size,
			SHA256:     stored.SHA256,
		},
		ContentType:   params.contentType(),
		Cacheable:     true,
		OriginTokenID: identity.TokenID,
	})
	if err != nil {
		if deleteErr := h.attachments.Delete(stored.Key); deleteErr != nil {
			h.logger.Error("回滚附件失败", "key", stored.Key, "err", deleteErr)
		}
		h.publishFailure(w, err, params.topic)
		return
	}
	h.writeSuccess(w, result)
}

func (h *Handler) authorize(r *http.Request, permission, topic string) (*auth.Identity, error) {
	identity, err := h.authenticate(r)
	if err != nil {
		return nil, err
	}
	if !identity.Can(permission) || !identity.CanTopic(topic) {
		return nil, newPublishError(http.StatusForbidden, "forbidden")
	}
	return identity, nil
}

// authenticate 只校验凭证；批量发布时主题授权按每条消息单独判断。
func (h *Handler) authenticate(r *http.Request) (*auth.Identity, error) {
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		return nil, newPublishError(http.StatusUnauthorized, "unauthorized")
	}
	return identity, nil
}

func (h *Handler) checkAttachmentQuota(r *http.Request) error {
	if h.maxTotalAttachmentBytes <= 0 || r.ContentLength <= 0 {
		return nil
	}
	_, used, err := h.store.AttachmentUsage(r.Context())
	if err != nil {
		h.logger.Error("统计附件占用失败", "err", err)
		return newPublishError(http.StatusInternalServerError, "internal server error")
	}
	if used+r.ContentLength > h.maxTotalAttachmentBytes {
		return newPublishError(http.StatusRequestEntityTooLarge, "attachment quota exceeded")
	}
	return nil
}

func (h *Handler) checkAttachmentQuotaAfterSave(size int64) error {
	if h.maxTotalAttachmentBytes <= 0 {
		return nil
	}
	_, used, err := h.store.AttachmentUsage(context.Background())
	if err != nil {
		h.logger.Error("统计附件占用失败", "err", err)
		return newPublishError(http.StatusInternalServerError, "internal server error")
	}
	if used+size > h.maxTotalAttachmentBytes {
		return newPublishError(http.StatusRequestEntityTooLarge, "attachment quota exceeded")
	}
	return nil
}

func (h *Handler) publishFailure(w http.ResponseWriter, err error, topic string) {
	if errors.Is(err, message.ErrInvalid) {
		h.fail(w, newPublishError(http.StatusBadRequest, err.Error()))
		return
	}
	h.logger.Error("发布消息失败", "topic", topic, "err", err)
	h.fail(w, newPublishError(http.StatusInternalServerError, "internal server error"))
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var publishErr *publishError
	if errors.As(err, &publishErr) {
		writeError(w, publishErr.status, publishErr.message)
		return
	}
	h.logger.Error("投递请求处理失败", "err", err)
	writeError(w, http.StatusInternalServerError, "internal server error")
}

func (h *Handler) writeSuccess(w http.ResponseWriter, result model.Message) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{"ok": "true", "id": result.ID})
}

// writeResults 单条保持 {"ok","id"}，批量返回 {"ok","ids"}。
func (h *Handler) writeResults(w http.ResponseWriter, results []model.Message) {
	if len(results) == 1 {
		h.writeSuccess(w, results[0])
		return
	}
	ids := make([]string, len(results))
	for index, item := range results {
		ids[index] = item.ID
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": "true", "ids": ids})
}

// handleDownload 校验令牌与主题后流式返回附件。
func (h *Handler) handleDownload(w http.ResponseWriter, r *http.Request) {
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !identity.Can(auth.PermissionSubscribe) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	key := r.PathValue("key")
	record, err := h.store.AttachmentByKey(r.Context(), key)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "attachment not found")
			return
		}
		h.logger.Error("查询附件失败", "key", key, "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if !identity.CanTopic(record.Topic) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	file, err := h.attachments.Open(record.StorageKey)
	if err != nil {
		if errors.Is(err, attachment.ErrNotFound) || errors.Is(err, attachment.ErrInvalidKey) {
			writeError(w, http.StatusNotFound, "attachment not found")
			return
		}
		h.logger.Error("打开附件失败", "key", key, "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", record.MIMEType)
	w.Header().Set("Content-Disposition", contentDisposition(record.Name, record.MIMEType))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(w, r, record.Name, time.Unix(record.CreatedAt, 0), file)
}

// maxIndexedAttachmentText 限制进入全文索引的附件正文大小。
const maxIndexedAttachmentText = 64 * 1024

// isTextualMIME 判断附件是否值得抽取文本进入检索。
func isTextualMIME(mimeType string) bool {
	media := strings.ToLower(strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0]))
	switch media {
	case "application/json", "application/xml", "application/x-yaml", "application/yaml":
		return true
	}
	return strings.HasPrefix(media, "text/")
}

// inlineSafeImageTypes 只允许不会被当作可执行文档的光栅图片内联预览。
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

func contentDisposition(name, mimeType string) string {
	disposition := "attachment"
	if inlineSafeImage(mimeType) {
		disposition = "inline"
	}
	// 同时给出 ASCII 回退与 RFC 5987 的 UTF-8 形式；attr-char 之外的字节全部百分号转义。
	return fmt.Sprintf("%s; filename=%q; filename*=UTF-8''%s", disposition, asciiFilename(name), rfc5987Escape(name))
}

func asciiFilename(name string) string {
	var builder strings.Builder
	for _, r := range name {
		if r >= 0x20 && r < 0x7f && r != '"' && r != '\\' {
			builder.WriteRune(r)
		} else {
			builder.WriteByte('_')
		}
	}
	out := builder.String()
	if out == "" {
		return "attachment"
	}
	return out
}

func rfc5987Escape(value string) string {
	var builder strings.Builder
	for index := 0; index < len(value); index++ {
		c := value[index]
		if isAttrChar(c) {
			builder.WriteByte(c)
			continue
		}
		fmt.Fprintf(&builder, "%%%02X", c)
	}
	return builder.String()
}

func isAttrChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '!', '#', '$', '&', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}

func inlineSafeImage(mimeType string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0]))
	_, ok := inlineSafeImageTypes[mediaType]
	return ok
}

// absoluteURL 优先使用配置的对外地址；未配置时才回退到请求 Host，
// 避免伪造 Host 头把附件下载地址指向外部站点。
func (h *Handler) absoluteURL(r *http.Request, path string) string {
	if h.baseURL != "" {
		return h.baseURL + path
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + path
}
