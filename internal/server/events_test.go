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

func TestAdminEventsRequireAuthentication(t *testing.T) {
	handler, _ := newAuthHandler(t)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/events", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("无凭据状态码 = %d，期望 401", recorder.Code)
	}
}

func TestAdminEventsStreamNotifiesDataChanges(t *testing.T) {
	handler, _ := newAuthHandler(t)
	server := httptest.NewServer(handler)
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatalf("创建请求失败: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("连接事件流失败: %v", err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}

	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	next := func() (string, bool) {
		select {
		case line, ok := <-lines:
			return line, ok
		case <-time.After(3 * time.Second):
			t.Fatal("等待管理端事件超时")
			return "", false
		}
	}
	if line, _ := next(); line != "event: open" {
		t.Fatalf("首帧 = %q，期望 event: open", line)
	}

	publish := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"topic":"alerts","message":"由管理端触发"}`))
	publish.Header.Set("Authorization", "Bearer "+testAdminToken)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, publish)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}

	for {
		line, ok := next()
		if !ok {
			t.Fatal("事件流提前结束")
		}
		if line != "event: message" {
			continue
		}
		data, ok := next()
		if !ok || !strings.HasPrefix(data, "data: ") {
			t.Fatalf("事件缺少 data 行: %q", data)
		}
		var payload struct {
			Event string `json:"event"`
			Topic string `json:"topic"`
			ID    string `json:"id"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &payload); err != nil {
			t.Fatalf("解析事件失败: %v", err)
		}
		if payload.Event != "message" || payload.Topic != "alerts" || payload.ID == "" {
			t.Fatalf("事件内容异常: %+v", payload)
		}
		return
	}
}
