package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/store"
)

// scaleMessageCount 是规模测试的总消息数，覆盖 TR-13.1 的 10,000 条要求。
const scaleMessageCount = 10000

// scaleTopicCount 是规模测试的主题数量，每个主题均分消息。
const scaleTopicCount = 5

// TestScaleTenThousandMessages 在 10,000 条消息与多主题数据下验证主题统计、
// 搜索、游标分页与未读统计的正确性，并确认常规列表接口本机平均耗时低于 200ms。
func TestScaleTenThousandMessages(t *testing.T) {
	if testing.Short() {
		t.Skip("规模测试在 -short 模式下跳过")
	}
	handler, st := newAuthHandler(t)
	base := time.Now().Unix() - int64(scaleMessageCount)
	seedScaleMessages(t, st, base)

	// 概览：全部消息、未读与主题数量必须与写入数据一致。
	recorder, env := doTokenJSON(t, handler, http.MethodGet, "/api/v1/overview")
	var overview overviewView
	decodeData(t, recorder, env, &overview)
	if overview.Messages != scaleMessageCount || overview.Topics != scaleTopicCount {
		t.Fatalf("概览统计异常: messages=%d topics=%d", overview.Messages, overview.Topics)
	}
	if want := int64(scaleMessageCount - scaleMessageCount/10); overview.Unread != want {
		t.Fatalf("未读统计 = %d，期望 %d", overview.Unread, want)
	}

	// 主题列表：每个主题的消息与未读数必须准确。
	recorder, env = doTokenJSON(t, handler, http.MethodGet, "/api/v1/topics")
	var topics struct {
		Topics []topicView `json:"topics"`
	}
	decodeData(t, recorder, env, &topics)
	if len(topics.Topics) != scaleTopicCount {
		t.Fatalf("主题数量 = %d，期望 %d", len(topics.Topics), scaleTopicCount)
	}
	perTopic := int64(scaleMessageCount / scaleTopicCount)
	for _, topic := range topics.Topics {
		if topic.MessageCount != perTopic {
			t.Fatalf("主题 %s 消息数 = %d，期望 %d", topic.Name, topic.MessageCount, perTopic)
		}
		if want := perTopic - perTopic/10; topic.UnreadCount != want {
			t.Fatalf("主题 %s 未读数 = %d，期望 %d", topic.Name, topic.UnreadCount, want)
		}
	}

	// 关键词搜索只命中预置的 needle 消息。
	recorder, env = doTokenJSON(t, handler, http.MethodGet, "/api/v1/messages?q=needle&limit=200")
	var search messageListResponse
	decodeData(t, recorder, env, &search)
	if want := scaleMessageCount / 500; len(search.Items) != want {
		t.Fatalf("搜索命中 = %d，期望 %d", len(search.Items), want)
	}

	// 游标分页应无重复地遍历全部消息。
	seen := make(map[string]struct{}, scaleMessageCount)
	cursor := int64(0)
	for pages := 0; ; pages++ {
		if pages > scaleMessageCount {
			t.Fatal("分页出现死循环")
		}
		path := "/api/v1/messages?limit=200"
		if cursor > 0 {
			path += fmt.Sprintf("&cursor=%d", cursor)
		}
		recorder, env = doTokenJSON(t, handler, http.MethodGet, path)
		var page messageListResponse
		decodeData(t, recorder, env, &page)
		for _, item := range page.Items {
			if _, duplicate := seen[item.ID]; duplicate {
				t.Fatalf("分页出现重复消息 %s", item.ID)
			}
			seen[item.ID] = struct{}{}
		}
		if page.NextCursor == 0 {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != scaleMessageCount {
		t.Fatalf("分页遍历消息 = %d，期望 %d", len(seen), scaleMessageCount)
	}

	// 常规列表接口平均耗时必须低于 200ms（本机含 HTTP 处理与 JSON 编码）。
	// race 检测会放大执行时间，此时只验证正确性。
	if raceEnabled {
		t.Log("race 模式跳过耗时断言")
		return
	}
	paths := []string{
		"/api/v1/overview",
		"/api/v1/topics",
		"/api/v1/messages?limit=50",
		"/api/v1/messages?topic=alerts&limit=50",
		"/api/v1/messages?q=needle&limit=50",
		"/api/v1/messages?status=unread&priority=5&limit=50",
	}
	for _, path := range paths {
		avg := measureRequests(t, handler, path, 8)
		t.Logf("%s 平均耗时 %v", path, avg)
		if avg > 200*time.Millisecond {
			t.Fatalf("%s 平均耗时 %v，超过 200ms", path, avg)
		}
	}
}

// doTokenJSON 以管理员 Bearer 令牌调用管理 API。
func doTokenJSON(t *testing.T, handler http.Handler, method, path string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	return doJSON(t, handler, method, path, "", nil, testAdminToken)
}

// measureRequests 先预热一次，再重复请求并返回平均耗时。
func measureRequests(t *testing.T, handler http.Handler, path string, times int) time.Duration {
	t.Helper()
	doTokenJSON(t, handler, http.MethodGet, path)
	start := time.Now()
	for i := 0; i < times; i++ {
		recorder, env := doTokenJSON(t, handler, http.MethodGet, path)
		if recorder.Code != http.StatusOK || env.Error != nil {
			t.Fatalf("%s 请求失败: %d %s", path, recorder.Code, recorder.Body.String())
		}
	}
	return time.Since(start) / time.Duration(times)
}

// seedScaleMessages 用单个事务批量写入 10,000 条消息与投影，避免测试耗时过长。
// 每 10 条中有 1 条已读，每 500 条中恰好 1 条正文含 needle。
func seedScaleMessages(t *testing.T, st *store.Store, base int64) {
	t.Helper()
	ctx := context.Background()
	db := st.DB()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("开启事务失败: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	insertTopic, err := tx.PrepareContext(ctx, `INSERT INTO topics (name, created_at, updated_at, last_message_at) VALUES (?, ?, ?, ?)`)
	if err != nil {
		t.Fatalf("准备主题语句失败: %v", err)
	}
	defer insertTopic.Close()
	insertMessage, err := tx.PrepareContext(ctx, `
		INSERT INTO messages (id, topic_id, sequence_id, event, time, title, body, priority, tags_json, created_at)
		VALUES (?, ?, ?, 'message', ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		t.Fatalf("准备消息语句失败: %v", err)
	}
	defer insertMessage.Close()
	insertState, err := tx.PrepareContext(ctx, `
		INSERT INTO message_state (topic_id, sequence_id, current_message_id, read_at, pinned, updated_at)
		VALUES (?, ?, ?, ?, 0, ?)`)
	if err != nil {
		t.Fatalf("准备投影语句失败: %v", err)
	}
	defer insertState.Close()

	perTopic := scaleMessageCount / scaleTopicCount
	for topicIndex := 0; topicIndex < scaleTopicCount; topicIndex++ {
		name := fmt.Sprintf("scale-%d", topicIndex)
		if topicIndex == 0 {
			name = "alerts"
		}
		last := base + int64((topicIndex+1)*perTopic)
		result, err := insertTopic.ExecContext(ctx, name, base, last, last)
		if err != nil {
			t.Fatalf("写入主题失败: %v", err)
		}
		topicID, err := result.LastInsertId()
		if err != nil {
			t.Fatalf("读取主题 ID 失败: %v", err)
		}
		for index := 0; index < perTopic; index++ {
			global := topicIndex*perTopic + index
			id := fmt.Sprintf("scale-%05d", global)
			when := base + int64(global)
			title := fmt.Sprintf("规模消息 %d", global)
			body := "批量数据用于验证分页与索引"
			if global%500 == 0 {
				body += " needle"
			}
			tags := `["scale"]`
			if _, err := insertMessage.ExecContext(ctx, id, topicID, id, when, title, body, global%5+1, tags, when); err != nil {
				t.Fatalf("写入消息失败: %v", err)
			}
			var readAt any
			if global%10 == 0 {
				readAt = when
			}
			if _, err := insertState.ExecContext(ctx, topicID, id, id, readAt, when); err != nil {
				t.Fatalf("写入消息投影失败: %v", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("提交规模数据失败: %v", err)
	}
}
