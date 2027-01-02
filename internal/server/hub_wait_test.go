package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type hubWaitPage struct {
	Data struct {
		Messages   []map[string]any `json:"messages"`
		Next       int64            `json:"next"`
		ServerTime int64            `json:"server_time"`
	} `json:"data"`
}

func getHubWait(t *testing.T, url, token string) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("构造 wait 请求失败: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("请求 wait 失败: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("读取 wait 响应失败: %v", err)
	}
	return response, body
}

func TestHubWaitReturnsExistingMessages(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "wait-existing", []string{"publish", "subscribe"}, []string{"alerts"})
	decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/alerts/messages", token,
		`{"kind":"event","message":"already-there"}`, nil))

	server := httptest.NewServer(handler)
	defer server.Close()

	since := time.Now().Unix() - 60
	start := time.Now()
	response, body := getHubWait(t, fmt.Sprintf("%s/api/v1/hub/topics/alerts/wait?since_time=%d&timeout=8", server.URL, since), token)
	elapsed := time.Since(start)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("状态 = %d；body=%s", response.StatusCode, body)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("已有新消息时应立即返回，实际耗时 %v", elapsed)
	}
	var page hubWaitPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Data.Messages) != 1 {
		t.Fatalf("消息条数 = %d；body=%s", len(page.Data.Messages), body)
	}
	if page.Data.Next <= 0 || page.Data.ServerTime <= 0 {
		t.Fatalf("next/server_time 异常: %+v", page.Data)
	}
}

func TestHubWaitWakesOnNewMessage(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "wait-wake", []string{"publish", "subscribe"}, []string{"alerts"})

	server := httptest.NewServer(handler)
	defer server.Close()

	// 订阅建立时主题里还没有消息；since_time 留出 1 秒余量，等下一跳消息时间严格晚于它。
	since := time.Now().Unix() - 1
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		fmt.Sprintf("%s/api/v1/hub/topics/alerts/wait?since_time=%d&timeout=8", server.URL, since), nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)

	type result struct {
		status int
		body   []byte
		at     time.Time
	}
	done := make(chan result, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			done <- result{status: -1}
			return
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		done <- result{status: response.StatusCode, body: body, at: time.Now()}
	}()

	// 等挂在服务端后再发消息。
	time.Sleep(250 * time.Millisecond)
	publishedAt := time.Now()
	decodeHubMessage(t, hubRequest(t, handler, http.MethodPost, "/api/v1/hub/topics/alerts/messages", token,
		`{"kind":"event","message":"wake-up"}`, nil))

	select {
	case got := <-done:
		if got.status != http.StatusOK {
			t.Fatalf("状态 = %d；body=%s", got.status, got.body)
		}
		if got.at.Sub(publishedAt) > 2*time.Second {
			t.Fatalf("新消息到达后 %v 才返回，长轮询未及时唤醒", got.at.Sub(publishedAt))
		}
		var page hubWaitPage
		if err := json.Unmarshal(got.body, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Data.Messages) != 1 {
			t.Fatalf("消息条数 = %d；body=%s", len(page.Data.Messages), got.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("长轮询没有在新消息到达后返回")
	}
}

func TestHubWaitTimesOutWithEmptyPage(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "wait-timeout", []string{"subscribe"}, []string{"quiet"})

	server := httptest.NewServer(handler)
	defer server.Close()

	since := time.Now().Unix()
	start := time.Now()
	response, body := getHubWait(t, fmt.Sprintf("%s/api/v1/hub/topics/quiet/wait?since_time=%d&timeout=1", server.URL, since), token)
	elapsed := time.Since(start)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("状态 = %d；body=%s", response.StatusCode, body)
	}
	if elapsed < 900*time.Millisecond {
		t.Fatalf("没有新消息时应挂起到超时，实际耗时 %v", elapsed)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("timeout=1 却耗时 %v", elapsed)
	}
	var page hubWaitPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if page.Data.Messages == nil || len(page.Data.Messages) != 0 {
		t.Fatalf("超时应返回空的 messages 数组：%s", body)
	}
	if page.Data.Next != 0 || page.Data.ServerTime <= 0 {
		t.Fatalf("超时响应字段异常: %+v", page.Data)
	}
}

func TestHubWaitRejectsInvalidParamsAndPermission(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createTokenFor(t, handler, cookie, "wait-only", []string{"subscribe"}, []string{"alpha"})

	cases := []struct {
		path string
		code int
	}{
		{"/api/v1/hub/topics/alpha/wait?since_time=-1", http.StatusBadRequest},
		{"/api/v1/hub/topics/alpha/wait?since_time=1&timeout=0", http.StatusBadRequest},
		{"/api/v1/hub/topics/alpha/wait?since_time=1&timeout=31", http.StatusBadRequest},
		{"/api/v1/hub/topics/secret/wait?since_time=1", http.StatusForbidden},
	}
	for _, tc := range cases {
		recorder := hubRequest(t, handler, http.MethodGet, tc.path, token, "", nil)
		if recorder.Code != tc.code {
			t.Fatalf("%s 状态 = %d，期望 %d；body=%s", tc.path, recorder.Code, tc.code, recorder.Body.String())
		}
	}
}
