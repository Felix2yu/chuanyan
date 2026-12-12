package ingress

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// publishParams 是 Apprise 投递请求归一化后的参数。
type publishParams struct {
	topic          string
	title          string
	message        string
	priority       int
	tags           []string
	actions        []*model.Action
	click          string
	icon           string
	attach         string
	attachment     *model.Attachment
	filename       string
	markdown       bool
	localUpload    bool
	kind           string
	key            string
	correlationID  string
	idempotencyKey string
	jsonPayload    bool
}

// publishJSON 是 POST / 的 JSON 正文。字段与同名请求头等价，二者同时出现时请求头优先。
type publishJSON struct {
	Topic          string          `json:"topic"`
	Title          string          `json:"title"`
	Message        string          `json:"message"`
	Attach         string          `json:"attach"`
	Filename       string          `json:"filename"`
	Priority       flexPriority    `json:"priority"`
	Tags           []string        `json:"tags"`
	Click          string          `json:"click"`
	Icon           string          `json:"icon"`
	Actions        json.RawMessage `json:"actions"`
	Markdown       bool            `json:"markdown"`
	Delay          string          `json:"delay"`
	Email          string          `json:"email"`
	Kind           string          `json:"kind"`
	Key            string          `json:"key"`
	CorrelationID  string          `json:"correlation_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Payload        json.RawMessage `json:"payload"`
}

// flexPriority 接受 ntfy 的两种写法：数字 1-5，或 min/low/default/high/max/urgent。
type flexPriority struct {
	set   bool
	value int
}

func (p *flexPriority) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "null" {
		return nil
	}
	p.set = true
	if strings.HasPrefix(raw, `"`) {
		var name string
		if err := json.Unmarshal(data, &name); err != nil {
			return err
		}
		value, err := model.ParsePriority(name)
		if err != nil {
			return errors.New("priority must be 1-5 or min/low/default/high/max/urgent")
		}
		p.value = value
		return nil
	}
	var number int
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	if number < 1 || number > 5 {
		return errors.New("priority must be 1-5")
	}
	p.value = number
	return nil
}

// headerMeta 保存请求头原文，供请求头优先的合并逻辑判断“是否显式提供”。
type headerMeta struct {
	priority string
	tags     string
	actions  string
	click    string
	icon     string
	markdown string
}

// parseHeaderMeta 解析 Apprise 通过 HTTP 头传递的参数。
// delay/email 当前不支持：静默忽略会让定时通知立即发出，因此显式拒绝。
func parseHeaderMeta(r *http.Request) (*headerMeta, error) {
	if value := strings.TrimSpace(r.Header.Get("X-Delay")); value != "" {
		return nil, newPublishError(http.StatusBadRequest, "invalid request: delay is not supported")
	}
	if value := strings.TrimSpace(r.Header.Get("X-Email")); value != "" {
		return nil, newPublishError(http.StatusBadRequest, "invalid request: email is not supported")
	}
	return &headerMeta{
		priority: strings.TrimSpace(r.Header.Get("X-Priority")),
		tags:     strings.TrimSpace(r.Header.Get("X-Tags")),
		actions:  strings.TrimSpace(r.Header.Get("X-Actions")),
		click:    strings.TrimSpace(r.Header.Get("X-Click")),
		icon:     strings.TrimSpace(r.Header.Get("X-Icon")),
		markdown: strings.TrimSpace(r.Header.Get("X-Markdown")),
	}, nil
}

func (h *headerMeta) apply(params *publishParams) error {
	priority, err := model.ParsePriority(h.priority)
	if err != nil {
		return newPublishError(http.StatusBadRequest, "invalid priority parameter")
	}
	tags, err := model.ParseTags(h.tags)
	if err != nil {
		return newPublishError(http.StatusBadRequest, err.Error())
	}
	actions, err := model.ParseActions(h.actions)
	if err != nil {
		return newPublishError(http.StatusBadRequest, err.Error())
	}
	params.priority = priority
	params.tags = tags
	params.actions = actions
	params.click = h.click
	params.icon = h.icon
	params.markdown = model.ParseBool(h.markdown)
	return nil
}

// parseCommon 只解析请求头，供附件上传路径使用。
func parseCommon(r *http.Request) (*publishParams, error) {
	meta, err := parseHeaderMeta(r)
	if err != nil {
		return nil, err
	}
	params := &publishParams{}
	if err := meta.apply(params); err != nil {
		return nil, err
	}
	return params, nil
}

// decodePublishBodies 读取一段或多段 JSON；支持 ntfy 的多行批量发布。
func decodePublishBodies(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]publishJSON, error) {
	reader := http.MaxBytesReader(w, r.Body, maxBytes*2)
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	var bodies []publishJSON
	for decoder.More() {
		var body publishJSON
		if err := decoder.Decode(&body); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				return nil, newPublishError(http.StatusRequestEntityTooLarge, "message too large")
			}
			return nil, newPublishError(http.StatusBadRequest, "invalid request: "+strings.TrimPrefix(err.Error(), "json: "))
		}
		bodies = append(bodies, body)
	}
	if len(bodies) == 0 {
		return nil, newPublishError(http.StatusBadRequest, "invalid request: expected JSON body")
	}
	return bodies, nil
}

