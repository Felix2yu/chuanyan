package ingress

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// publishParams 是 Apprise 投递请求归一化后的参数。
type publishParams struct {
	topic       string
	title       string
	message     string
	priority    int
	tags        []string
	actions     []*model.Action
	click       string
	icon        string
	attach      string
	attachment  *model.Attachment
	filename    string
	markdown    bool
	localUpload bool
}

// appriseJSON 是 Apprise 无附件投递使用的 JSON 正文。
// 有附件时 Apprise 改为 POST /<topic>?filename=...，正文为附件原始字节。
type appriseJSON struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Attach   string `json:"attach"`
	Filename string `json:"filename"`
}

// parseCommon 解析 Apprise 通过 HTTP 头传递的参数。
func parseCommon(r *http.Request) (*publishParams, error) {
	priority, err := model.ParsePriority(strings.TrimSpace(r.Header.Get("X-Priority")))
	if err != nil {
		return nil, newPublishError(http.StatusBadRequest, "invalid priority parameter")
	}
	tags, err := model.ParseTags(strings.TrimSpace(r.Header.Get("X-Tags")))
	if err != nil {
		return nil, newPublishError(http.StatusBadRequest, err.Error())
	}
	actions, err := model.ParseActions(strings.TrimSpace(r.Header.Get("X-Actions")))
	if err != nil {
		return nil, newPublishError(http.StatusBadRequest, err.Error())
	}
	return &publishParams{
		priority: priority,
		tags:     tags,
		actions:  actions,
		click:    strings.TrimSpace(r.Header.Get("X-Click")),
		icon:     strings.TrimSpace(r.Header.Get("X-Icon")),
		markdown: model.ParseBool(strings.TrimSpace(r.Header.Get("X-Markdown"))),
	}, nil
}

func parseJSONPublish(w http.ResponseWriter, r *http.Request, maxBytes int64) (*publishParams, error) {
	params, err := parseCommon(r)
	if err != nil {
		return nil, err
	}
	var body appriseJSON
	reader := http.MaxBytesReader(w, r.Body, maxBytes*2)
	if err := json.NewDecoder(reader).Decode(&body); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return nil, newPublishError(http.StatusRequestEntityTooLarge, "message too large")
		}
		return nil, newPublishError(http.StatusBadRequest, "invalid request: expected JSON body")
	}
	params.topic = strings.TrimSpace(body.Topic)
	params.title = strings.TrimSpace(body.Title)
	params.message = strings.TrimSpace(body.Message)
	params.attach = strings.TrimSpace(body.Attach)
	params.filename = strings.TrimSpace(body.Filename)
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
	params.message = strings.TrimSpace(r.URL.Query().Get("message"))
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
