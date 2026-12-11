package stream

import (
	"sync"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/model"
)

func messageAt(topic string) model.Message {
	return model.Message{Topic: topic, Event: model.EventMessage}
}

// TestSubscriberLifecycleReturnsToBaseline 验证反复订阅与关闭后订阅者数量回到基线。
func TestSubscriberLifecycleReturnsToBaseline(t *testing.T) {
	hub := NewHub(4)
	baseline := hub.Count()
	for round := 0; round < 20; round++ {
		subscribers := make([]*Subscriber, 0, 50)
		for index := 0; index < 50; index++ {
			subscribers = append(subscribers, hub.Subscribe([]string{"alerts"}))
		}
		if hub.Count() != baseline+50 {
			t.Fatalf("订阅后数量 = %d，期望 %d", hub.Count(), baseline+50)
		}
		for _, sub := range subscribers {
			sub.Close()
		}
		if hub.Count() != baseline {
			t.Fatalf("关闭后数量 = %d，基线 = %d", hub.Count(), baseline)
		}
	}
}

// TestSlowConsumerIsDropped 验证缓冲写满的慢消费者会被断开，且重复关闭安全。
func TestSlowConsumerIsDropped(t *testing.T) {
	hub := NewHub(1)
	sub := hub.Subscribe(nil)
	hub.Publish(messageAt("first"))
	if hub.Count() != 1 {
		t.Fatalf("首条消息后订阅者数量 = %d，期望 1", hub.Count())
	}
	hub.Publish(messageAt("second"))
	if hub.Count() != 0 {
		t.Fatalf("慢消费者应被断开，当前数量 = %d", hub.Count())
	}
	sub.Close()
	sub.Close()
	if hub.Count() != 0 {
		t.Fatalf("重复关闭后数量 = %d，期望 0", hub.Count())
	}
}

// TestConcurrentSubscribePublishClose 在并发订阅、发布与关闭下检查数据竞争与计数一致性。
func TestConcurrentSubscribePublishClose(t *testing.T) {
	hub := NewHub(8)
	var wg sync.WaitGroup
	for worker := 0; worker < 16; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := 0; round < 50; round++ {
				sub := hub.Subscribe([]string{"alerts", "build"})
				hub.Publish(messageAt("alerts"))
				sub.Close()
			}
		}()
	}
	wg.Wait()
	if got := hub.Count(); got != 0 {
		t.Fatalf("并发结束后订阅者数量 = %d，期望 0", got)
	}
}
