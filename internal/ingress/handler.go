package ingress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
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
	logger                  *slog.Logger
}

// New 创建投递入口处理器。
func New(service *message.Service, authService *auth.Service, st *store.Store, attachments *attachment.Store, maxMessageBytes, maxAttachmentBytes, maxTotalAttachmentBytes int64, logger *slog.Logger) *Handler {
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

// handleJSONPublish 处理 Apprise 无附件投递：POST /，JSON 中带 topic。
func (h *Handler) handleJSONPublish(w http.ResponseWriter, r *http.Request) {
	params, err := parseJSONPublish(w, r, h.maxMessageBytes)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := requireTopic(params.topic); err != nil {
		h.fail(w, err)
		return
	}
	if int64(len(params.message)) > h.maxMessageBytes {
		h.fail(w, newPublishError(http.StatusRequestEntityTooLarge, "message too large"))
		return
	}
	identity, err := h.authorize(r, auth.PermissionPublish, params.topic)
	if err != nil {
		h.fail(w, err)
		return
	}
	result, err := h.service.Publish(r.Context(), message.PublishInput{
		Topic:         params.topic,
		Title:         params.title,
		Message:       params.message,
		Priority:      params.priority,
		Tags:          params.tags,
		Actions:       params.actions,
		Click:         params.click,
		Icon:          params.icon,
		Attachment:    params.attachment,
		ContentType:   params.contentType(),
		Cacheable:     true,
		OriginTokenID: identity.TokenID,
	})
	if err != nil {
		h.publishFailure(w, err, params.topic)
		return
	}
	h.writeSuccess(w, result)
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
		Actions:    params.actions,
		Click:      params.click,
		Icon:       params.icon,
		Attachment: params.attachment,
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
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		return nil, newPublishError(http.StatusUnauthorized, "unauthorized")
	}
	if !identity.Can(permission) || !identity.CanTopic(topic) {
		return nil, newPublishError(http.StatusForbidden, "forbidden")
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
	return fmt.Sprintf("%s; filename*=UTF-8''%s", disposition, url.PathEscape(name))
}

func inlineSafeImage(mimeType string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0]))
	_, ok := inlineSafeImageTypes[mediaType]
	return ok
}

func absoluteURL(r *http.Request, path string) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + path
}
