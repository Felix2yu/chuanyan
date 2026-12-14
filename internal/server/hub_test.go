package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func createTokenFor(t *testing.T, handler http.Handler, cookie *http.Cookie, name string, permissions []string, patterns []string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"name": name, "permissions": permissions, "topic_patterns": patterns,
	})
	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/tokens", string(body), cookie, "")
	var token struct {
		Token string `json:"token"`
	}
	decodeData(t, recorder, env, &token)
	return token.Token
}

func hubRequest(t *testing.T, handler http.Handler, method, path, token, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func decodeHubMessage(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	return payload.Data
}

func TestHubPublishReadAndState(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "hub-app", []string{"publish", "subscribe"}, []string{"hub"})
	other := createTokenFor(t, handler, cookie, "other-app", []string{"publish", "subscribe"}, []string{"other"})

	stateRecorder := hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/hub/messages", token,
		`{"kind":"state","key":"battery","payload":{"pct":80}}`, nil)
	state := decodeHubMessage(t, stateRecorder)
	if state["kind"] != "state" || state["content_type"] != "application/json" {
		t.Fatalf("状态消息字段异常: %+v", state)
	}
	if state["message"] != `{"pct":80}` {
		t.Fatalf("payload 未压缩保存: %v", state["message"])
	}

	current := decodeHubMessage(t, hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/hub/state/battery", token, "", nil))
	if current["id"] != state["id"] {
		t.Fatalf("状态读取异常: %+v", current)
	}

	// 同一状态键后写覆盖前写，但消息列表保留历史。
	update := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/hub/messages", token,
		`{"kind":"state","key":"battery","payload":{"pct":70}}`, nil))
	if update["id"] == state["id"] {
		t.Fatal("状态更新应产生新消息")
	}
	current = decodeHubMessage(t, hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/hub/state/battery", token, "", nil))
	if current["id"] != update["id"] {
		t.Fatalf("状态应取最新值: %+v", current)
	}

	event := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/hub/messages", token,
		`{"kind":"event","title":"部署完成","message":"done"}`, nil))
	if event["kind"] != "event" {
		t.Fatalf("事件类别异常: %+v", event)
	}

	var page struct {
		Data struct {
			Messages []map[string]any `json:"messages"`
			Next     int64            `json:"next"`
		} `json:"data"`
	}
	recorder := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/hub/messages?after=0", token, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("读取消息状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	// 状态只保留最新投影，历史修订不出现在消费面；事件各占一条。
	if len(page.Data.Messages) != 2 || page.Data.Next == 0 {
		t.Fatalf("消息列表 = %d 条，next=%d", len(page.Data.Messages), page.Data.Next)
	}
	if page.Data.Messages[0]["kind"] != "state" || page.Data.Messages[1]["kind"] != "event" {
		t.Fatalf("消息顺序或类别异常: %+v", page.Data.Messages)
	}

	forbidden := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/hub/messages", other, "", nil)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("越权读取状态 = %d，期望 403", forbidden.Code)
	}
}

func TestHubIdempotentPublish(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "idem-app", []string{"publish", "subscribe"}, []string{"hub"})

	headers := map[string]string{"Idempotency-Key": "req-42"}
	first := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/hub/messages", token,
		`{"kind":"event","message":"once"}`, headers))
	second := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/hub/messages", token,
		`{"kind":"event","message":"once"}`, headers))
	if first["id"] != second["id"] {
		t.Fatalf("幂等重放应返回同一消息: %v vs %v", first["id"], second["id"])
	}

	var page struct {
		Data struct {
			Messages []map[string]any `json:"messages"`
		} `json:"data"`
	}
	recorder := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/hub/messages?after=0", token, "", nil)
	_ = json.Unmarshal(recorder.Body.Bytes(), &page)
	if len(page.Data.Messages) != 1 {
		t.Fatalf("幂等键应阻止重复落库，实际 %d 条", len(page.Data.Messages))
	}
}

func TestHubEventsReplayAndLive(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "sub-app", []string{"publish", "subscribe"}, []string{"hub"})

	first := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/hub/messages", token,
		`{"kind":"state","key":"disk","payload":{"pct":90}}`, nil))

	server := httptest.NewServer(handler)
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/hub/topics/hub/events?since=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("连接中枢事件失败: %v", err)
	}
	defer response.Body.Close()
	if response.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("Content-Type = %q", response.Header.Get("Content-Type"))
	}

	data := make(chan string, 16)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				data <- strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	next := func() string {
		select {
		case value := <-data:
			return value
		case <-time.After(4 * time.Second):
			t.Fatal("等待中枢事件超时")
			return ""
		}
	}

	open := next()
	if !strings.Contains(open, "protocol") {
		t.Fatalf("首个事件应为 open: %s", open)
	}
	replayed := next()
	if !strings.Contains(replayed, first["id"].(string)) {
		t.Fatalf("回放缺少既有消息: %s", replayed)
	}

	second := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/hub/messages", token,
		`{"kind":"event","message":"live"}`, nil))
	live := next()
	if !strings.Contains(live, second["id"].(string)) {
		t.Fatalf("实时事件缺少新消息: %s", live)
	}
}

