package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// publishMessage 通过 Apprise 使用的 JSON 投递入口写入一条测试消息。
func publishMessage(t *testing.T, handler http.Handler, token, topic string, headers map[string]string, body string) model.Message {
	t.Helper()
	payload := map[string]any{"topic": topic, "message": body}
	if title := headers["X-Title"]; title != "" {
		payload["title"] = title
	}
	if attach := headers["X-Attach"]; attach != "" {
		payload["attach"] = attach
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("编码发布请求失败: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encoded)))
	request.Header.Set("Authorization", "Bearer "+token)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布消息状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	var published struct {
		OK string `json:"ok"`
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &published); err != nil {
		t.Fatalf("解析发布响应失败: %v", err)
	}
	return model.Message{ID: published.ID, Topic: topic, Title: headers["X-Title"], Message: body}
}

func decodeData(t *testing.T, recorder *httptest.ResponseRecorder, env envelope, target any) {
	t.Helper()
	if recorder.Code != http.StatusOK && recorder.Code != http.StatusCreated {
		t.Fatalf("状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if env.Error != nil {
		t.Fatalf("响应包含错误: %+v", env.Error)
	}
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("解析响应失败: %v，数据 %s", err, string(env.Data))
	}
}

type messageListResponse struct {
	Items      []messageView `json:"items"`
	NextCursor int64         `json:"next_cursor"`
}

func TestAdminOverviewTopicsAndDetail(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)

	first := publishMessage(t, handler, testAdminToken, "alerts", map[string]string{
		"X-Title":    "备份失败",
		"X-Priority": "5",
		"X-Tags":     "warning,db",
		"X-Actions":  `[{"action":"view","label":"打开","url":"https://example.com/x"}]`,
		"X-Attach":   "https://example.com/files/backup.log",
	}, "disk full")
	publishMessage(t, handler, testAdminToken, "alerts", map[string]string{
		"X-Title":    "部署完成",
		"X-Priority": "4",
		"X-Tags":     "info",
	}, "release ok")
	publishMessage(t, handler, testAdminToken, "build", map[string]string{
		"X-Title":    "构建失败",
		"X-Priority": "5",
		"X-Tags":     "warning",
	}, "compile error")

	recorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/overview", "", cookie, "")
	var overview overviewView
	decodeData(t, recorder, env, &overview)
	if overview.Topics != 2 || overview.Messages != 3 || overview.Unread != 3 || overview.Pinned != 0 {
		t.Fatalf("概览统计异常: %+v", overview)
	}
	if overview.LastMessageAt == nil {
		t.Fatal("概览缺少最近消息时间")
	}
	if overview.Version == "" || overview.Commit == "" {
		t.Fatalf("概览缺少版本信息: %+v", overview)
	}

	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/topics", "", cookie, "")
	var topics struct {
		Topics []topicView `json:"topics"`
	}
	decodeData(t, recorder, env, &topics)
	if len(topics.Topics) != 2 {
		t.Fatalf("主题数量 = %d，期望 2", len(topics.Topics))
	}
	var alerts *topicView
	for i := range topics.Topics {
		if topics.Topics[i].Name == "alerts" {
			alerts = &topics.Topics[i]
		}
	}
	if alerts == nil || alerts.MessageCount != 2 || alerts.UnreadCount != 2 {
		t.Fatalf("主题统计异常: %+v", alerts)
	}

	recorder, env = doJSON(t, handler, http.MethodPatch, "/api/v1/topics/alerts",
		`{"display_name":"告警","description":"系统告警","retention_mode":"duration","retention_seconds":3600}`, cookie, "")
	var updated topicView
	decodeData(t, recorder, env, &updated)
	if updated.DisplayName != "告警" || updated.RetentionMode != model.RetentionDuration || updated.EffectiveSeconds != 3600 {
		t.Fatalf("主题更新响应异常: %+v", updated)
	}

	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/topics/alerts", "", cookie, "")
	var fetched topicView
	decodeData(t, recorder, env, &fetched)
	if fetched.DisplayName != "告警" || fetched.Description != "系统告警" {
		t.Fatalf("主题配置未持久化: %+v", fetched)
	}

	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/messages?topic=alerts", "", cookie, "")
	var list messageListResponse
	decodeData(t, recorder, env, &list)
	if len(list.Items) != 2 {
		t.Fatalf("alerts 消息数量 = %d，期望 2", len(list.Items))
	}

	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/messages/"+first.ID, "", cookie, "")
	var detail messageDetailView
	decodeData(t, recorder, env, &detail)
	if detail.Origin == nil || detail.Origin.Name != "管理员" {
		t.Fatalf("消息来源应用异常: %+v", detail.Origin)
	}
	if detail.Attachment == nil || detail.Attachment.URL != "https://example.com/files/backup.log" {
		t.Fatalf("消息附件异常: %+v", detail.Attachment)
	}
	if len(detail.Actions) != 1 || detail.Actions[0].Label != "打开" {
		t.Fatalf("消息动作异常: %+v", detail.Actions)
	}
	if detail.Retention.Mode != model.RetentionDuration || detail.Retention.Seconds != 3600 ||
		detail.Retention.EffectiveSeconds != 3600 {
		t.Fatalf("消息保留信息异常: %+v", detail.Retention)
	}
	if detail.ExpiresAt == nil {
		t.Fatal("有限保留消息应返回 expires_at")
	}
}

func TestAdminMessageFiltersPaginationAndState(t *testing.T) {
	handler, st := newAuthHandler(t)
	cookie := login(t, handler)

	first := publishMessage(t, handler, testAdminToken, "inbox", map[string]string{
		"X-Title": "磁盘告警", "X-Priority": "5", "X-Tags": "warning",
	}, "disk usage high")
	second := publishMessage(t, handler, testAdminToken, "inbox", map[string]string{
		"X-Title": "部署完成", "X-Priority": "4", "X-Tags": "info",
	}, "release ok")
	publishMessage(t, handler, testAdminToken, "inbox", map[string]string{
		"X-Title": "构建失败", "X-Priority": "5", "X-Tags": "warning",
	}, "compile error")
	fourth := publishMessage(t, handler, testAdminToken, "inbox", map[string]string{
		"X-Title": "磁盘清理", "X-Priority": "3", "X-Tags": "maintenance",
	}, "clean disk")
	publishMessage(t, handler, testAdminToken, "inbox", map[string]string{
		"X-Title": "无关消息", "X-Priority": "3", "X-Tags": "info",
	}, "hello")

	// 关键词覆盖标题与正文。
	recorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/messages?q=磁盘", "", cookie, "")
	var search messageListResponse
	decodeData(t, recorder, env, &search)
	if len(search.Items) != 2 {
		t.Fatalf("标题搜索命中 %d 条，期望 2", len(search.Items))
	}
	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/messages?q=disk", "", cookie, "")
	decodeData(t, recorder, env, &search)
	if len(search.Items) != 2 {
		t.Fatalf("正文搜索命中 %d 条，期望 2", len(search.Items))
	}

	// 组合筛选：标签 + 优先级 + 关键词。
	recorder, env = doJSON(t, handler, http.MethodGet,
		"/api/v1/messages?tag=warning&priority=5&q=disk", "", cookie, "")
	decodeData(t, recorder, env, &search)
	if len(search.Items) != 1 || search.Items[0].ID != first.ID {
		t.Fatalf("组合筛选结果异常: %+v", search.Items)
	}

	// 游标分页：逐页读取全部 5 条且不重复。
	seen := map[string]bool{}
	cursor := int64(0)
	for {
		path := "/api/v1/messages?limit=2"
		if cursor > 0 {
			path += "&cursor=" + itoa(cursor)
		}
		recorder, env = doJSON(t, handler, http.MethodGet, path, "", cookie, "")
		var page messageListResponse
		decodeData(t, recorder, env, &page)
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("分页重复返回消息 %s", item.ID)
			}
			seen[item.ID] = true
		}
		if page.NextCursor == 0 {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 5 {
		t.Fatalf("分页共返回 %d 条，期望 5 条", len(seen))
	}

	// 单条已读 / 未读。
	recorder, _ = doJSON(t, handler, http.MethodPut, "/api/v1/messages/"+first.ID+"/read", `{"read":true}`, cookie, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("标记已读状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/messages?status=read", "", cookie, "")
	decodeData(t, recorder, env, &search)
	if len(search.Items) != 1 || search.Items[0].ID != first.ID || !search.Items[0].Read {
		t.Fatalf("已读筛选结果异常: %+v", search.Items)
	}
	recorder, _ = doJSON(t, handler, http.MethodPut, "/api/v1/messages/"+first.ID+"/read", `{"read":false}`, cookie, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("标记未读状态码 = %d", recorder.Code)
	}

	// 钉住。
	recorder, _ = doJSON(t, handler, http.MethodPost, "/api/v1/messages/"+second.ID+"/pin", `{"pinned":true}`, cookie, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("钉住状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/messages?pinned=true", "", cookie, "")
	decodeData(t, recorder, env, &search)
	if len(search.Items) != 1 || search.Items[0].ID != second.ID || !search.Items[0].Pinned {
		t.Fatalf("钉住筛选结果异常: %+v", search.Items)
	}

	// 主题内全部已读。
	recorder, env = doJSON(t, handler, http.MethodPost, "/api/v1/messages/read-all", `{"topic":"inbox"}`, cookie, "")
	var marked struct {
		Marked int `json:"marked"`
	}
	decodeData(t, recorder, env, &marked)
	if marked.Marked != 5 {
		t.Fatalf("全部已读条数 = %d，期望 5", marked.Marked)
	}
	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/messages?status=unread", "", cookie, "")
	decodeData(t, recorder, env, &search)
	if len(search.Items) != 0 {
		t.Fatalf("全部已读后仍有 %d 条未读", len(search.Items))
	}

	// 删除单条消息，列表与详情都不再返回。
	recorder, _ = doJSON(t, handler, http.MethodDelete, "/api/v1/messages/"+fourth.ID, "", cookie, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("删除消息状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	recorder, _ = doJSON(t, handler, http.MethodGet, "/api/v1/messages/"+fourth.ID, "", cookie, "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("删除后详情状态码 = %d，期望 404", recorder.Code)
	}
	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/messages?limit=200", "", cookie, "")
	decodeData(t, recorder, env, &search)
	for _, item := range search.Items {
		if item.ID == fourth.ID {
			t.Fatal("删除后列表仍包含该消息")
		}
	}

	// 状态必须写入数据库，重启后可恢复。
	var readCount, deletedCount int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM message_state WHERE read_at IS NOT NULL AND deleted_at IS NULL`).
		Scan(&readCount); err != nil {
		t.Fatalf("查询已读状态失败: %v", err)
	}
	if readCount != 4 {
		t.Fatalf("数据库中已读消息数 = %d，期望 4", readCount)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM message_state WHERE deleted_at IS NOT NULL`).Scan(&deletedCount); err != nil {
		t.Fatalf("查询删除状态失败: %v", err)
	}
	if deletedCount != 1 {
		t.Fatalf("数据库中已删除消息数 = %d，期望 1", deletedCount)
	}
}

func TestAdminSettingsRulesAndDeliveries(t *testing.T) {
	handler, st := newAuthHandler(t)
	cookie := login(t, handler)

	recorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/settings", "", cookie, "")
	var settings settingsView
	decodeData(t, recorder, env, &settings)
	if settings.RetentionSeconds != 0 || settings.MaxMessageBytes <= 0 || settings.MaxAttachmentBytes <= 0 {
		t.Fatalf("默认设置异常: %+v", settings)
	}

	publishMessage(t, handler, testAdminToken, "retained", map[string]string{"X-Title": "有限保留"}, "body")
	recorder, env = doJSON(t, handler, http.MethodPut, "/api/v1/settings", `{"retention_seconds":3600}`, cookie, "")
	var updated struct {
		Settings        settingsView `json:"settings"`
		UpdatedMessages int64        `json:"updated_messages"`
	}
	decodeData(t, recorder, env, &updated)
	if updated.Settings.RetentionSeconds != 3600 {
		t.Fatalf("全局保留未更新: %+v", updated.Settings)
	}
	if updated.UpdatedMessages < 1 {
		t.Fatalf("全局保留变更应重算已有消息，实际 %d", updated.UpdatedMessages)
	}
	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/messages?topic=retained", "", cookie, "")
	var list messageListResponse
	decodeData(t, recorder, env, &list)
	if len(list.Items) != 1 || list.Items[0].ExpiresAt == nil {
		t.Fatalf("全局保留变更后消息应带 expires_at: %+v", list.Items)
	}

	// 规则 CRUD。
	recorder, env = doJSON(t, handler, http.MethodPost, "/api/v1/rules",
		`{"name":"告警转发","source_pattern":"alerts*","min_priority":4,"required_tags":["warning"],"action_type":"topic","target_topic":"ops"}`,
		cookie, "")
	var rule ruleView
	decodeData(t, recorder, env, &rule)
	if rule.ID == 0 || rule.ActionType != "topic" || rule.TargetTopic != "ops" || !rule.Enabled {
		t.Fatalf("创建规则响应异常: %+v", rule)
	}
	if rule.HeadersConfigured {
		t.Fatal("未配置请求头的规则不应标记 headers_configured")
	}

	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/rules", "", cookie, "")
	var rules struct {
		Rules []ruleView `json:"rules"`
	}
	decodeData(t, recorder, env, &rules)
	if len(rules.Rules) != 1 {
		t.Fatalf("规则数量 = %d，期望 1", len(rules.Rules))
	}

	recorder, env = doJSON(t, handler, http.MethodPut, "/api/v1/rules/"+itoa(rule.ID),
		`{"name":"Webhook 转发","enabled":false,"source_pattern":"*","min_priority":1,"action_type":"webhook","webhook_url":"https://example.com/hook","method":"post"}`,
		cookie, "")
	var updatedRule ruleView
	decodeData(t, recorder, env, &updatedRule)
	if updatedRule.Enabled || updatedRule.ActionType != "webhook" || updatedRule.Method != "POST" {
		t.Fatalf("更新规则响应异常: %+v", updatedRule)
	}

	invalidRules := []string{
		`{"name":"","source_pattern":"*","action_type":"topic","target_topic":"ops"}`,
		`{"name":"x","source_pattern":"*","action_type":"email"}`,
		`{"name":"x","source_pattern":"*","action_type":"webhook","webhook_url":"ftp://example.com"}`,
		`{"name":"x","source_pattern":"*","action_type":"topic","target_topic":"bad topic"}`,
		`{"name":"x","source_pattern":"*","min_priority":9,"action_type":"topic","target_topic":"ops"}`,
		`{"name":"x","source_pattern":"*","action_type":"topic","target_topic":"ops","headers":{"X-Key":"v"}}`,
	}
	for _, body := range invalidRules {
		recorder, _ = doJSON(t, handler, http.MethodPost, "/api/v1/rules", body, cookie, "")
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("非法规则 %s 状态码 = %d，期望 400", body, recorder.Code)
		}
	}

	// 投递记录列表与人工重试。
	now := int64(1700000000)
	if _, err := st.DB().Exec(`
		INSERT INTO deliveries (rule_id, message_id, status, attempts, max_attempts, last_error, created_at, updated_at)
		VALUES (?, 'msgDelivery01', 'dead', 5, 5, 'timeout', ?, ?)`, rule.ID, now, now); err != nil {
		t.Fatalf("写入投递记录失败: %v", err)
	}
	if _, err := st.DB().Exec(`
		INSERT INTO deliveries (rule_id, message_id, status, attempts, max_attempts, created_at, updated_at)
		VALUES (?, 'msgDelivery02', 'success', 1, 5, ?, ?)`, rule.ID, now, now); err != nil {
		t.Fatalf("写入投递记录失败: %v", err)
	}
	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/deliveries?status=dead", "", cookie, "")
	var deliveries struct {
		Deliveries []deliveryView `json:"deliveries"`
	}
	decodeData(t, recorder, env, &deliveries)
	if len(deliveries.Deliveries) != 1 || deliveries.Deliveries[0].LastError != "timeout" {
		t.Fatalf("投递筛选异常: %+v", deliveries.Deliveries)
	}
	deliveryID := deliveries.Deliveries[0].ID
	recorder, env = doJSON(t, handler, http.MethodPost, "/api/v1/deliveries/"+itoa(deliveryID)+"/retry", "", cookie, "")
	var retried struct {
		Status string `json:"status"`
	}
	decodeData(t, recorder, env, &retried)
	if retried.Status != "pending" {
		t.Fatalf("重试响应异常: %+v", retried)
	}
	var status string
	if err := st.DB().QueryRow(`SELECT status FROM deliveries WHERE id = ?`, deliveryID).Scan(&status); err != nil {
		t.Fatalf("查询投递状态失败: %v", err)
	}
	if status != "pending" {
		t.Fatalf("数据库中投递状态 = %q，期望 pending", status)
	}

	recorder, _ = doJSON(t, handler, http.MethodDelete, "/api/v1/rules/"+itoa(rule.ID), "", cookie, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("删除规则状态码 = %d", recorder.Code)
	}
	recorder, _ = doJSON(t, handler, http.MethodGet, "/api/v1/rules/"+itoa(rule.ID), "", cookie, "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("删除后查询规则状态码 = %d，期望 404", recorder.Code)
	}
}

func TestAdminValidationAndNoSecretLeak(t *testing.T) {
	handler, st := newAuthHandler(t)
	cookie := login(t, handler)
	message := publishMessage(t, handler, testAdminToken, "inbox", map[string]string{"X-Title": "校验"}, "body")

	badRequests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPatch, "/api/v1/topics/inbox", `{"display_name":"x","unknown":1}`},
		{http.MethodPatch, "/api/v1/topics/inbox", `{"retention_mode":"sometimes"}`},
		{http.MethodPatch, "/api/v1/topics/inbox", `{"retention_seconds":-5}`},
		{http.MethodPatch, "/api/v1/topics/inbox", `{not json`},
		{http.MethodPut, "/api/v1/settings", `{}`},
		{http.MethodPut, "/api/v1/settings", `{"retention_seconds":-1}`},
		{http.MethodPut, "/api/v1/settings", `{"retention_seconds":60,"extra":true}`},
		{http.MethodPut, "/api/v1/messages/" + message.ID + "/read", `{}`},
		{http.MethodPut, "/api/v1/messages/" + message.ID + "/read", `{"read":"yes"}`},
		{http.MethodPost, "/api/v1/messages/" + message.ID + "/pin", `{}`},
		{http.MethodPost, "/api/v1/messages/read-all", `{"topic":"bad topic"}`},
		{http.MethodPost, "/api/v1/messages/read-all", `{"unknown":true}`},
	}
	for _, item := range badRequests {
		recorder, _ := doJSON(t, handler, item.method, item.path, item.body, cookie, "")
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s %s 状态码 = %d，期望 400，响应 %s", item.method, item.path, recorder.Code, recorder.Body.String())
		}
	}

	badQueries := []string{
		"/api/v1/messages?status=weird",
		"/api/v1/messages?priority=9",
		"/api/v1/messages?priority=x",
		"/api/v1/messages?limit=0",
		"/api/v1/messages?limit=500",
		"/api/v1/messages?cursor=abc",
		"/api/v1/messages?pinned=maybe",
		"/api/v1/messages?topic=bad%20topic",
		"/api/v1/deliveries?status=weird",
		"/api/v1/deliveries?limit=0",
	}
	for _, path := range badQueries {
		recorder, _ := doJSON(t, handler, http.MethodGet, path, "", cookie, "")
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s 状态码 = %d，期望 400", path, recorder.Code)
		}
	}

	// 超大请求体必须拒绝。
	huge := `{"display_name":"` + strings.Repeat("a", 2<<20) + `"}`
	recorder, _ := doJSON(t, handler, http.MethodPatch, "/api/v1/topics/inbox", huge, cookie, "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("超大请求体状态码 = %d，期望 400", recorder.Code)
	}

	// 无凭据与越权访问。
	recorder, _ = doJSON(t, handler, http.MethodGet, "/api/v1/overview", "", nil, "")
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("无凭据访问状态码 = %d，期望 401", recorder.Code)
	}
	_, appToken := createToken(t, handler, cookie, `{"name":"只写","permissions":["publish"],"topic_patterns":["*"]}`)
	for _, path := range []string{"/api/v1/overview", "/api/v1/messages", "/api/v1/settings", "/api/v1/rules"} {
		recorder, _ = doJSON(t, handler, http.MethodGet, path, "", nil, appToken)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("应用令牌访问 %s 状态码 = %d，期望 403", path, recorder.Code)
		}
	}

	// 响应与数据库都不应泄露令牌哈希或完整令牌。
	forbidden := []string{"token_hash", testAdminToken, appToken, "headers_enc"}
	for _, path := range []string{"/api/v1/overview", "/api/v1/topics", "/api/v1/messages", "/api/v1/settings", "/api/v1/rules"} {
		recorder, _ = doJSON(t, handler, http.MethodGet, path, "", cookie, "")
		body := recorder.Body.String()
		for _, secret := range forbidden {
			if strings.Contains(body, secret) {
				t.Fatalf("%s 泄露敏感字段 %q: %s", path, secret, body)
			}
		}
	}
	var stored string
	if err := st.DB().QueryRow(`SELECT token_hash FROM tokens WHERE name = '只写'`).Scan(&stored); err != nil {
		t.Fatalf("查询令牌哈希失败: %v", err)
	}
	if stored == appToken {
		t.Fatal("数据库不应保存完整令牌")
	}
}

