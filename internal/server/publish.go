package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/util"
)

var (
	mimeDecoder mime.WordDecoder
	// priorityHeaderIgnoreRegex matches the HTTP Priority header (RFC 9218) values
	// added by proxies such as Cloudflare, so they are not mistaken for X-Priority.
	priorityHeaderIgnoreRegex = regexp.MustCompile(`^u=(?:\d+|\*)(?:,\s*(?:i|\d+|\*))?$`)
)

type publishJSON struct {
	Topic      string          `json:"topic"`
	SequenceID string          `json:"sequence_id"`
	Title      string          `json:"title"`
	Message    string          `json:"message"`
	Priority   int             `json:"priority"`
	Tags       []string        `json:"tags"`
	Click      string          `json:"click"`
	Icon       string          `json:"icon"`
	Actions    json.RawMessage `json:"actions"`
	Attach     string          `json:"attach"`
	Markdown   bool            `json:"markdown"`
	Filename   string          `json:"filename"`
	Cache      string          `json:"cache"`
	Delay      string          `json:"delay"`
	Timezone   string          `json:"timezone"`
	Retain     string          `json:"retain"`
	Pin        bool            `json:"pin"`
	Source     string          `json:"source"`
}

type publishRequest struct {
	Topic      string
	Title      string
	Message    string
	Priority   int
	Tags       []string
	Click      string
	Icon       string
	Attach     string
	Filename   string
	Markdown   bool
	Actions    []model.Action
	Delay      string
	Cache      bool
	Retain     string
	Pin        bool
	SequenceID string
	Source     string
	SourceKind string
	BodyBytes  []byte
	BodyIsFile bool
}

func (s *Server) handlePublishRoot(w http.ResponseWriter, r *http.Request, principal *Principal) {
	var body publishJSON
	limit := s.cfg.MessageMaxBytes*3 + 64*1024
	if err := readJSON(r, &body, limit); err != nil {
		s.writeError(w, http.StatusBadRequest, 40017, "invalid request: request body must be message JSON")
		return
	}
	if body.Topic == "" {
		body.Topic = readParam(r, "topic", "x-topic")
	}
	if !util.IsTopic(body.Topic) {
		s.writeError(w, http.StatusBadRequest, 40001, "invalid request: topic is invalid")
		return
	}
	req, err := s.requestFromParams(r, body.Topic, body, nil)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, 40001, err.Error())
		return
	}
	s.publish(w, r, principal, req)
}

func (s *Server) handlePublishTopic(w http.ResponseWriter, r *http.Request, principal *Principal) {
	topic := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")[0]
	if !util.IsTopic(topic) {
		s.writeError(w, http.StatusBadRequest, 40001, "invalid request: topic is invalid")
		return
	}
	maxRead := s.cfg.AttachmentMaxBytes
	if maxRead < s.cfg.MessageMaxBytes {
		maxRead = s.cfg.MessageMaxBytes
	}
	var bodyBytes []byte
	if r.Method != http.MethodGet {
		limited := io.LimitReader(r.Body, maxRead+1)
		var err error
		bodyBytes, err = io.ReadAll(limited)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, 400, "could not read request body")
			return
		}
		if int64(len(bodyBytes)) > maxRead {
			s.writeError(w, http.StatusRequestEntityTooLarge, 41301, "attachment too large")
			return
		}
	}
	req, err := s.requestFromParams(r, topic, publishJSON{}, bodyBytes)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, 40001, err.Error())
		return
	}
	s.publish(w, r, principal, req)
}

