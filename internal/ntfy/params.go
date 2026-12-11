package ntfy

import (
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// priorityHeaderIgnorePattern 用于忽略代理/CDN 注入的 RFC 9218 Priority 头。
var priorityHeaderIgnorePattern = regexp.MustCompile(`^u=\d,\s*(i|\d)$|^u=\d$`)

// publishParams 是 header/query/JSON 归一化后的发布参数。
type publishParams struct {
	topic       string
	title       string
	message     string
	priority    int
	tags        []string
	click       string
	icon        string
	actions     []*model.Action
	attach      string
	attachment  *model.Attachment
	filename    string
	markdown    bool
	contentType string
	cacheable   bool
	sequenceID  string
	hasLocal    bool // 带 filename 但无 attach，表示本地附件上传
}

// parseHeaderAndQuery 解析请求头与查询参数；请求体是否作为正文由调用方决定。
func parseHeaderAndQuery(r *http.Request) (*publishParams, error) {
	params := &publishParams{
		title:      readParam(r, "X-Title", "Title", "t"),
		message:    readParam(r, "X-Message", "Message", "m"),
		click:      readParam(r, "X-Click", "Click"),
		icon:       readParam(r, "X-Icon", "Icon"),
		attach:     readParam(r, "X-Attach", "Attach", "a"),
		filename:   readParam(r, "X-Filename", "Filename", "file", "f"),
		sequenceID: readParam(r, "X-Sequence-ID", "Sequence-ID", "sid"),
	}
	priority, err := model.ParsePriority(readParam(r, "X-Priority", "Priority", "prio", "p"))
	if err != nil {
		return nil, newPublishError(http.StatusBadRequest, codePriorityInvalid, "invalid priority parameter")
	}
	params.priority = priority
	tags, err := model.ParseTags(readParam(r, "X-Tags", "Tags", "tag", "ta"))
	if err != nil {
		return nil, newPublishError(http.StatusBadRequest, codeTagsTooLong, err.Error())
	}
	params.tags = tags
	actions, err := model.ParseActions(readParam(r, "X-Actions", "Actions", "action"))
	if err != nil {
		return nil, newPublishError(http.StatusBadRequest, codeActionsInvalid, "invalid request: "+err.Error())
	}
	params.actions = actions
	markdown := readParam(r, "X-Markdown", "Markdown", "md")
	cache := readParam(r, "X-Cache", "Cache")
	params.markdown = model.ParseBool(markdown) || isMarkdownContentType(r.Header.Get("Content-Type"))
	params.cacheable = true
	if cache != "" {
		params.cacheable = model.ParseBool(cache)
	}
	if err := params.finish(); err != nil {
		return nil, err
	}
	return params, nil
}

// finish 校验 URL、构建附件元数据并检查已知但不支持的参数。
func (p *publishParams) finish() error {
	if p.click != "" && !model.ValidHTTPURL(p.click) {
		return newPublishError(http.StatusBadRequest, codeInvalidRequest, "invalid request: click URL is invalid")
	}
	if p.icon != "" && !model.ValidHTTPURL(p.icon) {
		return newPublishError(http.StatusBadRequest, codeIconInvalid, "invalid request: icon URL is invalid")
	}
	if p.attach != "" {
		if !model.ValidHTTPURL(p.attach) {
			return newPublishError(http.StatusBadRequest, codeAttachmentURLInvalid, "invalid request: attachment URL is invalid")
		}
		p.attachment = &model.Attachment{Name: attachmentName(p.filename, p.attach), URL: p.attach}
	} else if p.filename != "" {
		p.hasLocal = true
	}
	if p.markdown {
		p.contentType = model.ContentTypeMarkdown
	}
	return nil
}

// validateLocalAttachment 要求本地附件上传必须可缓存，避免文件元数据无法落库。
func (p *publishParams) validateLocalAttachment() error {
	if p.hasLocal && !p.cacheable {
		return newPublishError(http.StatusBadRequest, codeInvalidRequest, "invalid request: local attachments require cache=yes")
	}
	return nil
}

// checkUnsupported 对已知但 v1 不支持的发布参数返回明确错误。
func checkUnsupported(r *http.Request) error {
	type unsupported struct {
		names   []string
		code    int
		status  int
		message string
	}
	checks := []unsupported{
		{names: []string{"X-Delay", "Delay", "X-At", "at", "X-In", "in"}, code: codeDelayUnsupported, status: http.StatusBadRequest, message: "scheduled delivery is not supported"},
		{names: []string{"X-Email", "X-E-Mail", "Email", "E-Mail", "mail", "e"}, code: codeEmailUnsupported, status: http.StatusBadRequest, message: "e-mail notifications are not supported"},
		{names: []string{"X-Call", "Call"}, code: codeCallUnsupported, status: http.StatusBadRequest, message: "phone calls are not supported"},
		{names: []string{"X-Firebase", "Firebase"}, code: codeInvalidRequest, status: http.StatusBadRequest, message: "firebase delivery is not supported"},
		{names: []string{"X-UnifiedPush", "UnifiedPush", "up"}, code: codeInvalidRequest, status: http.StatusBadRequest, message: "unifiedpush delivery is not supported"},
		{names: []string{"X-Template", "Template", "tpl"}, code: codeInvalidRequest, status: http.StatusBadRequest, message: "message templates are not supported"},
		{names: []string{"X-Poll-ID", "Poll-ID", "poll_id"}, code: codeInvalidRequest, status: http.StatusBadRequest, message: "poll requests are not supported"},
	}
	for _, check := range checks {
		if readParam(r, check.names...) != "" {
			return newPublishError(check.status, check.code, check.message)
		}
	}
	return nil
}

// requireTopic 校验主题名。
func requireTopic(topic string) error {
	if !model.ValidTopicName(topic) {
		return newPublishError(http.StatusBadRequest, codeTopicInvalid, "invalid request: topic invalid")
	}
	return nil
}

// requireSequenceID 校验路径中的 sequence ID。
func requireSequenceID(sequenceID string) error {
	if !model.ValidSequenceID(sequenceID) {
		return newPublishError(http.StatusBadRequest, codeSequenceIDInvalid, "invalid request: sequence ID invalid")
	}
	return nil
}

func readParam(r *http.Request, names ...string) string {
	if value := readHeaderParam(r, names...); value != "" {
		return value
	}
	return readQueryParam(r, names...)
}

func readHeaderParam(r *http.Request, names ...string) string {
	for _, name := range names {
		value := strings.TrimSpace(r.Header.Get(name))
		if strings.EqualFold(name, "Priority") && priorityHeaderIgnorePattern.MatchString(value) {
			continue
		}
		if value != "" {
			return value
		}
	}
	return ""
}

func readQueryParam(r *http.Request, names ...string) string {
	query := r.URL.Query()
	for _, name := range names {
		if value := strings.TrimSpace(query.Get(strings.ToLower(name))); value != "" {
			return value
		}
	}
	return ""
}

func isMarkdownContentType(value string) bool {
	mediaType := strings.TrimSpace(strings.Split(value, ";")[0])
	return strings.EqualFold(mediaType, model.ContentTypeMarkdown)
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
