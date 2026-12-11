package ntfy

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/model"
)

func TestMessageReadRealtimeAndReplay(t *testing.T) {
	env := newTestEnv(t)
	_, first := env.do(t, http.MethodPost, "/inbox", "one", testAdminToken, nil)
	if first.ID == "" {
		t.Fatal("发布消息失败")
	}

	base := newStreamServer(t, env)
	resp, cancel := openStream(t, base+"/inbox/json?since=none", testAdminToken)
	defer cancel()
	reader := newFrameReader(resp.Body)
	if open := decodeFrame(t, mustFrame(t, reader)); open.Event != "open" {
		t.Fatalf("open 帧异常: %+v", open)
	}
	waitFor(t, func() bool { return env.hub.Count() == 1 })

	recorder, control := env.do(t, http.MethodPut, "/inbox/"+first.ID+"/read", "", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("标记已读状态码 = %d", recorder.Code)
	}
	if control.Event != model.EventClear || control.SequenceID != first.ID {
		t.Fatalf("已读控制事件异常: %+v", control)
	}
	live := decodeFrame(t, mustFrame(t, reader))
	if live.Event != model.EventClear || live.ID != control.ID {
		t.Fatalf("实时控制事件异常: %+v", live)
	}

	stored, err := env.store.CurrentMessageBySequence(context.Background(), "inbox", first.ID)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if stored.ReadAt == nil {
		t.Fatal("已读状态未写入投影")
	}

	// 回放应同时包含普通消息与 message_clear 控制事件。
	replay, replayCancel := openStream(t, base+"/inbox/json?since=all&poll=1", testAdminToken)
	defer replayCancel()
	replayReader := newFrameReader(replay.Body)
	if open := decodeFrame(t, mustFrame(t, replayReader)); open.Event != "open" {
		t.Fatalf("回放 open 帧异常: %+v", open)
	}
	var sawMessage, sawClear bool
	for {
		frame, ok := replayReader.next(t)
		if !ok {
			break
		}
		msg := decodeFrame(t, frame)
		switch msg.Event {
		case model.EventMessage:
			sawMessage = true
		case model.EventClear:
			sawClear = true
		}
	}
	if !sawMessage || !sawClear {
		t.Fatalf("回放应包含消息与控制事件，得到 message=%v clear=%v", sawMessage, sawClear)
	}
}

func TestMessageDeleteHidesFromListAndReplays(t *testing.T) {
	env := newTestEnv(t)
	_, first := env.do(t, http.MethodPost, "/inbox", "one", testAdminToken, nil)
	_, second := env.do(t, http.MethodPost, "/inbox", "two", testAdminToken, nil)

	recorder, control := env.do(t, http.MethodDelete, "/inbox/"+first.ID, "", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("删除状态码 = %d", recorder.Code)
	}
	if control.Event != model.EventDelete || control.SequenceID != first.ID {
		t.Fatalf("删除控制事件异常: %+v", control)
	}
	if _, err := env.store.CurrentMessageBySequence(context.Background(), "inbox", first.ID); err == nil {
		t.Fatal("删除后不应再返回当前投影")
	}

	base := newStreamServer(t, env)
	resp, cancel := openStream(t, base+"/inbox/json?since=all&poll=1", testAdminToken)
	defer cancel()
	reader := newFrameReader(resp.Body)
	decodeFrame(t, mustFrame(t, reader))
	events := make(map[string]string)
	for {
		frame, ok := reader.next(t)
		if !ok {
			break
		}
		msg := decodeFrame(t, frame)
		events[msg.ID] = msg.Event
	}
	if events[second.ID] != model.EventMessage {
		t.Fatalf("未删除消息应在回放中，得到 %v", events)
	}
	if events[first.ID] != "" {
		t.Fatalf("已删除消息不应作为普通消息回放，得到事件 %q", events[first.ID])
	}
	if events[control.ID] != model.EventDelete {
		t.Fatalf("删除控制事件应可回放，得到 %v", events)
	}
}

