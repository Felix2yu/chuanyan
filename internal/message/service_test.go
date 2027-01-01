package message

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

type ctxRecordingObserver struct {
	called bool
	ctxErr error
}

func (o *ctxRecordingObserver) Published(ctx context.Context, _ PublishInput, _ model.Message) {
	o.called = true
	o.ctxErr = ctx.Err()
}

func TestNotifyDetachesRequestCancellation(t *testing.T) {
	observer := &ctxRecordingObserver{}
	service := New(nil, 0, nil, WithObserver(observer))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	service.notify(ctx, PublishInput{}, model.Message{ID: "msg"})

	if !observer.called {
		t.Fatal("观察者未被调用")
	}
	if observer.ctxErr != nil {
		t.Fatalf("观察者上下文不应被取消: %v", observer.ctxErr)
	}
}

type countingPublisher struct {
	count int
}

func (p *countingPublisher) Publish(model.Message) {
	p.count++
}

func TestBulkStateChangesBroadcastOnce(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "chuanyan.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	publisher := &countingPublisher{}
	service := New(st, 0, publisher)

	for index := 0; index < 3; index++ {
		if _, err := service.Publish(context.Background(), PublishInput{
			Topic: "alerts", Message: "x", Cacheable: true,
		}); err != nil {
			t.Fatalf("发布失败: %v", err)
		}
	}
	publisher.count = 0

	if _, err := service.MarkTopicRead(context.Background(), "alerts"); err != nil {
		t.Fatalf("全部已读失败: %v", err)
	}
	if publisher.count != 1 {
		t.Fatalf("全部已读广播 %d 次，期望 1", publisher.count)
	}

	publisher.count = 0
	if _, err := service.ClearTopic(context.Background(), "alerts"); err != nil {
		t.Fatalf("清空主题失败: %v", err)
	}
	if publisher.count != 1 {
		t.Fatalf("清空主题广播 %d 次，期望 1", publisher.count)
	}
}

type eventRecorder struct {
	events []model.Message
}

func (r *eventRecorder) Publish(message model.Message) {
	r.events = append(r.events, message)
}

func (r *eventRecorder) last(t *testing.T) model.Message {
	t.Helper()
	if len(r.events) == 0 {
		t.Fatal("没有广播任何事件")
	}
	return r.events[len(r.events)-1]
}

// 每种状态变更都要发自己的事件名：钉住/归档借 message_clear 会让订阅端把元数据变更
// 误当成"已读"，取消已读更会反向标成已读。
func TestStateEventsAreSelfDescribing(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "chuanyan.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	recorder := &eventRecorder{}
	service := New(st, 0, recorder)
	ctx := context.Background()

	published, err := service.Publish(ctx, PublishInput{Topic: "alerts", Message: "x", Cacheable: true})
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	// 未指定 sequence 时服务端用消息 id 当槽位键，控制事件也以它为 target。
	sequence := published.SequenceID
	if sequence == "" {
		sequence = published.ID
	}
	recorder.events = nil

	if _, err := service.SetRead(ctx, "alerts", sequence, true); err != nil {
		t.Fatalf("标记已读失败: %v", err)
	}
	if event := recorder.last(t); event.Event != model.EventClear || event.SequenceID != sequence {
		t.Fatalf("已读事件 = %q/%q，期望 %q", event.Event, event.SequenceID, model.EventClear)
	}

	if _, err := service.SetRead(ctx, "alerts", sequence, false); err != nil {
		t.Fatalf("取消已读失败: %v", err)
	}
	if event := recorder.last(t); event.Event != model.EventUnread || event.SequenceID != sequence {
		t.Fatalf("取消已读事件 = %q，期望 %q", event.Event, model.EventUnread)
	}

	if err := service.SetPinned(ctx, "alerts", sequence, true); err != nil {
		t.Fatalf("钉住失败: %v", err)
	}
	if event := recorder.last(t); event.Event != model.EventUpdate || event.State != model.StatePinned {
		t.Fatalf("钉住事件 = %q/%q，期望 %q/%q", event.Event, event.State, model.EventUpdate, model.StatePinned)
	}

	if err := service.SetArchived(ctx, "alerts", sequence, true); err != nil {
		t.Fatalf("归档失败: %v", err)
	}
	if event := recorder.last(t); event.Event != model.EventUpdate || event.State != model.StateArchived {
		t.Fatalf("归档事件 = %q/%q，期望 %q/%q", event.Event, event.State, model.EventUpdate, model.StateArchived)
	}
}
