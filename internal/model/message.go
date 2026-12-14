// Package model 定义传言内部的消息领域类型、字段解析与校验，不依赖 HTTP。
package model

// 事件类型用于区分普通消息与管理端控制事件。
// 每种状态变更都有独立事件名：控制事件自描述，订阅端不必回查就能知道发生了什么
// （历史上钉住、归档、取消已读都借用 message_clear，导致订阅端一律当成"已读"）。
const (
	// EventMessage 表示一条普通消息。
	EventMessage = "message"
	// EventClear 表示已读（含整主题已读、过期清除）。
	EventClear = "message_clear"
	// EventUnread 表示取消已读。
	EventUnread = "message_unread"
	// EventUpdate 表示钉住/归档等元数据变更，具体字段见 Message.State。
	EventUpdate = "message_update"
	// EventDelete 表示删除控制事件。
	EventDelete = "message_delete"
)

// Message.State 的取值，只在 EventUpdate 中携带。
const (
	StatePinned     = "pinned"
	StateUnpinned   = "unpinned"
	StateArchived   = "archived"
	StateUnarchived = "unarchived"
)

// ContentTypeMarkdown 是 Markdown 正文的内容类型。
const ContentTypeMarkdown = "text/markdown"

// ContentTypeJSON 是结构化载荷的内容类型。
const ContentTypeJSON = "application/json"

// 消息类别：事件通知、键值状态、命令与回执。
const (
	KindEvent   = "event"
	KindState   = "state"
	KindCommand = "command"
	KindResult  = "result"
)

// ValidKind 判断消息类别是否受支持。
func ValidKind(kind string) bool {
	switch kind {
	case KindEvent, KindState, KindCommand, KindResult:
		return true
	}
	return false
}

// Attachment 是消息附件的内部表示。
type Attachment struct {
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Expires int64  `json:"expires,omitempty"`
	URL     string `json:"url"`
}

// Action 是消息上的可执行动作按钮。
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

// Message 是存储、管理 API 与实时事件共用的消息投影。
type Message struct {
	ID string `json:"id"`
	// Seq 是内部自增序号，仅用于中枢订阅续传与消费滞后统计。
	Seq           int64       `json:"seq,omitempty"`
	SequenceID    string      `json:"sequence_id,omitempty"`
	Time          int64       `json:"time"`
	Expires       int64       `json:"expires,omitempty"`
	Event         string      `json:"event"`
	// State 只在 EventUpdate 中携带，说明这次变更的是哪个标志。
	State         string      `json:"state,omitempty"`
	Topic         string      `json:"topic"`
	Title         string      `json:"title,omitempty"`
	Message       string      `json:"message,omitempty"`
	Priority      int         `json:"priority,omitempty"`
	Tags          []string    `json:"tags,omitempty"`
	Click         string      `json:"click,omitempty"`
	Icon          string      `json:"icon,omitempty"`
	Actions       []*Action   `json:"actions,omitempty"`
	Attachment    *Attachment `json:"attachment,omitempty"`
	ContentType   string      `json:"content_type,omitempty"`
	Kind          string      `json:"kind,omitempty"`
	CorrelationID string      `json:"correlation_id,omitempty"`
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
	switch m.Event {
	case EventClear, EventUnread, EventUpdate, EventDelete:
		return true
	}
	return false
}
