package ntfy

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

	"github.com/gorilla/websocket"

	"github.com/Felix2yu/chuanyan/internal/auth"
)

func newStreamServer(t *testing.T, env *testEnv) string {
	t.Helper()
	server := httptest.NewServer(env.handler)
	t.Cleanup(server.Close)
	return server.URL
}

func openStream(t *testing.T, rawURL, token string) (*http.Response, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatalf("创建请求失败: %v", err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("建立订阅失败: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp, cancel
}

type frameReader struct {
	frames <-chan string
}

func newFrameReader(body io.Reader) *frameReader {
	frames := make(chan string, 64)
	go func() {
		defer close(frames)
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 1024), 1<<20)
		for scanner.Scan() {
			frames <- scanner.Text()
		}
	}()
	return &frameReader{frames: frames}
}

func (r *frameReader) next(t *testing.T) (string, bool) {
	t.Helper()
	select {
	case frame, ok := <-r.frames:
		return frame, ok
	case <-time.After(3 * time.Second):
		t.Fatal("等待订阅帧超时")
		return "", false
	}
}

func decodeFrame(t *testing.T, frame string) publishedMessage {
	t.Helper()
	var msg publishedMessage
	if err := json.Unmarshal([]byte(frame), &msg); err != nil {
		t.Fatalf("解析订阅帧失败: %v（%q）", err, frame)
	}
	return msg
}

func nextSSEData(t *testing.T, reader *frameReader) (string, publishedMessage) {
	t.Helper()
	for {
		frame, ok := reader.next(t)
		if !ok {
			t.Fatal("SSE 流提前结束")
		}
		if strings.HasPrefix(frame, "event: ") {
			event := strings.TrimPrefix(frame, "event: ")
			data, ok := reader.next(t)
			if !ok || !strings.HasPrefix(data, "data: ") {
				t.Fatalf("SSE 事件 %q 缺少 data 行，得到 %q", event, data)
			}
			return event, decodeFrame(t, strings.TrimPrefix(data, "data: "))
		}
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("条件未在限定时间内满足")
}

func TestSubscribeJSONReplayAndRealtime(t *testing.T) {
	env := newTestEnv(t)
	if recorder, _ := env.do(t, http.MethodPost, "/sub", "one", testAdminToken, nil); recorder.Code != http.StatusOK {
		t.Fatalf("发布失败: %d", recorder.Code)
	}
	if recorder, _ := env.do(t, http.MethodPost, "/sub", "two", testAdminToken, nil); recorder.Code != http.StatusOK {
		t.Fatalf("发布失败: %d", recorder.Code)
	}

	base := newStreamServer(t, env)
	resp, cancel := openStream(t, base+"/sub/json?since=all", testAdminToken)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("订阅状态码 = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/x-ndjson" {
		t.Fatalf("Content-Type = %q", got)
	}
	reader := newFrameReader(resp.Body)
	open := decodeFrame(t, mustFrame(t, reader))
	if open.Event != "open" || open.Topic != "sub" {
		t.Fatalf("open 帧异常: %+v", open)
	}
	if got := decodeFrame(t, mustFrame(t, reader)); got.Message != "one" || got.Event != "message" {
		t.Fatalf("首个回放消息异常: %+v", got)
	}
	if got := decodeFrame(t, mustFrame(t, reader)); got.Message != "two" {
		t.Fatalf("第二个回放消息异常: %+v", got)
	}
	waitFor(t, func() bool { return env.hub.Count() == 1 })

	if recorder, _ := env.do(t, http.MethodPost, "/sub", "three", testAdminToken, nil); recorder.Code != http.StatusOK {
		t.Fatalf("实时发布失败: %d", recorder.Code)
	}
	if got := decodeFrame(t, mustFrame(t, reader)); got.Message != "three" {
		t.Fatalf("实时消息异常: %+v", got)
	}

	cancel()
	waitFor(t, func() bool { return env.hub.Count() == 0 })
}

func mustFrame(t *testing.T, reader *frameReader) string {
	t.Helper()
	frame, ok := reader.next(t)
	if !ok {
		t.Fatal("订阅流提前结束")
	}
	return frame
}

func TestSubscribePollSinceMarkers(t *testing.T) {
	env := newTestEnv(t)
	_, first := env.do(t, http.MethodPost, "/poll", "first", testAdminToken, nil)
	env.do(t, http.MethodPost, "/poll", "second", testAdminToken, nil)

	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "all", query: "since=all", want: []string{"first", "second"}},
		{name: "default", query: "", want: []string{"first", "second"}},
		{name: "none", query: "since=none", want: nil},
		{name: "latest", query: "since=latest", want: []string{"second"}},
		{name: "duration", query: "since=30m", want: []string{"first", "second"}},
		{name: "message-id", query: "since=" + first.ID, want: []string{"second"}},
		{name: "future", query: fmt.Sprintf("since=%d", time.Now().Unix()+3600), want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := newStreamServer(t, env)
			url := base + "/poll/json?poll=1"
			if tc.query != "" {
				url += "&" + tc.query
			}
			resp, _ := openStream(t, url, testAdminToken)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("状态码 = %d", resp.StatusCode)
			}
			reader := newFrameReader(resp.Body)
			open := decodeFrame(t, mustFrame(t, reader))
			if open.Event != "open" {
				t.Fatalf("open 帧异常: %+v", open)
			}
			var got []string
			for {
				frame, ok := reader.next(t)
				if !ok {
					break
				}
				got = append(got, decodeFrame(t, frame).Message)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("回放消息 = %v，期望 %v", got, tc.want)
			}
		})
	}
}