func (s *Server) requestFromParams(r *http.Request, topic string, body publishJSON, bodyBytes []byte) (*publishRequest, error) {
	req := &publishRequest{
		Topic:      topic,
		Title:      firstNonEmpty(readParam(r, "x-title", "title", "ti", "t"), body.Title),
		Message:    firstNonEmpty(readParam(r, "x-message", "message", "m"), body.Message),
		Priority:   3,
		Tags:       body.Tags,
		Click:      firstNonEmpty(readParam(r, "x-click", "click"), body.Click),
		Icon:       firstNonEmpty(readParam(r, "x-icon", "icon"), body.Icon),
		Attach:     firstNonEmpty(readParam(r, "x-attach", "attach", "a"), body.Attach),
		Filename:   firstNonEmpty(readParam(r, "x-filename", "filename", "file", "f"), body.Filename),
		Markdown:   body.Markdown,
		Delay:      firstNonEmpty(readParam(r, "x-delay", "delay", "x-at", "at", "x-in", "in"), body.Delay),
		Cache:      true,
		Retain:     firstNonEmpty(readParam(r, "x-retain", "retain"), body.Retain),
		Pin:        body.Pin || readBoolParam(r, false, "pin", "x-pin"),
		SequenceID: firstNonEmpty(readParam(r, "x-sequence-id", "sequence-id", "sid"), body.SequenceID),
		Source:     firstNonEmpty(readParam(r, "x-chuanyan-source", "source"), body.Source),
		BodyBytes:  bodyBytes,
	}
	if p := readParam(r, "x-priority", "priority", "prio", "p"); p != "" {
		pr, err := parsePriority(p)
		if err != nil {
			return nil, err
		}
		req.Priority = pr
	} else if body.Priority > 0 {
		if body.Priority < 1 || body.Priority > 5 {
			return nil, errors.New("invalid priority")
		}
		req.Priority = body.Priority
	}
	if tags := readCommaParam(r, "x-tags", "tags", "tag", "ta"); len(tags) > 0 {
		req.Tags = tags
	}
	req.Tags = model.NormalizeTags(req.Tags)
	if err := validateRetain(req.Retain); err != nil {
		return nil, err
	}
	contentType := readParam(r, "content-type", "content_type")
	if strings.Contains(strings.ToLower(contentType), "markdown") {
		req.Markdown = true
	}
	if readBoolParam(r, false, "x-markdown", "markdown", "md") {
		req.Markdown = true
	}
	if cache := readParam(r, "x-cache", "cache"); cache != "" {
		req.Cache = parseBool(cache, true)
	} else if body.Cache != "" {
		req.Cache = parseBool(body.Cache, true)
	}
	if req.Delay != "" && !req.Cache {
		return nil, errors.New("delay requires cache=yes")
	}
	actions, err := parseActions(r, body.Actions)
	if err != nil {
		return nil, fmt.Errorf("invalid actions: %w", err)
	}
	req.Actions = actions
	// Attachment payloads: Apprise sends the file as the request body and moves
	// message metadata into query parameters.
	if req.Filename != "" && req.Attach == "" {
		req.BodyIsFile = true
		if len(bodyBytes) == 0 {
			return nil, errors.New("attachment body is empty")
		}
	} else if req.Attach == "" && len(bodyBytes) > 0 {
		if int64(len(bodyBytes)) > s.cfg.MessageMaxBytes || !utf8.Valid(bodyBytes) {
			req.BodyIsFile = true
		}
	}
	if req.BodyIsFile && len(bodyBytes) == 0 {
		return nil, errors.New("attachment body is empty")
	}
	if !req.BodyIsFile && len(bodyBytes) > 0 && req.Message == "" {
		req.Message = strings.TrimSpace(string(bodyBytes))
	}
	if !req.BodyIsFile {
		req.BodyBytes = nil
	}
	if len(req.Title) > s.cfg.TitleMaxBytes {
		return nil, errors.New("title too large")
	}
	tagsSize := 0
	for _, t := range req.Tags {
		tagsSize += len(t)
	}
	if tagsSize > s.cfg.TagsMaxBytes {
		return nil, errors.New("tags too large")
	}
	return req, nil
}

