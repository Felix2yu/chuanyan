package realtime

import (
	"sync"

	"github.com/Felix2yu/chuanyan/internal/model"
)

type Event struct {
	Event     string              `json:"event"`
	Message   *model.AdminMessage `json:"message,omitempty"`
	Topic     string              `json:"topic,omitempty"`
	ID        string              `json:"id,omitempty"`
	TopicObj  *model.Topic        `json:"topic_data,omitempty"`
	Delivery  *model.Delivery     `json:"delivery,omitempty"`
	Time      int64               `json:"time"`
	AdminOnly bool                `json:"-"`
}

type Subscription struct {
	hub    *Hub
	id     int64
	all    bool
	topics map[string]bool
	C      chan Event
	once   sync.Once
}

func (s *Subscription) Close() {
	s.once.Do(func() {
		s.hub.unsubscribe(s.id)
	})
}

type Hub struct {
	mu     sync.RWMutex
	nextID int64
	subs   map[int64]*Subscription
	drop   int64
}

func NewHub() *Hub {
	return &Hub{subs: make(map[int64]*Subscription)}
}

func (h *Hub) Subscribe(topics []string, all bool) *Subscription {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	set := make(map[string]bool, len(topics))
	for _, t := range topics {
		set[t] = true
	}
	sub := &Subscription{
		hub:    h,
		id:     h.nextID,
		all:    all,
		topics: set,
		C:      make(chan Event, 128),
	}
	h.subs[sub.id] = sub
	return sub
}

func (h *Hub) unsubscribe(id int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, id)
}

func (h *Hub) Broadcast(ev Event) {
	h.mu.RLock()
	subs := make([]*Subscription, 0, len(h.subs))
	for _, s := range h.subs {
		if s.all || ev.Topic == "" || s.topics[ev.Topic] {
			subs = append(subs, s)
		}
	}
	h.mu.RUnlock()
	for _, s := range subs {
		if ev.AdminOnly && !s.all {
			continue
		}
		select {
		case s.C <- ev:
		default:
			// A slow browser must not back-pressure publishers. It will
			// reconnect and replay from the database.
			h.mu.Lock()
			h.drop++
			h.mu.Unlock()
		}
	}
}

func (h *Hub) SubscriberCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}

func (h *Hub) Dropped() int64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.drop
}
