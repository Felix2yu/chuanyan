package server

import (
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

func publishWithActions(t *testing.T, handler http.Handler, actions string) string {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"topic":"alerts","message":"hello"}`))
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	request.Header.Set("X-Actions", actions)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布动作消息失败: %d %s", recorder.Code, recorder.Body.String())
	}
	var published struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &published); err != nil || published.ID == "" {
		t.Fatalf("解析发布响应失败: %v", err)
	}
	return published.ID
}

func executeAction(t *testing.T, handler http.Handler, cookie *http.Cookie, messageID string, index int) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	body := fmt.Sprintf(`{"message_id":%q,"action_index":%d}`, messageID, index)
	return doJSON(t, handler, http.MethodPost, "/api/v1/actions/execute", body, cookie, "")
}

func TestExecuteHTTPAction(t *testing.T) {
	type captured struct {
		method string
		token  string
		body   string
	}
	received := make(chan captured, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- captured{method: r.Method, token: r.Header.Get("X-Token"), body: string(body)}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer target.Close()

	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	actions := fmt.Sprintf(`[{"action":"http","label":"确认","url":%q,"method":"POST","headers":{"X-Token":"secret"},"body":"ping"}]`, target.URL)
	messageID := publishWithActions(t, handler, actions)

	recorder, env := executeAction(t, handler, cookie, messageID, 0)
	var result actionExecutionView
	decodeData(t, recorder, env, &result)
	if !result.Success || result.StatusCode != http.StatusOK {
		t.Fatalf("执行结果异常: %+v", result)
	}
	if result.ResponsePreview != `{"ok":true}` || result.ContentType == "" {
		t.Fatalf("响应预览异常: %+v", result)
	}
	select {
	case request := <-received:
		if request.method != http.MethodPost || request.token != "secret" || request.body != "ping" {
			t.Fatalf("目标请求异常: %+v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("目标服务未收到请求")
	}
}

func TestExecuteActionRejectsNonHTTPAndInvalidIndex(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	viewID := publishWithActions(t, handler, `[{"action":"view","label":"打开","url":"https://example.com"}]`)

	recorder, _ := executeAction(t, handler, cookie, viewID, 0)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("view 动作状态码 = %d，期望 400", recorder.Code)
	}
	recorder, _ = executeAction(t, handler, cookie, viewID, 5)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("越界索引状态码 = %d，期望 400", recorder.Code)
	}
	recorder, _ = executeAction(t, handler, cookie, "missingmsg01", 0)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("不存在消息状态码 = %d，期望 404", recorder.Code)
	}
}

func TestExecuteActionTimeout(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	handler, _ := newAuthHandlerWith(t, func(cfg *config.Config) {
		cfg.HTTPTimeout = 50 * time.Millisecond
	})
	cookie := login(t, handler)
	actions := fmt.Sprintf(`[{"action":"http","label":"慢请求","url":%q,"method":"POST","body":"x"}]`, target.URL)
	messageID := publishWithActions(t, handler, actions)

	recorder, env := executeAction(t, handler, cookie, messageID, 0)
	var result actionExecutionView
	decodeData(t, recorder, env, &result)
	if result.Success || result.Error != "请求超时" {
		t.Fatalf("超时结果异常: %+v", result)
	}
}
