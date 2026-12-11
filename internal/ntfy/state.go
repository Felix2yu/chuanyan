package ntfy

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// handleReadMessage 处理 GET|PUT /<topic>/<sequence>/read；read=false 表示标记未读。
func (h *Handler) handleReadMessage(w http.ResponseWriter, r *http.Request) {
	topic, sequenceID, ok := h.stateTarget(w, r)
	if !ok {
		return
	}
	if _, ok := h.authorizeState(w, r, auth.PermissionSubscribe, topic); !ok {
		return
	}
	read := true
	if raw := strings.TrimSpace(r.URL.Query().Get("read")); raw != "" {
		read = model.ParseBool(raw)
	}
	control, err := h.service.SetRead(r.Context(), topic, sequenceID, read)
	if err != nil {
		h.writeStateError(w, err)
		return
	}
	h.writeStateResult(w, control, topic, sequenceID)
}

// handleClearMessage 处理 GET|PUT /<topic>/<sequence>/clear，清除单条消息但保留附件。
func (h *Handler) handleClearMessage(w http.ResponseWriter, r *http.Request) {
	topic, sequenceID, ok := h.stateTarget(w, r)
	if !ok {
		return
	}
	if _, ok := h.authorizeState(w, r, auth.PermissionSubscribe, topic); !ok {
		return
	}
	control, err := h.service.DismissMessage(r.Context(), topic, sequenceID)
	if err != nil {
		h.writeStateError(w, err)
		return
	}
	h.writeStateResult(w, control, topic, sequenceID)
}

// handleDeleteMessage 处理 DELETE /<topic>/<sequence> 与 GET /<topic>/<sequence>/delete。
func (h *Handler) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	topic, sequenceID, ok := h.stateTarget(w, r)
	if !ok {
		return
	}
	if _, ok := h.authorizeState(w, r, auth.PermissionManage, topic); !ok {
		return
	}
	control, err := h.service.DeleteMessage(r.Context(), topic, sequenceID)
	if err != nil {
		h.writeStateError(w, err)
		return
	}
	h.writeStateResult(w, control, topic, sequenceID)
}

// stateTarget 校验路径中的主题与 sequence ID。
func (h *Handler) stateTarget(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	topic := r.PathValue("topic")
	sequenceID := r.PathValue("sequence")
	if err := requireTopic(topic); err != nil {
		h.fail(w, err)
		return "", "", false
	}
	if err := requireSequenceID(sequenceID); err != nil {
		h.fail(w, err)
		return "", "", false
	}
	return topic, sequenceID, true
}

// authorizeState 解析令牌并校验权限与主题范围。
func (h *Handler) authorizeState(w http.ResponseWriter, r *http.Request, permission, topic string) (*auth.Identity, bool) {
	applyQueryToken(r)
	identity, err := h.auth.AuthenticateRequest(r.Context(), r)
	if err != nil {
		writeNtfyError(w, http.StatusUnauthorized, codeUnauthorized, "unauthorized")
		return nil, false
	}
	if !identity.Can(permission) || !identity.CanTopic(topic) {
		writeNtfyError(w, http.StatusForbidden, codeForbidden, "forbidden")
		return nil, false
	}
	return identity, true
}

func (h *Handler) writeStateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeNtfyError(w, http.StatusNotFound, codeNotFound, "message not found")
	case errors.Is(err, message.ErrInvalid):
		writeNtfyError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
	default:
		h.logger.Error("更新消息状态失败", "err", err)
		writeNtfyError(w, http.StatusInternalServerError, codeInternalError, "internal server error")
	}
}

// writeStateResult 输出控制事件；没有产生事件时返回最小的成功描述。
func (h *Handler) writeStateResult(w http.ResponseWriter, control *model.Message, topic, sequenceID string) {
	result := model.Message{Topic: topic, ID: sequenceID, SequenceID: sequenceID}
	if control != nil {
		result = *control
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(result)
}