func TestSubscribeRawPoll(t *testing.T) {
	env := newTestEnv(t)
	env.do(t, http.MethodPost, "/raw", "raw-one", testAdminToken, nil)
	env.do(t, http.MethodPost, "/raw", "raw-two", testAdminToken, nil)

	base := newStreamServer(t, env)
	resp, _ := openStream(t, base+"/raw/raw?poll=1", testAdminToken)
	if got := resp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取 raw 流失败: %v", err)
	}
	if string(body) != "raw-one\nraw-two\n" {
		t.Fatalf("raw 输出 = %q", string(body))
	}
}

func TestSubscribeSSE(t *testing.T) {
	env := newTestEnv(t)
	env.ntfy.subscribeKeepalive = 20 * time.Millisecond
	env.do(t, http.MethodPost, "/sse", "cached", testAdminToken, nil)

	base := newStreamServer(t, env)
	resp, _ := openStream(t, base+"/sse/sse?since=all", testAdminToken)
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	reader := newFrameReader(resp.Body)
	event, open := nextSSEData(t, reader)
	if event != "open" || open.Topic != "sse" {
		t.Fatalf("SSE open 帧异常: %s %+v", event, open)
	}
	event, cached := nextSSEData(t, reader)
	if event != "message" || cached.Message != "cached" {
		t.Fatalf("SSE 回放帧异常: %s %+v", event, cached)
	}
	// 等待至少一条 keepalive 注释行。
	deadline := time.Now().Add(3 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("未收到 SSE keepalive")
		}
		frame, ok := reader.next(t)
		if !ok {
			t.Fatal("SSE 流提前结束")
		}
		if frame == ": keepalive" {
			break
		}
	}
}

func TestSubscribeWebSocket(t *testing.T) {
	env := newTestEnv(t)
	base := newStreamServer(t, env)
	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/ws/ws?since=none"
	header := http.Header{"Authorization": []string{"Bearer " + testAdminToken}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err != nil {
		t.Fatalf("连接 WebSocket 失败: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var open publishedMessage
	if err := conn.ReadJSON(&open); err != nil {
		t.Fatalf("读取 open 帧失败: %v", err)
	}
	if open.Event != "open" || open.Topic != "ws" {
		t.Fatalf("WS open 帧异常: %+v", open)
	}
	waitFor(t, func() bool { return env.hub.Count() == 1 })

	env.do(t, http.MethodPost, "/ws", "over websocket", testAdminToken, nil)
	var msg publishedMessage
	if err := conn.ReadJSON(&msg); err != nil {
		t.Fatalf("读取实时帧失败: %v", err)
	}
	if msg.Message != "over websocket" {
		t.Fatalf("WS 消息异常: %+v", msg)
	}
	conn.Close()
	waitFor(t, func() bool { return env.hub.Count() == 0 })
}

func TestSubscribeAuthorizationAndQueryToken(t *testing.T) {
	env := newTestEnv(t)
	env.do(t, http.MethodPost, "/secure", "secret", testAdminToken, nil)

	request := httptest.NewRequest(http.MethodGet, "/secure/json", nil)
	recorder := httptest.NewRecorder()
	env.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("无凭据状态码 = %d，期望 401", recorder.Code)
	}

	publishOnly, _, err := env.auth.CreateToken(context.Background(), auth.CreateTokenInput{
		Name: "只写", Permissions: []string{auth.PermissionPublish}, TopicPatterns: []string{"*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	request = httptest.NewRequest(http.MethodGet, "/secure/json", nil)
	request.Header.Set("Authorization", "Bearer "+publishOnly)
	recorder = httptest.NewRecorder()
	env.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("缺少订阅权限状态码 = %d，期望 403", recorder.Code)
	}

	base := newStreamServer(t, env)
	resp, _ := openStream(t, base+"/secure/json?poll=1&since=none&auth="+testAdminToken, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("查询令牌状态码 = %d", resp.StatusCode)
	}

	scoped, _, err := env.auth.CreateToken(context.Background(), auth.CreateTokenInput{
		Name: "其他主题", Permissions: []string{auth.PermissionSubscribe}, TopicPatterns: []string{"other*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	if recorder := env.doSubscribe(scoped, "/secure/json"); recorder.Code != http.StatusForbidden {
		t.Fatalf("越权主题状态码 = %d，期望 403", recorder.Code)
	}
}

func (e *testEnv) doSubscribe(token, path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	e.handler.ServeHTTP(recorder, request)
	return recorder
}

func TestSubscribeMultipleTopics(t *testing.T) {
	env := newTestEnv(t)
	env.do(t, http.MethodPost, "/topic-a", "a", testAdminToken, nil)
	env.do(t, http.MethodPost, "/topic-b", "b", testAdminToken, nil)

	base := newStreamServer(t, env)
	resp, _ := openStream(t, base+"/topic-a,topic-b/json?poll=1&since=all", testAdminToken)
	reader := newFrameReader(resp.Body)
	if open := decodeFrame(t, mustFrame(t, reader)); open.Event != "open" || open.Topic != "topic-a,topic-b" {
		t.Fatalf("多主题 open 帧异常: %+v", open)
	}
	var bodies []string
	for {
		frame, ok := reader.next(t)
		if !ok {
			break
		}
		bodies = append(bodies, decodeFrame(t, frame).Message)
	}
	if strings.Join(bodies, ",") != "a,b" {
		t.Fatalf("多主题消息 = %v", bodies)
	}
}
