package model

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxTitleBytes 是标题的最大字节数，与 ntfy 一致。
	MaxTitleBytes = 1024
	// MaxTagsBytes 是所有标签合计的最大字节数，与 ntfy 一致。
	MaxTagsBytes = 512
	// MaxActions 是单条消息允许的动作数量上限。
	MaxActions = 3
	// MaxSequenceIDBytes 是 sequence ID 的最大长度。
	MaxSequenceIDBytes = 64
)

// ErrInvalidPriority 表示优先级无法解析。
var ErrInvalidPriority = errors.New("invalid priority")

var (
	topicPattern          = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)
	messageIDPattern      = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)
	actionsKeyPattern     = regexp.MustCompile(`^([-.\w]+)\s*=\s*`)
	actionSimpleFormatSet = map[string]bool{"action": true, "label": true, "clear": true, "url": true, "method": true, "body": true, "value": true, "intent": true}
)

const idAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// ValidTopicName 校验协议主题名。
func ValidTopicName(name string) bool {
	return topicPattern.MatchString(name)
}

// ValidSequenceID 校验 sequence ID，字符集与主题名一致。
func ValidSequenceID(id string) bool {
	return len(id) <= MaxSequenceIDBytes && topicPattern.MatchString(id)
}

// ValidMessageID 校验消息 ID：字母数字组成，最长 64 个字符。
func ValidMessageID(id string) bool {
	return messageIDPattern.MatchString(id)
}

// ValidHTTPURL 判断字符串是否是绝对 http(s) 地址。
func ValidHTTPURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	return parsed.Host != ""
}

// ParsePriority 将优先级名称或数字解析为 1-5；空字符串返回 0（未设置）。
func ParsePriority(value string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return 0, nil
	case "1", "min":
		return 1, nil
	case "2", "low":
		return 2, nil
	case "3", "default":
		return 3, nil
	case "4", "high":
		return 4, nil
	case "5", "max", "urgent":
		return 5, nil
	default:
		return 0, ErrInvalidPriority
	}
}

// NormalizePriority 把未设置的优先级（0）归一为默认值 3，并校验范围。
func NormalizePriority(priority int) (int, error) {
	if priority == 0 {
		return 3, nil
	}
	if priority < 1 || priority > 5 {
		return 0, ErrInvalidPriority
	}
	return priority, nil
}

// ParseTags 解析逗号分隔的标签并校验总字节数。
func ParseTags(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	tags := make([]string, 0, 4)
	total := 0
	for _, tag := range strings.Split(value, ",") {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if !utf8.ValidString(tag) {
			return nil, errors.New("tags must be UTF-8 encoded")
		}
		total += len(tag)
		tags = append(tags, tag)
	}
	if total > MaxTagsBytes {
		return nil, fmt.Errorf("tags must not exceed %d bytes", MaxTagsBytes)
	}
	return tags, nil
}

// ValidateTags 校验已解析的标签总量。
func ValidateTags(tags []string) error {
	total := 0
	for _, tag := range tags {
		if !utf8.ValidString(tag) {
			return errors.New("tags must be UTF-8 encoded")
		}
		total += len(tag)
	}
	if total > MaxTagsBytes {
		return fmt.Errorf("tags must not exceed %d bytes", MaxTagsBytes)
	}
	return nil
}

// ValidateTitle 校验标题字节数。
func ValidateTitle(title string) error {
	if !utf8.ValidString(title) {
		return errors.New("title must be UTF-8 encoded")
	}
	if len(title) > MaxTitleBytes {
		return fmt.Errorf("title must not exceed %d bytes", MaxTitleBytes)
	}
	return nil
}

// ParseBool 解析 ntfy 的布尔取值；无法识别的值按 false 处理。
func ParseBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "yes", "true":
		return true
	default:
		return false
	}
}