func TestMessageStateAuthorizationAndMissing(t *testing.T) {
	env := newTestEnv(t)
	_, msg := env.do(t, http.MethodPost, "/inbox", "one", testAdminToken, nil)

	recorder, _ := env.do(t, http.MethodPut, "/inbox/"+msg.ID+"/read", "", "", nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("无凭据状态码 = %d，期望 401", recorder.Code)
	}

	publishOnly, _, err := env.auth.CreateToken(context.Background(), auth.CreateTokenInput{
		Name: "只写", Permissions: []string{auth.PermissionPublish}, TopicPatterns: []string{"*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	recorder, _ = env.do(t, http.MethodPut, "/inbox/"+msg.ID+"/read", "", publishOnly, nil)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("缺少订阅权限状态码 = %d，期望 403", recorder.Code)
	}
	recorder, _ = env.do(t, http.MethodDelete, "/inbox/"+msg.ID, "", publishOnly, nil)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("缺少管理权限删除状态码 = %d，期望 403", recorder.Code)
	}

	recorder, _ = env.do(t, http.MethodPut, "/inbox/missing0001/read", "", testAdminToken, nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("不存在的消息状态码 = %d，期望 404", recorder.Code)
	}
}

func TestMessageUnreadClearsReadState(t *testing.T) {
	env := newTestEnv(t)
	_, msg := env.do(t, http.MethodPost, "/inbox", "one", testAdminToken, nil)
	env.do(t, http.MethodPut, "/inbox/"+msg.ID+"/read", "", testAdminToken, nil)
	env.do(t, http.MethodPut, "/inbox/"+msg.ID+"/read?read=false", "", testAdminToken, nil)

	stored, err := env.store.CurrentMessageBySequence(context.Background(), "inbox", msg.ID)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if stored.ReadAt != nil {
		t.Fatalf("标记未读后 read_at 应为空，得到 %d", *stored.ReadAt)
	}
}

func TestMessageClearDismissesAndReplaysControlEvent(t *testing.T) {
	env := newTestEnv(t)
	_, msg := env.do(t, http.MethodPost, "/inbox", "one", testAdminToken, nil)

	recorder, control := env.do(t, http.MethodPut, "/inbox/"+msg.ID+"/clear", "", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("清除状态码 = %d", recorder.Code)
	}
	if control.Event != model.EventClear || control.SequenceID != msg.ID {
		t.Fatalf("清除控制事件异常: %+v", control)
	}
	if _, err := env.store.CurrentMessageBySequence(context.Background(), "inbox", msg.ID); err == nil {
		t.Fatal("清除后不应再返回当前投影")
	}

	base := newStreamServer(t, env)
	resp, cancel := openStream(t, base+"/inbox/json?since=all&poll=1", testAdminToken)
	defer cancel()
	reader := newFrameReader(resp.Body)
	decodeFrame(t, mustFrame(t, reader))
	found := false
	for {
		frame, ok := reader.next(t)
		if !ok {
			break
		}
		got := decodeFrame(t, frame)
		if got.ID == control.ID && got.Event == model.EventClear {
			found = true
		}
	}
	if !found {
		t.Fatal("清除控制事件应可回放")
	}
}

func TestDeleteMessageRemovesAttachmentDownload(t *testing.T) {
	env := newTestEnv(t)
	recorder, msg := env.do(t, http.MethodPut, "/files", "secret-bytes", testAdminToken, map[string]string{
		"X-Filename": "a.txt",
	})
	if recorder.Code != http.StatusOK || msg.Attachment == nil {
		t.Fatalf("上传附件失败: %d %+v", recorder.Code, msg)
	}
	key := attachmentKey(t, msg.Attachment.URL)
	if got := env.download(t, key, testAdminToken, nil); got.Code != http.StatusOK {
		t.Fatalf("删除前下载状态码 = %d", got.Code)
	}

	if recorder, _ := env.do(t, http.MethodDelete, "/files/"+msg.ID, "", testAdminToken, nil); recorder.Code != http.StatusOK {
		t.Fatalf("删除附件消息状态码 = %d", recorder.Code)
	}
	if got := env.download(t, key, testAdminToken, nil); got.Code != http.StatusNotFound {
		t.Fatalf("删除后下载状态码 = %d，期望 404", got.Code)
	}
}

func TestPublishAppliesTopicRetention(t *testing.T) {
	env := newTestEnvWith(t, func(cfg *config.Config) { cfg.RetentionSeconds = 3600 })
	_, msg := env.do(t, http.MethodPost, "/retained", "one", testAdminToken, nil)
	if msg.Expires == 0 {
		t.Fatal("继承全局有限保留时应返回 expires")
	}

	if _, err := env.store.SetTopicRetention(context.Background(), "retained", model.RetentionForever, 0, time.Now().Unix()); err != nil {
		t.Fatalf("设置主题永久失败: %v", err)
	}
	_, second := env.do(t, http.MethodPost, "/retained", "two", testAdminToken, nil)
	if second.Expires != 0 {
		t.Fatalf("主题永久时不应返回 expires，得到 %d", second.Expires)
	}

	if _, err := env.store.SetTopicRetention(context.Background(), "retained", model.RetentionDuration, 60, time.Now().Unix()); err != nil {
		t.Fatalf("设置主题自定义保留失败: %v", err)
	}
	_, third := env.do(t, http.MethodPost, "/retained", "three", testAdminToken, nil)
	if third.Expires == 0 || third.Expires > time.Now().Unix()+120 {
		t.Fatalf("主题自定义保留的 expires 异常: %d", third.Expires)
	}
}