// itoa 避免在测试中重复引入 strconv。
func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 20)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

func TestLoginRateLimitAndRequestID(t *testing.T) {
	handler, _ := newAuthHandler(t)

	for i := 0; i < 5; i++ {
		recorder, _ := doJSON(t, handler, http.MethodPost, "/api/v1/auth/login", `{"token":"wrong"}`, nil, "")
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次失败登录状态码 = %d，期望 401", i+1, recorder.Code)
		}
	}
	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/auth/login", `{"token":"wrong"}`, nil, "")
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("超限登录状态码 = %d，期望 429", recorder.Code)
	}
	if env.Error == nil || env.Error.Code != "too_many_requests" {
		t.Fatalf("超限登录错误码异常: %+v", env.Error)
	}

	// 其他来源 IP 不受影响；只有回环代理传入的 X-Forwarded-For 会被信任。
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"token":"wrong"}`))
	request.RemoteAddr = "127.0.0.1:60000"
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	request.Header.Set("Content-Type", "application/json")
	other := httptest.NewRecorder()
	handler.ServeHTTP(other, request)
	if other.Code != http.StatusUnauthorized {
		t.Fatalf("其他来源登录状态码 = %d，期望 401", other.Code)
	}

	// 成功登录会清除失败计数：先失败 4 次再成功登录，之后仍可继续尝试。
	resetHandler, _ := newAuthHandler(t)
	for i := 0; i < 4; i++ {
		recorder, _ := doJSON(t, resetHandler, http.MethodPost, "/api/v1/auth/login", `{"token":"wrong"}`, nil, "")
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("重置前失败登录状态码 = %d，期望 401", recorder.Code)
		}
	}
	login(t, resetHandler)
	for i := 0; i < 5; i++ {
		recorder, _ := doJSON(t, resetHandler, http.MethodPost, "/api/v1/auth/login", `{"token":"wrong"}`, nil, "")
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("成功登录后第 %d 次失败状态码 = %d，期望 401", i+1, recorder.Code)
		}
	}
	recorder, _ = doJSON(t, resetHandler, http.MethodPost, "/api/v1/auth/login", `{"token":"wrong"}`, nil, "")
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("重置后再次超限状态码 = %d，期望 429", recorder.Code)
	}

	health := httptest.NewRecorder()
	handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if id := health.Header().Get(requestIDHeader); id == "" {
		t.Fatal("响应缺少 X-Request-ID")
	}
	provided := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	provided.Header.Set(requestIDHeader, "trace-123")
	health = httptest.NewRecorder()
	handler.ServeHTTP(health, provided)
	if id := health.Header().Get(requestIDHeader); id != "trace-123" {
		t.Fatalf("X-Request-ID 未回显，得到 %q", id)
	}
}