// ParseActions 解析 JSON 数组或 ntfy 简单格式的动作串。
func ParseActions(value string) ([]*Action, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	var (
		actions []*Action
		err     error
	)
	if strings.HasPrefix(value, "[") {
		if err = json.Unmarshal([]byte(value), &actions); err != nil {
			return nil, fmt.Errorf("actions JSON: %w", err)
		}
	} else {
		actions, err = parseSimpleActions(value)
		if err != nil {
			return nil, err
		}
	}
	if err := ValidateActions(actions); err != nil {
		return nil, err
	}
	return actions, nil
}

// ValidateActions 补齐动作 ID 并校验动作类型、必填字段和数量。
func ValidateActions(actions []*Action) error {
	if len(actions) > MaxActions {
		return fmt.Errorf("only %d actions allowed", MaxActions)
	}
	for _, action := range actions {
		if action == nil {
			return errors.New("action must not be null")
		}
		if action.ID == "" {
			action.ID = NewIDLen(10)
		}
		action.Action = strings.ToLower(strings.TrimSpace(action.Action))
		action.Method = strings.ToUpper(strings.TrimSpace(action.Method))
		if err := validateAction(action); err != nil {
			return err
		}
	}
	return nil
}

func validateAction(action *Action) error {
	switch action.Action {
	case "view", "http":
		if action.Label == "" {
			return errors.New("parameter 'label' is required")
		}
		if action.URL == "" {
			return fmt.Errorf("parameter 'url' is required for action '%s'", action.Action)
		}
		if !ValidHTTPURL(action.URL) {
			return fmt.Errorf("parameter 'url' must be an absolute http(s) URL")
		}
		if action.Action == "http" {
			if action.Method == "" {
				action.Method = "POST"
			}
			if (action.Method == "GET" || action.Method == "HEAD") && action.Body != "" {
				return fmt.Errorf("parameter 'body' cannot be set if method is %s", action.Method)
			}
		}
	case "copy":
		if action.Label == "" {
			return errors.New("parameter 'label' is required")
		}
		if action.Value == "" {
			return errors.New("parameter 'value' is required for action 'copy'")
		}
	case "broadcast":
		return errors.New("action 'broadcast' is not supported")
	default:
		return fmt.Errorf("parameter 'action' cannot be '%s', valid values are 'view', 'http' and 'copy'", action.Action)
	}
	return nil
}

// NewID 生成 12 位消息 ID。
func NewID() string {
	return NewIDLen(12)
}

