package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func createRule(t *testing.T, handler http.Handler, cookie *http.Cookie, body string) ruleView {
	t.Helper()
	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/rules", body, cookie, "")
	var view ruleView
	decodeData(t, recorder, env, &view)
	return view
}

func TestRuleHeadersEncryptedAndMasked(t *testing.T) {
	handler, st := newAuthHandler(t)
	cookie := login(t, handler)

	created := createRule(t, handler, cookie, `{
		"name":"signed",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"https://example.com/hook",
		"headers":{"X-Secret":"s3cr3t","Authorization":"Bearer abc"}
	}`)
	if !created.HeadersConfigured {
		t.Fatal("应标记已配置请求头")
	}
	if created.Headers["X-Secret"] != "******" || created.Headers["Authorization"] != "******" {
		t.Fatalf("请求头未掩码: %+v", created.Headers)
	}
	if strings.Contains(created.Headers["X-Secret"], "s3cr3t") {
		t.Fatal("响应泄露了请求头值")
	}

	var raw string
	if err := st.DB().QueryRow(`SELECT headers_enc FROM rules WHERE id = ?`, created.ID).Scan(&raw); err != nil {
		t.Fatalf("读取请求头密文失败: %v", err)
	}
	for _, plaintext := range []string{"s3cr3t", "Bearer abc", "X-Secret"} {
		if strings.Contains(raw, plaintext) {
			t.Fatalf("数据库保存了明文请求头 %q: %s", plaintext, raw)
		}
	}

	// 更新时不带 headers 应保留原配置。
	recorder, env := doJSON(t, handler, http.MethodPut, "/api/v1/rules/"+itoa(created.ID), `{
		"name":"signed",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"https://example.com/hook"
	}`, cookie, "")
	var retained ruleView
	decodeData(t, recorder, env, &retained)
	if !retained.HeadersConfigured || retained.Headers["X-Secret"] != "******" {
		t.Fatalf("更新后请求头应保留: %+v", retained)
	}

	// 空对象应清除请求头。
	recorder, env = doJSON(t, handler, http.MethodPut, "/api/v1/rules/"+itoa(created.ID), `{
		"name":"signed",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"https://example.com/hook",
		"headers":{}
	}`, cookie, "")
	var cleared ruleView
	decodeData(t, recorder, env, &cleared)
	if cleared.HeadersConfigured || len(cleared.Headers) != 0 {
		t.Fatalf("空对象应清除请求头: %+v", cleared)
	}

	// 非法请求头名称必须被拒绝。
	recorder, _ = doJSON(t, handler, http.MethodPut, "/api/v1/rules/"+itoa(created.ID), `{
		"name":"signed",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"https://example.com/hook",
		"headers":{"Bad Header":"x"}
	}`, cookie, "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("非法请求头状态码 = %d，期望 400", recorder.Code)
	}
}

func TestRuleTestMatch(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	rule := createRule(t, handler, cookie, `{
		"name":"build-alerts",
		"source_pattern":"build-*",
		"min_priority":3,
		"required_tags":["ci"],
		"action_type":"topic",
		"target_topic":"out"
	}`)

	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/rules/"+itoa(rule.ID)+"/test-match",
		`{"topic":"build-42","priority":4,"tags":["ci","linux"]}`, cookie, "")
	var matched struct {
		RuleID  int64  `json:"rule_id"`
		Matched bool   `json:"matched"`
		Reason  string `json:"reason"`
	}
	decodeData(t, recorder, env, &matched)
	if !matched.Matched || matched.RuleID != rule.ID {
		t.Fatalf("匹配结果异常: %+v", matched)
	}

	recorder, env = doJSON(t, handler, http.MethodPost, "/api/v1/rules/"+itoa(rule.ID)+"/test-match",
		`{"topic":"deploy","priority":5,"tags":["ci"]}`, cookie, "")
	decodeData(t, recorder, env, &matched)
	if matched.Matched || matched.Reason != "来源主题不匹配" {
		t.Fatalf("未匹配原因异常: %+v", matched)
	}

	recorder, _ = doJSON(t, handler, http.MethodPost, "/api/v1/rules/"+itoa(rule.ID)+"/test-match",
		`{"topic":"build-42","priority":9}`, cookie, "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("非法优先级状态码 = %d，期望 400", recorder.Code)
	}
}