func validateRetain(s string) error {
	v := strings.ToLower(strings.TrimSpace(s))
	if v == "" {
		return nil
	}
	switch v {
	case "forever", "never", "infinite", "0", "default", "inherit":
		return nil
	}
	d, err := config.ParseDuration(v)
	if err != nil || d <= 0 {
		return errors.New("invalid retain value")
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func readParam(r *http.Request, names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(decodeHeaderValue(name, r.Header.Get(name))); v != "" {
			return v
		}
	}
	for _, name := range names {
		if v := queryValue(r, name); v != "" {
			return v
		}
	}
	return ""
}

// queryValue looks up a query parameter case-insensitively, matching ntfy's
// documented behavior that parameter names are case-insensitive.
func queryValue(r *http.Request, name string) string {
	q := r.URL.Query()
	if v := strings.TrimSpace(q.Get(strings.ToLower(name))); v != "" {
		return v
	}
	for key, values := range q {
		if strings.EqualFold(key, name) && len(values) > 0 {
			if v := strings.TrimSpace(values[0]); v != "" {
				return v
			}
		}
	}
	return ""
}

// decodeHeaderValue decodes RFC 2047 encoded header values (used by Apprise and
// other clients for non-ASCII titles/tags) and ignores the RFC 9218 Priority
// header that reverse proxies may inject.
func decodeHeaderValue(name, value string) string {
	if strings.EqualFold(name, "priority") && priorityHeaderIgnoreRegex.MatchString(strings.TrimSpace(value)) {
		return ""
	}
	if decoded, err := mimeDecoder.DecodeHeader(value); err == nil {
		return decoded
	}
	return value
}

func readBoolParam(r *http.Request, fallback bool, names ...string) bool {
	v := readParam(r, names...)
	if v == "" {
		return fallback
	}
	return parseBool(v, fallback)
}

func readCommaParam(r *http.Request, names ...string) []string {
	v := readParam(r, names...)
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseActions(r *http.Request, raw json.RawMessage) ([]model.Action, error) {
	if s := readParam(r, "x-actions", "actions", "action"); s != "" {
		return parseActionHeader(s)
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		var actions []model.Action
		if err := json.Unmarshal(raw, &actions); err != nil {
			return nil, err
		}
		return actions, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return parseActionHeader(s)
}

// splitActionTokens splits an ntfy action header on sep, honoring commas and
// semicolons wrapped in single or double quotes, as documented by ntfy.
func splitActionTokens(s string, sep byte) []string {
	out := make([]string, 0, 4)
	var b strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			b.WriteByte(c)
			continue
		}
		if c == sep {
			out = append(out, b.String())
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	out = append(out, b.String())
	return out
}

func trimActionToken(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// parseActionHeader parses ntfy's semicolon/comma action syntax, e.g.
// "view, Open, https://example.com; http, Retry, https://x/y, method=POST".
func parseActionHeader(s string) ([]model.Action, error) {
	var out []model.Action
	for _, chunk := range splitActionTokens(s, ';') {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		parts := splitActionTokens(chunk, ',')
		for i := range parts {
			parts[i] = trimActionToken(parts[i])
		}
		if len(parts) < 2 {
			return nil, errors.New("action needs at least a type and label")
		}
		a := model.Action{Action: strings.ToLower(parts[0]), Label: parts[1]}
		if len(parts) > 2 {
			if a.Action == "copy" {
				a.Value = parts[2]
			} else {
				a.URL = parts[2]
			}
		}
		for _, opt := range parts[3:] {
			k, v, ok := strings.Cut(opt, "=")
			if !ok {
				continue
			}
			k = trimActionToken(k)
			v = trimActionToken(v)
			switch strings.ToLower(k) {
			case "method":
				a.Method = v
			case "clear":
				a.Clear = parseBool(v, false)
			case "body":
				a.Body = v
			case "intent":
				a.Intent = v
			case "value":
				a.Value = v
			default:
				if strings.HasPrefix(strings.ToLower(k), "headers.") {
					if a.Headers == nil {
						a.Headers = map[string]string{}
					}
					a.Headers[k[len("headers."):]] = v
				}
			}
		}
		if a.Action == "" {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

func parseDelay(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return now, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1e12 {
			n /= 1000
		}
		t := time.Unix(n, 0)
		if !t.After(now) {
			return time.Time{}, errors.New("delay must be in the future")
		}
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		if !t.After(now) {
			return time.Time{}, errors.New("delay must be in the future")
		}
		return t, nil
	}
	d, err := config.ParseDuration(s)
	if err != nil || d <= 0 {
		return time.Time{}, errors.New("unable to parse delay")
	}
	if d > 365*24*time.Hour {
		return time.Time{}, errors.New("delay is too large")
	}
	return now.Add(d), nil
}

func isMarkdownType(ct string) bool {
	mt, _, _ := mime.ParseMediaType(ct)
	return strings.EqualFold(mt, "text/markdown") || strings.EqualFold(mt, "text/x-markdown")
}
