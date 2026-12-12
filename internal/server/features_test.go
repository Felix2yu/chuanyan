package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func publishForTest(t *testing.T, handler http.Handler, token, topic, message string) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		fmt.Sprintf(`{"topic":%q,"title":"标题","message":%q}`, topic, message)))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布失败: %d %s", recorder.Code, recorder.Body.String())
	}
}

func createPublishToken(t *testing.T, handler http.Handler, cookie *http.Cookie, topic string) string {
	t.Helper()
	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/tokens",
		fmt.Sprintf(`{"name":"pub","permissions":["publish"],"topic_patterns":[%q]}`, topic), cookie, "")
	var created struct {
		Token string `json:"token"`
	}
	decodeData(t, recorder, env, &created)
	return created.Token
}

func listMessageIDs(t *testing.T, handler http.Handler, cookie *http.Cookie, query string) []string {
	t.Helper()
	recorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/messages"+query, "", cookie, "")
	var page struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	decodeData(t, recorder, env, &page)
	ids := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		ids = append(ids, item.ID)
	}
	return ids
}

func TestBatchArchiveAndFilters(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createPublishToken(t, handler, cookie, "batch")
	publishForTest(t, handler, token, "batch", "one")
	publishForTest(t, handler, token, "batch", "two")

	ids := listMessageIDs(t, handler, cookie, "?topic=batch")
	if len(ids) != 2 {
		t.Fatalf("消息数 = %d", len(ids))
	}
	payload, _ := json.Marshal(map[string]any{"ids": ids, "action": "archive"})
	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/messages/batch", string(payload), cookie, "")
	var result struct {
		Updated int `json:"updated"`
		Failed  int `json:"failed"`
	}
	decodeData(t, recorder, env, &result)
	if result.Updated != 2 || result.Failed != 0 {
		t.Fatalf("批量归档结果异常: %+v", result)
	}

	if ids := listMessageIDs(t, handler, cookie, "?topic=batch"); len(ids) != 0 {
		t.Fatalf("归档后默认列表应为空: %v", ids)
	}
	if ids := listMessageIDs(t, handler, cookie, "?topic=batch&status=archived"); len(ids) != 2 {
		t.Fatalf("归档筛选条数 = %d，期望 2", len(ids))
	}

	unarchive, _ := json.Marshal(map[string]any{"ids": ids, "action": "unarchive"})
	recorder, env = doJSON(t, handler, http.MethodPost, "/api/v1/messages/batch", string(unarchive), cookie, "")
	decodeData(t, recorder, env, &result)
	if result.Updated != 2 {
		t.Fatalf("批量取消归档失败: %+v", result)
	}
	if ids := listMessageIDs(t, handler, cookie, "?topic=batch"); len(ids) != 2 {
		t.Fatalf("取消归档后应回到列表: %v", ids)
	}
}

func TestSingleArchiveEndpoint(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createPublishToken(t, handler, cookie, "single")
	publishForTest(t, handler, token, "single", "x")
	ids := listMessageIDs(t, handler, cookie, "?topic=single")
	if len(ids) != 1 {
		t.Fatalf("消息数 = %d", len(ids))
	}
	recorder, env := doJSON(t, handler, http.MethodPut, "/api/v1/messages/"+ids[0]+"/archive", `{"archived":true}`, cookie, "")
	var result struct {
		Archived bool `json:"archived"`
	}
	decodeData(t, recorder, env, &result)
	if !result.Archived {
		t.Fatalf("归档响应异常: %+v", result)
	}
	if got := listMessageIDs(t, handler, cookie, "?topic=single"); len(got) != 0 {
		t.Fatalf("归档后列表应为空: %v", got)
	}
}

func TestTopicCreateAndDeleteEndpoint(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)

	recorder, _ := doJSON(t, handler, http.MethodPost, "/api/v1/topics", `{"name":"manual-topic","display_name":"手工"}`, cookie, "")
	if recorder.Code != http.StatusCreated {
		t.Fatalf("创建主题状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	duplicate, _ := doJSON(t, handler, http.MethodPost, "/api/v1/topics", `{"name":"manual-topic"}`, cookie, "")
	if duplicate.Code != http.StatusConflict {
		t.Fatalf("重复创建状态 = %d，期望 409", duplicate.Code)
	}

	deleteRecorder, deleteEnv := doJSON(t, handler, http.MethodDelete, "/api/v1/topics/manual-topic", "", cookie, "")
	var deleted struct {
		Deleted  bool `json:"deleted"`
		Messages int  `json:"messages"`
	}
	decodeData(t, deleteRecorder, deleteEnv, &deleted)
	if !deleted.Deleted {
		t.Fatalf("删除主题响应异常: %+v", deleted)
	}
	notFound, _ := doJSON(t, handler, http.MethodDelete, "/api/v1/topics/manual-topic", "", cookie, "")
	if notFound.Code != http.StatusNotFound {
		t.Fatalf("重复删除状态 = %d，期望 404", notFound.Code)
	}
}

func TestExportMessagesCSVAndJSON(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	token := createPublishToken(t, handler, cookie, "dump")
	publishForTest(t, handler, token, "dump", "=SUM(1,1)")

	request := httptest.NewRequest(http.MethodGet, "/api/v1/messages/export?topic=dump&format=csv", nil)
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("CSV 导出状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "id,topic,time") {
		t.Fatalf("CSV 缺少表头: %s", body)
	}
	if !strings.Contains(body, "'=SUM(1,1)") {
		t.Fatalf("CSV 未防公式注入: %s", body)
	}

	jsonRequest := httptest.NewRequest(http.MethodGet, "/api/v1/messages/export?topic=dump&format=json", nil)
	jsonRequest.AddCookie(cookie)
	jsonRecorder := httptest.NewRecorder()
	handler.ServeHTTP(jsonRecorder, jsonRequest)
	if jsonRecorder.Code != http.StatusOK {
		t.Fatalf("JSON 导出状态 = %d", jsonRecorder.Code)
	}
	var items []struct {
		Topic  string `json:"topic"`
		Read   bool   `json:"read"`
		Pinned bool   `json:"pinned"`
	}
	if err := json.Unmarshal(jsonRecorder.Body.Bytes(), &items); err != nil {
		t.Fatalf("解析 JSON 导出失败: %v", err)
	}
	if len(items) != 1 || items[0].Topic != "dump" {
		t.Fatalf("JSON 导出内容异常: %+v", items)
	}
}

func TestAppriseRuleValidation(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)

	created, _ := doJSON(t, handler, http.MethodPost, "/api/v1/rules",
		`{"name":"to-apprise","source_pattern":"alerts","action_type":"apprise","webhook_url":"http://127.0.0.1:1/notify/chuanyan"}`, cookie, "")
	if created.Code != http.StatusCreated {
		t.Fatalf("创建 Apprise 规则状态 = %d；body=%s", created.Code, created.Body.String())
	}
	badSecret, _ := doJSON(t, handler, http.MethodPost, "/api/v1/rules",
		`{"name":"bad","source_pattern":"alerts","action_type":"apprise","webhook_url":"http://127.0.0.1:1/notify","signing_secret":"0123456789abcdef"}`, cookie, "")
	if badSecret.Code != http.StatusBadRequest {
		t.Fatalf("Apprise 规则携带签名密钥状态 = %d，期望 400", badSecret.Code)
	}
}