func TestRuleTestTargetWebhook(t *testing.T) {
	payloads := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		select {
		case payloads <- payload:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	rule := createRule(t, handler, cookie, `{
		"name":"test-hook",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"`+server.URL+`"
	}`)

	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/rules/"+itoa(rule.ID)+"/test-target", "", cookie, "")
	var result struct {
		RuleID     int64  `json:"rule_id"`
		ActionType string `json:"action_type"`
		Success    bool   `json:"success"`
		StatusCode int    `json:"status_code"`
		Error      string `json:"error"`
	}
	decodeData(t, recorder, env, &result)
	if !result.Success || result.StatusCode != http.StatusOK || result.RuleID != rule.ID {
		t.Fatalf("目标测试结果异常: %+v", result)
	}

	select {
	case payload := <-payloads:
		bridgeMeta, _ := payload["bridge"].(map[string]any)
		if bridgeMeta["test"] != true {
			t.Fatalf("测试负载缺少标记: %+v", bridgeMeta)
		}
		source, _ := payload["source"].(map[string]any)
		if source["topic"] != "alerts" {
			t.Fatalf("来源主题异常: %+v", source)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Webhook 未收到测试负载")
	}
}

func TestRuleSigningSecretEncryptedAndNeverReturned(t *testing.T) {
	handler, st := newAuthHandler(t)
	cookie := login(t, handler)
	secret := "a-signing-secret-with-32-chars!!"

	created := createRule(t, handler, cookie, `{
		"name":"signed",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"https://example.com/hook",
		"signing_secret":"`+secret+`"
	}`)
	if !created.SigningConfigured {
		t.Fatal("应标记已配置签名密钥")
	}
	recorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/rules/"+itoa(created.ID), "", cookie, "")
	var fetched ruleView
	decodeData(t, recorder, env, &fetched)
	if strings.Contains(string(recorder.Body.Bytes()), secret) {
		t.Fatal("API 响应泄露了签名密钥")
	}

	var raw string
	if err := st.DB().QueryRow(`SELECT signing_secret_enc FROM rules WHERE id = ?`, created.ID).Scan(&raw); err != nil {
		t.Fatalf("读取签名密钥密文失败: %v", err)
	}
	if strings.Contains(raw, secret) {
		t.Fatalf("数据库保存了明文签名密钥: %s", raw)
	}

	// 未携带 signing_secret 应保留原密钥。
	recorder, env = doJSON(t, handler, http.MethodPut, "/api/v1/rules/"+itoa(created.ID), `{
		"name":"signed",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"https://example.com/hook"
	}`, cookie, "")
	var retained ruleView
	decodeData(t, recorder, env, &retained)
	if !retained.SigningConfigured {
		t.Fatal("更新后签名密钥应保留")
	}

	// 空串应清除。
	recorder, env = doJSON(t, handler, http.MethodPut, "/api/v1/rules/"+itoa(created.ID), `{
		"name":"signed",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"https://example.com/hook",
		"signing_secret":""
	}`, cookie, "")
	var cleared ruleView
	decodeData(t, recorder, env, &cleared)
	if cleared.SigningConfigured {
		t.Fatal("空串应清除签名密钥")
	}

	// 过短密钥必须被拒绝。
	recorder, _ = doJSON(t, handler, http.MethodPut, "/api/v1/rules/"+itoa(created.ID), `{
		"name":"signed",
		"source_pattern":"alerts",
		"action_type":"webhook",
		"webhook_url":"https://example.com/hook",
		"signing_secret":"short"
	}`, cookie, "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("过短密钥状态码 = %d，期望 400", recorder.Code)
	}
}

func TestRuleReservedSignatureHeadersRejected(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	for _, header := range []string{"X-Chuanyan-Signature", "X-Chuanyan-Timestamp"} {
		recorder, _ := doJSON(t, handler, http.MethodPost, "/api/v1/rules", `{
			"name":"reserved",
			"source_pattern":"alerts",
			"action_type":"webhook",
			"webhook_url":"https://example.com/hook",
			"headers":{"`+header+`":"spoofed"}
		}`, cookie, "")
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("保留头 %s 未被拒绝: %d", header, recorder.Code)
		}
	}
}
