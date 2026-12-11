package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

const (
	actionBodyLimit    = 4096
	actionPreviewLimit = 512
)

var reservedActionHeaders = map[string]bool{
	"host":              true,
	"content-length":    true,
	"transfer-encoding": true,
	"connection":        true,
	"trailer":           true,
	"upgrade":           true,
	"te":                true,
	"proxy-connection":  true,
}

var actionMethods = map[string]bool{
	http.MethodGet:    true,
	http.MethodPost:   true,
	http.MethodPut:    true,
	http.MethodPatch:  true,
	http.MethodDelete: true,
	http.MethodHead:   true,
}

// actionExecutionView 是一次受控 HTTP 动作执行结果。
type actionExecutionView struct {
	MessageID       string `json:"message_id"`
	ActionIndex     int    `json:"action_index"`
	Success         bool   `json:"success"`
	StatusCode      int    `json:"status_code,omitempty"`
	DurationMS      int64  `json:"duration_ms"`
	ContentType     string `json:"content_type,omitempty"`
	ResponsePreview string `json:"response_preview,omitempty"`
	Error           string `json:"error,omitempty"`
}

// handleExecuteAction 只执行消息中已经持久化的 http 动作，不接受任意 URL。
func (s *Server) handleExecuteAction(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var request struct {
		MessageID   string `json:"message_id"`
		ActionIndex *int   `json:"action_index"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	request.MessageID = strings.TrimSpace(request.MessageID)
	if !model.ValidMessageID(request.MessageID) {
		writeError(w, http.StatusBadRequest, "invalid_request", "消息 ID 无效")
		return
	}
	if request.ActionIndex == nil || *request.ActionIndex < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "action_index 必须是非负整数")
		return
	}
	detail, err := s.store.MessageDetailByID(r.Context(), request.MessageID, s.cfg.RetentionSeconds)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		s.logger.Error("查询动作消息失败", "message_id", request.MessageID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询消息失败")
		return
	}
	index := *request.ActionIndex
	if index >= len(detail.Message.Actions) {
		writeError(w, http.StatusBadRequest, "invalid_request", "动作索引超出范围")
		return
	}
	action := detail.Message.Actions[index]
	if action == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "动作不存在")
		return
	}
	actionType := strings.ToLower(strings.TrimSpace(action.Action))
	if actionType != "http" {
		writeError(w, http.StatusBadRequest, "invalid_request", "只有 http 动作可以执行")
		return
	}
	if !model.ValidHTTPURL(action.URL) {
		writeError(w, http.StatusBadRequest, "invalid_request", "动作 URL 必须是绝对 http(s) 地址")
		return
	}
	method := strings.ToUpper(strings.TrimSpace(action.Method))
	if method == "" {
		method = http.MethodPost
	}
	if !actionMethods[method] {
		writeError(w, http.StatusBadRequest, "invalid_request", "动作方法不受支持")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.HTTPTimeout)
	defer cancel()
	var body io.Reader
	if method != http.MethodGet && method != http.MethodHead && action.Body != "" {
		body = strings.NewReader(action.Body)
	}
	requestOut, err := http.NewRequestWithContext(ctx, method, action.URL, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "动作请求无法构造")
		return
	}
	requestOut.Header.Set("User-Agent", "chuanyan/action")
	for key, value := range action.Headers {
		lower := strings.ToLower(strings.TrimSpace(key))
		if key == "" || reservedActionHeaders[lower] || !ruleHeaderNamePattern.MatchString(key) {
			continue
		}
		if strings.ContainsAny(value, "\r\n") || !utf8.ValidString(value) {
			continue
		}
		requestOut.Header.Set(key, value)
	}

	started := time.Now()
	response, err := s.httpClient.Do(requestOut)
	duration := time.Since(started).Milliseconds()
	view := actionExecutionView{
		MessageID:   request.MessageID,
		ActionIndex: index,
		DurationMS:  duration,
	}
	if err != nil {
		view.Error = actionNetworkError(err)
		s.logAction(request.MessageID, index, 0, view.Error)
		writeData(w, http.StatusOK, view)
		return
	}
	defer response.Body.Close()
	responseBody, _ := io.ReadAll(io.LimitReader(response.Body, actionBodyLimit))
	contentType := response.Header.Get("Content-Type")
	view.StatusCode = response.StatusCode
	view.ContentType = contentType
	view.Success = response.StatusCode >= 200 && response.StatusCode < 300
	if isTextualContent(contentType) {
		view.ResponsePreview = actionPreview(string(responseBody))
	}
	if !view.Success {
		if view.ResponsePreview != "" {
			view.Error = actionPreview("HTTP " + http.StatusText(response.StatusCode) + ": " + view.ResponsePreview)
		} else {
			view.Error = "HTTP " + http.StatusText(response.StatusCode)
		}
	}
	s.logAction(request.MessageID, index, response.StatusCode, view.Error)
	writeData(w, http.StatusOK, view)
}

func (s *Server) logAction(messageID string, index, status int, summary string) {
	args := []any{"message_id", messageID, "action_index", index, "status", status}
	if summary != "" {
		args = append(args, "summary", summary)
	}
	s.logger.Info("执行消息动作", args...)
}

var actionURLPattern = regexp.MustCompile(`https?://[^\s]+`)

func actionNetworkError(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "请求超时"
	case errors.Is(err, context.Canceled):
		return "请求已取消"
	default:
		return actionPreview(actionURLPattern.ReplaceAllString(err.Error(), "[地址]"))
	}
}

func actionPreview(value string) string {
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.TrimSpace(strings.ToValidUTF8(value, ""))
	if utf8.RuneCountInString(value) <= actionPreviewLimit {
		return value
	}
	return string([]rune(value)[:actionPreviewLimit]) + "…"
}

func isTextualContent(contentType string) bool {
	contentType = strings.ToLower(contentType)
	return strings.HasPrefix(contentType, "text/") ||
		strings.Contains(contentType, "json") ||
		strings.Contains(contentType, "xml") ||
		strings.Contains(contentType, "javascript") ||
		strings.Contains(contentType, "x-www-form-urlencoded")
}
