// Package model 定义与 ntfy 线协议一致的领域类型、字段解析与校验，不依赖 HTTP。
package model

// 事件类型，与 ntfy 线协议保持一致。
const (
	// EventMessage 表示一条普通消息。
	EventMessage = "message"
	// EventClear 表示已读/清除控制事件。
	EventClear = "message_clear"
	// EventDelete 表示删除控制事件。
	EventDelete = "message_delete"
)

// ContentTypeMarkdown 是 Markdown 正文的内容类型。
const ContentTypeMarkdown = "text/markdown"

// Attachment 是消息附件的线协议表示。
type Attachment struct {
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Expires int64  `json:"expires,omitempty"`
	URL     string `json:"url"`
}

// Action 是消息上的可执行动作按钮，字段与 ntfy 一致。
type Action struct {
	ID      string            `json:"id"`
	Action  string            `json:"action"`
	Label   string            `json:"label"`
	Clear   bool              `json:"clear"`
	URL     string            `json:"url,omitempty"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	Intent  string            `json:"intent,omitempty"`
	Extras  map[string]string `json:"extras,omitempty"`
	Value   string            `json:"value,omitempty"`
}

// Message 是发布响应与订阅输出共用的线协议消息。
type Message struct {
	ID          string      `json:"id"`
	SequenceID  string      `json:"sequence_id,omitempty"`
	Time        int64       `json:"time"`
	Expires     int64       `json:"expires,omitempty"`
	Event       string      `json:"event"`
	Topic       string      `json:"topic"`
	Title       string      `json:"title,omitempty"`
	Message     string      `json:"message,omitempty"`
	Priority    int         `json:"priority,omitempty"`
	Tags        []string    `json:"tags,omitempty"`
	Click       string      `json:"click,omitempty"`
	Icon        string      `json:"icon,omitempty"`
	Actions     []*Action   `json:"actions,omitempty"`
	Attachment  *Attachment `json:"attachment,omitempty"`
	ContentType string      `json:"content_type,omitempty"`
}

// ForJSON 返回线协议副本：sequence_id 与 id 相同时省略该字段。
func (m Message) ForJSON() Message {
	if m.SequenceID == m.ID {
		m.SequenceID = ""
	}
	return m
}

// IsControl 判断是否为控制事件。
func (m Message) IsControl() bool {
	return m.Event == EventClear || m.Event == EventDelete
}
