// Package stream 提供单进程实时事件枢纽：按主题分发、有界缓冲与慢消费者断开。
package stream

import (
	"sync"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// Hub 维护所有订阅者并向其分发已提交事件。
type Hub struct {
	mu          sync.RWMutex
	buffer      int
	nextID      int64
	subscribers map[int64]*Subscriber

	// pubMu 串行化 Publish 并保护复用的临时切片。
	pubMu   sync.Mutex
	targets []*Subscriber
	dropped []int64
}

// NewHub 创建事件枢纽；buffer 为每个订阅者的有界缓冲长度。
func NewHub(buffer int) *Hub {
	if buffer <= 0 {
		buffer = 32
	}
	return &Hub{buffer: buffer, subscribers: make(map[int64]*Subscriber)}
}

// Subscribe 注册订阅者；topics 为空表示订阅全部主题。
func (h *Hub) Subscribe(topics []string) *Subscriber {
	filter := make(map[string]struct{}, len(topics))
	for _, topic := range topics {
		filter[topic] = struct{}{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	sub := &Subscriber{id: h.nextID, hub: h, topics: filter, ch: make(chan model.Message, h.buffer)}
	h.subscribers[sub.id] = sub
	return sub
}

// Publish 以非阻塞方式分发事件；缓冲已满的订阅者会被断开，迫使客户端用 since 恢复。
func (h *Hub) Publish(msg model.Message) {
	h.pubMu.Lock()
	defer h.pubMu.Unlock()
	h.targets = h.targets[:0]
	h.dropped = h.dropped[:0]

	h.mu.RLock()
	for _, sub := range h.subscribers {
		if sub.matches(msg.Topic) {
			h.targets = append(h.targets, sub)
		}
	}
	h.mu.RUnlock()

	for _, sub := range h.targets {
		if !sub.deliver(msg) {
			h.dropped = append(h.dropped, sub.id)
		}
	}
	if len(h.dropped) == 0 {
		return
	}
	h.mu.Lock()
	for _, id := range h.dropped {
		delete(h.subscribers, id)
	}
	h.mu.Unlock()
}

// TopicCount 返回匹配某个主题的订阅者数量。
func (h *Hub) TopicCount(topic string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	count := 0
	for _, sub := range h.subscribers {
		if sub.matches(topic) {
			count++
		}
	}
	return count
}

// Count 返回当前订阅者数量，用于测试与监控。
func (h *Hub) Count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subscribers)
}

// Subscriber 是单个连接的事件队列。
type Subscriber struct {
	id     int64
	hub    *Hub
	topics map[string]struct{}
	ch     chan model.Message

	mu     sync.Mutex
	closed bool
}

// Messages 返回只读事件通道；通道关闭表示连接已被移除。
func (s *Subscriber) Messages() <-chan model.Message {
	return s.ch
}

// Close 幂等关闭订阅者并从枢纽移除。
func (s *Subscriber) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.ch)
	s.mu.Unlock()
	s.hub.remove(s.id)
}

func (h *Hub) remove(id int64) {
	h.mu.Lock()
	delete(h.subscribers, id)
	h.mu.Unlock()
}

// deliver 尝试入队；返回 false 表示该订阅者已被断开。
func (s *Subscriber) deliver(msg model.Message) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return true
	}
	select {
	case s.ch <- msg:
		return true
	default:
		s.closed = true
		close(s.ch)
		return false
	}
}

func (s *Subscriber) matches(topic string) bool {
	if len(s.topics) == 0 {
		return true
	}
	_, ok := s.topics[topic]
	return ok
}