func TestHubStatsAndApps(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "fleet-app", []string{"publish", "subscribe"}, []string{"fleet"})

	decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/fleet/messages", token,
		`{"kind":"event","message":"one"}`, nil))

	statsRecorder, statsEnv := doJSON(t, handler, http.MethodGet, "/api/v1/hub/stats", "", cookie, "")
	var stats struct {
		Topics []struct {
			Topic             string `json:"topic"`
			LastSeq           int64  `json:"last_seq"`
			Subscribers       int    `json:"subscribers"`
			Lag               int64  `json:"lag"`
			PublishedLastHour int64  `json:"published_last_hour"`
		} `json:"topics"`
		Subscribers int `json:"subscribers"`
	}
	decodeData(t, statsRecorder, statsEnv, &stats)
	found := false
	for _, topic := range stats.Topics {
		if topic.Topic == "fleet" {
			found = true
			if topic.LastSeq == 0 || topic.PublishedLastHour < 1 || topic.Lag != 0 || topic.Subscribers != 0 {
				t.Fatalf("中枢统计异常: %+v", topic)
			}
		}
	}
	if !found {
		t.Fatalf("统计缺少 fleet 主题: %+v", stats.Topics)
	}

	appsRecorder, appsEnv := doJSON(t, handler, http.MethodGet, "/api/v1/hub/apps", "", cookie, "")
	var apps struct {
		Apps []struct {
			Name      string   `json:"name"`
			Published int64    `json:"published"`
			Topics    []string `json:"topics"`
			Revoked   bool     `json:"revoked"`
		} `json:"apps"`
	}
	decodeData(t, appsRecorder, appsEnv, &apps)
	found = false
	for _, app := range apps.Apps {
		if app.Name == "fleet-app" {
			found = true
			if app.Published < 1 || app.Revoked || len(app.Topics) != 1 || app.Topics[0] != "fleet" {
				t.Fatalf("应用注册表异常: %+v", app)
			}
		}
	}
	if !found {
		t.Fatalf("注册表缺少 fleet-app: %+v", apps.Apps)
	}

	// 非管理员不能读取中枢统计。
	forbidden := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/stats", token, "", nil)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("非管理员统计状态 = %d，期望 403", forbidden.Code)
	}
}

func TestHubEventsDefaultIsLiveOnly(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "live-app", []string{"publish", "subscribe"}, []string{"live"})

	old := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/live/messages", token,
		`{"kind":"event","message":"old"}`, nil))

	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/hub/topics/live/events", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	data := make(chan string, 8)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				data <- strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	select {
	case <-data:
		// 第一个 data 是 open 事件。
	case <-time.After(3 * time.Second):
		t.Fatal("等待 open 事件超时")
	}
	select {
	case payload := <-data:
		if strings.Contains(payload, old["id"].(string)) {
			t.Fatalf("默认订阅不应回放历史: %s", payload)
		}
	case <-time.After(300 * time.Millisecond):
		// 没有回放是正确的。
	}

	fresh := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/live/messages", token,
		`{"kind":"event","message":"new"}`, nil))
	select {
	case payload := <-data:
		if !strings.Contains(payload, fresh["id"].(string)) {
			t.Fatalf("实时事件应包含新消息: %s", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待实时事件超时")
	}
}

// 订阅端要能收到状态控制事件：历史 /messages 只含普通消息，这些事件只存在于实时流。
func TestHubEventsForwardStateChanges(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "state-app", []string{"publish", "subscribe"}, []string{"state-topic"})

	published := decodeHubMessage(t, hubRequest(t, handler, http.MethodPost,
		"/api/v1/hub/topics/state-topic/messages", token, `{"message":"x"}`, nil))
	id, _ := published["id"].(string)

	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/hub/topics/state-topic/events", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	data := make(chan string, 8)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				data <- strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	select {
	case <-data: // open
	case <-time.After(3 * time.Second):
		t.Fatal("等待 open 事件超时")
	}

	for _, action := range []string{"read", "unread"} {
		body := `{"read":true}`
		if action == "unread" {
			body = `{"read":false}`
		}
		recorder := hubRequest(t, handler, http.MethodPut, "/api/v1/messages/"+id+"/read", testAdminToken, body, nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("标记 %s 失败: %d %s", action, recorder.Code, recorder.Body.String())
		}
		select {
		case payload := <-data:
			want := `"event":"message_clear"`
			if action == "unread" {
				want = `"event":"message_unread"`
			}
			if !strings.Contains(payload, want) {
				t.Fatalf("%s 应推送 %s，实际 %s", action, want, payload)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("等待 %s 事件超时", action)
		}
	}
}

func TestHubStateSnapshot(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "snap-app", []string{"publish", "subscribe"}, []string{"snap"})

	decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/snap/messages", token,
		`{"kind":"state","key":"a","payload":{"v":1}}`, nil))
	decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/snap/messages", token,
		`{"kind":"state","key":"b","payload":{"v":2}}`, nil))
	// a 被更新；快照只应包含最新值。
	decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/snap/messages", token,
		`{"kind":"state","key":"a","payload":{"v":3}}`, nil))
	decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/snap/messages", token,
		`{"kind":"event","message":"not state"}`, nil))

	recorder := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/snap/state", token, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("快照状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Data struct {
			States []struct {
				SequenceID string `json:"sequence_id"`
				Message    string `json:"message"`
				Kind       string `json:"kind"`
			} `json:"states"`
			Count int `json:"count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Count != 2 || len(payload.Data.States) != 2 {
		t.Fatalf("快照条数 = %d，期望 2", payload.Data.Count)
	}
	values := map[string]string{}
	for _, state := range payload.Data.States {
		values[state.SequenceID] = state.Message
	}
	if values["a"] != `{"v":3}` || values["b"] != `{"v":2}` {
		t.Fatalf("快照内容异常: %+v", values)
	}
	if payload.Data.States[0].Kind != "state" {
		t.Fatalf("快照类别异常: %+v", payload.Data.States[0])
	}
}
