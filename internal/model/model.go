package model

import "strings"

const (
	EventOpen        = "open"
	EventKeepalive   = "keepalive"
	EventMessage     = "message"
	EventDelete      = "message_delete"
	EventClear       = "message_clear"
	EventRead        = "message_read"
	EventUpdate      = "message_update"
	EventTopicUpdate = "topic_update"
	EventDelivery    = "delivery"
	EventHello       = "hello"
)

// Action is an ntfy action button. The JSON shape is deliberately identical
// to ntfy's action object so existing clients can consume it unchanged.
type Action struct {
	ID      string            `json:"id,omitempty"`
	Action  string            `json:"action"`
	Label   string            `json:"label"`
	Clear   bool              `json:"clear,omitempty"`
	URL     string            `json:"url,omitempty"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	Intent  string            `json:"intent,omitempty"`
	Extras  map[string]string `json:"extras,omitempty"`
	Value   string            `json:"value,omitempty"`
}

type Attachment struct {
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Expires int64  `json:"expires,omitempty"`
	URL     string `json:"url"`
}

// Message is the ntfy wire format. Extra fields are only used by the admin
// API and are omitted from ntfy endpoints through AdminMessage.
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
	Actions     []Action    `json:"actions,omitempty"`
	Attachment  *Attachment `json:"attachment,omitempty"`
	ContentType string      `json:"content_type,omitempty"`
	Encoding    string      `json:"encoding,omitempty"`
}

// AdminMessage is the richer representation used by the web app and bridge.
// Embedded Message fields stay flat on the wire.
type AdminMessage struct {
	Message
	Seq        int64  `json:"seq"`
	Source     string `json:"source,omitempty"`
	SourceKind string `json:"source_kind,omitempty"`
	Pinned     bool   `json:"pinned"`
	Read       bool   `json:"read"`
	ReadAt     int64  `json:"read_at,omitempty"`
	CreatedAt  int64  `json:"created_at"`
	DeliverAt  int64  `json:"deliver_at"`
	Scheduled  bool   `json:"scheduled"`
	Ephemeral  bool   `json:"ephemeral,omitempty"`
	UserAgent  string `json:"user_agent,omitempty"`
	SenderIP   string `json:"-"`
	LocalPath  string `json:"-"`
}

type Topic struct {
	ID               string `json:"id"`
	Description      string `json:"description"`
	Color            string `json:"color"`
	RetentionSeconds int64  `json:"retention_seconds"` // -1 inherit, 0 forever, >0 TTL
	MaxMessages      int64  `json:"max_messages"`      // 0 unlimited
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
	LastMessageAt    int64  `json:"last_message_at"`
	MessageCount     int64  `json:"message_count"`
	UnreadCount      int64  `json:"unread_count"`
}

type Source struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Token        string `json:"token,omitempty"`
	DefaultTopic string `json:"default_topic"`
	Enabled      bool   `json:"enabled"`
	CreatedAt    int64  `json:"created_at"`
	LastSeenAt   int64  `json:"last_seen_at"`
	MessageCount int64  `json:"message_count"`
}

type Route struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	MatchTopic  string `json:"match_topic"`  // exact, "*" or glob with *
	MatchSource string `json:"match_source"` // exact or empty
	MinPriority int    `json:"min_priority"`
	TargetType  string `json:"target_type"` // webhook | ntfy
	TargetURL   string `json:"target_url"`
	Secret      string `json:"secret,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

type Delivery struct {
	ID           int64  `json:"id"`
	MessageID    string `json:"message_id"`
	RouteID      string `json:"route_id"`
	RouteName    string `json:"route_name,omitempty"`
	Topic        string `json:"topic"`
	Status       string `json:"status"` // pending, sent, failed
	Attempts     int    `json:"attempts"`
	NextAttempt  int64  `json:"next_attempt_at"`
	LastError    string `json:"last_error,omitempty"`
	ResponseCode int    `json:"response_code,omitempty"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

type Settings struct {
	InstanceName            string `json:"instance_name"`
	DefaultRetentionSeconds int64  `json:"default_retention_seconds"`
	DefaultMaxMessages      int64  `json:"default_max_messages"`
	AdminToken              string `json:"-"`
}

type PublishInput struct {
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
	Actions    []Action
	Delay      string
	Cache      bool
	Retain     string
	Pin        bool
	SequenceID string
	Source     string
	SourceKind string
	BodyBytes  []byte
	UserAgent  string
	RemoteIP   string
}

func NormalizeTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}