// NewIDLen 生成指定长度的随机字母数字 ID。
func NewIDLen(length int) string {
	buf := make([]byte, length)
	if _, err := rand.Read(buf); err == nil {
		out := make([]byte, length)
		for i, value := range buf {
			out[i] = idAlphabet[int(value)%len(idAlphabet)]
		}
		return string(out)
	}
	// crypto/rand 读取失败的极端情况下退化为时间戳，保证 ID 非空。
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

type actionParser struct {
	input string
	pos   int
}

func parseSimpleActions(input string) ([]*Action, error) {
	if !utf8.ValidString(input) {
		return nil, errors.New("actions must be UTF-8 encoded")
	}
	parser := &actionParser{input: input}
	actions := make([]*Action, 0, 2)
	for !parser.eof() {
		action, err := parser.parseAction()
		if err != nil {
			return nil, err
		}
		actions = append(actions, action)
	}
	return actions, nil
}

func (p *actionParser) parseAction() (*Action, error) {
	action := &Action{Headers: make(map[string]string), Extras: make(map[string]string)}
	section := 0
	for {
		key, value, last, err := p.parseSection()
		if err != nil {
			return nil, err
		}
		if err := populateAction(action, section, key, value); err != nil {
			return nil, err
		}
		p.slurpSpaces()
		if last {
			return action, nil
		}
		section++
	}
}

func populateAction(action *Action, section int, key, value string) error {
	if key == "" {
		switch section {
		case 0:
			key = "action"
		case 1:
			key = "label"
		case 2:
			if action.Action == "copy" {
				key = "value"
			} else {
				key = "url"
			}
		}
	}
	if key == "" {
		return fmt.Errorf("term '%s' unknown", value)
	}
	if strings.HasPrefix(key, "headers.") {
		action.Headers[strings.TrimPrefix(key, "headers.")] = value
		return nil
	}
	if strings.HasPrefix(key, "extras.") {
		action.Extras[strings.TrimPrefix(key, "extras.")] = value
		return nil
	}
	lowerKey := strings.ToLower(key)
	// 兼容 "action=view" 这类显式键名。
	if !actionSimpleFormatSet[lowerKey] && !strings.HasPrefix(lowerKey, "headers.") && !strings.HasPrefix(lowerKey, "extras.") {
		return fmt.Errorf("key '%s' unknown", key)
	}
	switch lowerKey {
	case "action":
		action.Action = value
	case "label":
		action.Label = value
	case "clear":
		lower := strings.ToLower(value)
		if !isBoolValue(lower) {
			return fmt.Errorf("parameter 'clear' cannot be '%s', only boolean values are allowed (true/yes/1/false/no/0)", value)
		}
		action.Clear = ParseBool(lower)
	case "url":
		action.URL = value
	case "method":
		action.Method = value
	case "body":
		action.Body = value
	case "value":
		action.Value = value
	case "intent":
		action.Intent = value
	}
	return nil
}

func (p *actionParser) parseSection() (key, value string, last bool, err error) {
	p.slurpSpaces()
	key = p.parseKey()
	r, width := p.peek()
	if isSectionEnd(r) {
		p.pos += width
		return key, "", isLastSection(r), nil
	}
	if r == '"' || r == '\'' {
		value, last, err = p.parseQuotedValue(r)
		return key, value, last, err
	}
	value, last = p.parseValue()
	return key, value, last, nil
}

func (p *actionParser) parseKey() string {
	matches := actionsKeyPattern.FindStringSubmatch(p.input[p.pos:])
	if len(matches) == 2 {
		p.pos += len(matches[0])
		return matches[1]
	}
	return ""
}

func (p *actionParser) parseValue() (value string, last bool) {
	start := p.pos
	for {
		r, width := p.peek()
		if isSectionEnd(r) {
			last = isLastSection(r)
			value = strings.TrimSpace(p.input[start:p.pos])
			p.pos += width
			return value, last
		}
		p.pos += width
	}
}

func (p *actionParser) parseQuotedValue(quote rune) (value string, last bool, err error) {
	p.pos++
	start := p.pos
	var previous rune
	for {
		r, width := p.peek()
		if r == 0 {
			return "", false, fmt.Errorf("unexpected end of input, quote started at position %d", start)
		}
		if r == quote && previous != '\\' {
			value = strings.ReplaceAll(p.input[start:p.pos], "\\"+string(quote), string(quote))
			p.pos += width
			p.slurpSpaces()
			end, endWidth := p.peek()
			if !isSectionEnd(end) {
				return "", false, fmt.Errorf("unexpected character '%c' at position %d", end, p.pos)
			}
			p.pos += endWidth
			return value, isLastSection(end), nil
		}
		previous = r
		p.pos += width
	}
}

func (p *actionParser) slurpSpaces() {
	for {
		r, width := p.peek()
		if r == 0 || !isSpace(r) {
			return
		}
		p.pos += width
	}
}

func (p *actionParser) peek() (rune, int) {
	if p.eof() {
		return 0, 0
	}
	return utf8.DecodeRuneInString(p.input[p.pos:])
}

func (p *actionParser) eof() bool {
	return p.pos >= len(p.input)
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == '\n'
}

func isSectionEnd(r rune) bool {
	return r == 0 || r == ';' || r == ','
}

func isLastSection(r rune) bool {
	return r == 0 || r == ';'
}

func isBoolValue(value string) bool {
	switch value {
	case "1", "yes", "true", "0", "no", "false":
		return true
	default:
		return false
	}
}