// buildJSONParams 合并请求头与一份 JSON 正文；请求头优先，JSON 作为补充。
func buildJSONParams(meta *headerMeta, body *publishJSON, idempotencyHeader string) (*publishParams, error) {
	params := &publishParams{}
	if err := meta.apply(params); err != nil {
		return nil, err
	}
	params.kind = strings.TrimSpace(body.Kind)
	if params.kind == "" {
		params.kind = model.KindEvent
	}
	if !model.ValidKind(params.kind) {
		return nil, newPublishError(http.StatusBadRequest, "invalid request: kind must be event, state, command or result")
	}
	params.key = strings.TrimSpace(body.Key)
	params.correlationID = strings.TrimSpace(body.CorrelationID)
	params.idempotencyKey = strings.TrimSpace(body.IdempotencyKey)
	if header := strings.TrimSpace(idempotencyHeader); header != "" {
		params.idempotencyKey = header
	}
	if len(params.idempotencyKey) > 128 || !utf8.ValidString(params.idempotencyKey) {
		return nil, newPublishError(http.StatusBadRequest, "invalid request: invalid idempotency key")
	}
	if strings.TrimSpace(body.Delay) != "" {
		return nil, newPublishError(http.StatusBadRequest, "invalid request: delay is not supported")
	}
	if strings.TrimSpace(body.Email) != "" {
		return nil, newPublishError(http.StatusBadRequest, "invalid request: email is not supported")
	}
	params.topic = strings.TrimSpace(body.Topic)
	params.title = strings.TrimSpace(body.Title)
	params.message = body.Message
	params.attach = strings.TrimSpace(body.Attach)
	params.filename = strings.TrimSpace(body.Filename)
	if len(body.Payload) > 0 && string(body.Payload) != "null" {
		if strings.TrimSpace(body.Message) != "" {
			return nil, newPublishError(http.StatusBadRequest, "invalid request: message and payload are mutually exclusive")
		}
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, body.Payload); err != nil {
			return nil, newPublishError(http.StatusBadRequest, "invalid request: payload is not valid JSON")
		}
		params.message = compacted.String()
		params.jsonPayload = true
	}

	if meta.priority == "" && body.Priority.set {
		params.priority = body.Priority.value
	}
	if meta.tags == "" && len(body.Tags) > 0 {
		if err := model.ValidateTags(body.Tags); err != nil {
			return nil, newPublishError(http.StatusBadRequest, err.Error())
		}
		params.tags = body.Tags
	}
	if meta.actions == "" && len(body.Actions) > 0 {
		actions, err := model.ParseActions(string(body.Actions))
		if err != nil {
			return nil, newPublishError(http.StatusBadRequest, err.Error())
		}
		params.actions = actions
	}
	if meta.click == "" {
		params.click = strings.TrimSpace(body.Click)
	}
	if meta.icon == "" {
		params.icon = strings.TrimSpace(body.Icon)
	}
	if meta.markdown == "" {
		params.markdown = body.Markdown
	}
	if err := params.finish(); err != nil {
		return nil, err
	}
	return params, nil
}

func parseAttachmentPublish(r *http.Request, topic string) (*publishParams, error) {
	params, err := parseCommon(r)
	if err != nil {
		return nil, err
	}
	params.topic = topic
	params.title = strings.TrimSpace(r.URL.Query().Get("title"))
	params.message = r.URL.Query().Get("message")
	params.filename = strings.TrimSpace(r.URL.Query().Get("filename"))
	if params.filename == "" {
		return nil, newPublishError(http.StatusBadRequest, "invalid request: filename is required")
	}
	params.localUpload = true
	if err := params.finish(); err != nil {
		return nil, err
	}
	return params, nil
}

// finish 校验 URL 并构建远程附件元数据。
func (p *publishParams) finish() error {
	if p.click != "" && !model.ValidHTTPURL(p.click) {
		return newPublishError(http.StatusBadRequest, "invalid request: click URL is invalid")
	}
	if p.icon != "" && !model.ValidHTTPURL(p.icon) {
		return newPublishError(http.StatusBadRequest, "invalid request: icon URL is invalid")
	}
	if p.attach != "" {
		if !model.ValidHTTPURL(p.attach) {
			return newPublishError(http.StatusBadRequest, "invalid request: attachment URL is invalid")
		}
		p.attachment = &model.Attachment{Name: attachmentName(p.filename, p.attach), URL: p.attach}
		return nil
	}
	if p.filename != "" && !p.localUpload {
		return newPublishError(http.StatusBadRequest, "invalid request: filename requires an attachment URL")
	}
	return nil
}

func (p *publishParams) contentType() string {
	if p.jsonPayload {
		return model.ContentTypeJSON
	}
	if p.markdown {
		return model.ContentTypeMarkdown
	}
	return ""
}

func requireTopic(topic string) error {
	if !model.ValidTopicName(topic) {
		return newPublishError(http.StatusBadRequest, "invalid request: topic invalid")
	}
	return nil
}

func attachmentName(filename, attach string) string {
	if filename != "" {
		return filename
	}
	parsed, err := url.Parse(attach)
	if err != nil {
		return "attachment"
	}
	base := path.Base(parsed.Path)
	if base == "" || base == "." || base == "/" {
		return "attachment"
	}
	return base
}

// indexedError 为批量发布中的失败标注序号，便于定位是哪一条。
func indexedError(index, total int, err error) error {
	if total <= 1 {
		return err
	}
	var publishErr *publishError
	if errors.As(err, &publishErr) {
		return newPublishError(publishErr.status, fmt.Sprintf("message %d: %s", index+1, publishErr.message))
	}
	return err
}
