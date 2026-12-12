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
