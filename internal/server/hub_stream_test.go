package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/config"
)

// openHubStream 建立一条 SSE 连接，把每个 `data:` 行的负载放进通道；cleanup 负责断开。
func openHubStream(t *testing.T, handler http.Handler, token, path string) (chan string, func()) {
	t.Helper()
	server := httptest.NewServer(handler)
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
	if err != nil {
		cancel()
		server.Close()
		t.Fatalf("构造 SSE 请求失败: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		cancel()
		server.Close()
		t.Fatalf("连接 SSE 失败: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		cancel()
		server.Close()
		t.Fatalf("SSE 状态 = %d；body=%s", response.StatusCode, string(body))
	}
	data := make(chan string, 2048)
	go func() {
		defer response.Body.Close()
		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				data <- strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return data, func() {
		cancel()
		server.Close()
	}
}

func nextHubData(t *testing.T, data <-chan string) string {
	t.Helper()
	select {
	case value := <-data:
		return value
	case <-time.After(6 * time.Second):
		t.Fatal("等待 SSE 数据超时")
		return ""
	}
}

func TestHubMessagesCarriesServerTime(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "clock-app", []string{"publish", "subscribe"}, []string{"clock"})
	decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/clock/messages", token,
		`{"kind":"event","message":"tick"}`, nil))

	recorder := hubRequest(t, handler, http.MethodGet, "/api/v1/hub/topics/clock/messages?after=0", token, "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	var page struct {
		Data struct {
			Messages   []map[string]any `json:"messages"`
			Next       int64            `json:"next"`
			ServerTime int64            `json:"server_time"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if page.Data.ServerTime < now-60 || page.Data.ServerTime > now+60 {
		t.Fatalf("server_time = %d，远离当前时间 %d", page.Data.ServerTime, now)
	}
	if len(page.Data.Messages) != 1 {
		t.Fatalf("消息条数 = %d", len(page.Data.Messages))
	}
}

func TestHubEventsOpenCarriesServerTime(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "open-app", []string{"subscribe"}, []string{"open-topic"})

	data, cleanup := openHubStream(t, handler, token, "/api/v1/hub/topics/open-topic/events")
	defer cleanup()

	var open map[string]any
	if err := json.Unmarshal([]byte(nextHubData(t, data)), &open); err != nil {
		t.Fatalf("open 帧不是 JSON: %v", err)
	}
	if open["protocol"] == nil || open["server_time"] == nil {
		t.Fatalf("open 帧缺少字段: %+v", open)
	}
	serverTime, _ := open["server_time"].(float64)
	now := time.Now().Unix()
	if int64(serverTime) < now-60 || int64(serverTime) > now+60 {
		t.Fatalf("open.server_time = %v，远离当前时间 %d", open["server_time"], now)
	}
}

func TestHubEventsReplayLimited(t *testing.T) {
	// 回归用例要一次灌 1001 条，把投递入口令牌桶调大，避免撞上限流。
	handler, _ := newAuthHandlerWith(t, func(cfg *config.Config) {
		cfg.IngressRate = 100000
		cfg.IngressBurst = 100000
	})
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "flood-app", []string{"publish", "subscribe"}, []string{"flood"})

	const total = 1001
	for i := 0; i < total; i++ {
		recorder := hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/flood/messages", token,
			fmt.Sprintf(`{"kind":"event","message":"m-%d"}`, i), nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("第 %d 条发布失败: %d %s", i, recorder.Code, recorder.Body.String())
		}
	}

	data, cleanup := openHubStream(t, handler, token, "/api/v1/hub/topics/flood/events?since=0")
	defer cleanup()

	var open map[string]any
	if err := json.Unmarshal([]byte(nextHubData(t, data)), &open); err != nil {
		t.Fatalf("open 帧不是 JSON: %v", err)
	}
	for i := 0; i < hubReplayLimit; i++ {
		var message map[string]any
		_ = json.Unmarshal([]byte(nextHubData(t, data)), &message)
		if message["message"] != fmt.Sprintf("m-%d", i) {
			t.Fatalf("第 %d 条回放异常: %+v", i, message)
		}
	}
	var notice map[string]any
	if err := json.Unmarshal([]byte(nextHubData(t, data)), &notice); err != nil {
		t.Fatalf("截断提示不是 JSON: %v", err)
	}
	if notice["event"] != "replay_limited" {
		t.Fatalf("第 %d 条回放后应收到 replay_limited，实际: %+v", hubReplayLimit, notice)
	}
	nextSeq, _ := notice["next_seq"].(float64)
	if nextSeq <= 0 {
		t.Fatalf("replay_limited.next_seq 异常: %+v", notice)
	}
	// next_seq 之后必须还有内容，否则提示是误报。
	var rest struct {
		Data struct {
			Messages []map[string]any `json:"messages"`
		} `json:"data"`
	}
	recorder := hubRequest(t, handler, http.MethodGet, fmt.Sprintf("/api/v1/hub/topics/flood/messages?after=%d&limit=10", int64(nextSeq)), token, "", nil)
	if err := json.Unmarshal(recorder.Body.Bytes(), &rest); err != nil {
		t.Fatal(err)
	}
	if len(rest.Data.Messages) == 0 {
		t.Fatal("replay_limited 提示后没有剩余消息")
	}
}

func TestHubStreamAggregatesTopics(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	subscriber := createTokenFor(t, handler, cookie, "agg-sub", []string{"subscribe"}, []string{"alpha", "beta"})
	publisher := createTokenFor(t, handler, cookie, "agg-pub", []string{"publish"}, []string{"alpha", "beta", "gamma"})

	data, cleanup := openHubStream(t, handler, subscriber, "/api/v1/hub/events?topics=alpha,beta")
	defer cleanup()

	var open map[string]any
	if err := json.Unmarshal([]byte(nextHubData(t, data)), &open); err != nil {
		t.Fatalf("open 帧不是 JSON: %v", err)
	}
	if open["protocol"] == nil || open["server_time"] == nil {
		t.Fatalf("open 帧缺少字段: %+v", open)
	}
	topics, _ := open["topics"].([]any)
	if len(topics) != 2 {
		t.Fatalf("open.topics = %+v", open["topics"])
	}

	for _, topic := range []string{"alpha", "beta", "gamma"} {
		decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/"+topic+"/messages", publisher,
			fmt.Sprintf(`{"kind":"event","message":"to-%s"}`, topic), nil))
	}

	received := map[string]bool{}
	for i := 0; i < 2; i++ {
		var message map[string]any
		if err := json.Unmarshal([]byte(nextHubData(t, data)), &message); err != nil {
			t.Fatalf("聚合流消息不是 JSON: %v", err)
		}
		topic, _ := message["topic"].(string)
		received[topic] = true
	}
	if !received["alpha"] || !received["beta"] {
		t.Fatalf("聚合流应收到 alpha 与 beta: %+v", received)
	}
	select {
	case extra := <-data:
		t.Fatalf("聚合流不应收到未订阅主题: %s", extra)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestHubStreamRejectsMissingOrUnauthorizedTopics(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "agg-only", []string{"subscribe"}, []string{"alpha"})

	cases := []struct {
		path string
		code int
	}{
		{"/api/v1/hub/events", http.StatusBadRequest},
		{"/api/v1/hub/events?topics=", http.StatusBadRequest},
		{"/api/v1/hub/events?topics=alpha,secret", http.StatusForbidden},
		{"/api/v1/hub/events?topics=alpha,bad%20topic", http.StatusBadRequest},
	}
	for _, tc := range cases {
		recorder := hubRequest(t, handler, http.MethodGet, tc.path, token, "", nil)
		if recorder.Code != tc.code {
			t.Fatalf("%s 状态 = %d，期望 %d；body=%s", tc.path, recorder.Code, tc.code, recorder.Body.String())
		}
	}
}
