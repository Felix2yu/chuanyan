package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/store"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "chuanyan.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(st, message.New(st, 0, nil), 0, WithLogger(logger), WithVersion("test-version"))
}

func adminIdentity() *auth.Identity {
	return &auth.Identity{
		TokenID:       1,
		Name:          "管理员",
		IsAdmin:       true,
		Permissions:   []string{auth.PermissionPublish, auth.PermissionSubscribe},
		TopicPatterns: []string{"*"},
	}
}

func scopedIdentity(patterns ...string) *auth.Identity {
	return &auth.Identity{
		TokenID:       2,
		Name:          "应用",
		Permissions:   []string{auth.PermissionPublish, auth.PermissionSubscribe},
		TopicPatterns: patterns,
	}
}

// dispatchRaw 用官方 SDK 的无状态 HTTP 处理器处理一条 JSON-RPC 报文，
// 并把测试身份注入请求 context（等价于生产 HTTPHandler 鉴权后的行为）。
func dispatchRaw(t *testing.T, server *Server, identity *auth.Identity, payload []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://chuanyan.local/mcp", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	if identity != nil {
		req = req.WithContext(withIdentity(req.Context(), identity))
	}
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server.sdk },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, DisableLocalhostProtection: true},
	)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

// call 发送一条 JSON-RPC 请求并要求返回响应。
func call(t *testing.T, server *Server, identity *auth.Identity, method string, params any) *Response {
	t.Helper()
	request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	headers := map[string]string{}
	if method == "server/discover" {
		headers["MCP-Protocol-Version"] = ProtocolLatest
		headers["Mcp-Method"] = method
		request["params"] = map[string]any{
			"_meta": map[string]any{
				mcp.MetaKeyProtocolVersion:    ProtocolLatest,
				mcp.MetaKeyClientInfo:         map[string]any{"name": "test", "version": "1"},
				mcp.MetaKeyClientCapabilities: map[string]any{},
			},
		}
	} else if params != nil {
		request["params"] = params
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("序列化参数失败: %v", err)
	}
	recorder := dispatchRaw(t, server, identity, encoded, headers)
	if recorder.Code != http.StatusOK {
		t.Fatalf("方法 %s 状态码 = %d：%s", method, recorder.Code, recorder.Body.String())
	}
	var response Response
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v（%s）", err, recorder.Body.String())
	}
	return &response
}

// callTool 调用工具并通过文本内容还原结构化结果，真实覆盖序列化路径。
func callTool(t *testing.T, server *Server, identity *auth.Identity, name string, args any) (map[string]any, bool) {
	t.Helper()
	response := call(t, server, identity, "tools/call", map[string]any{"name": name, "arguments": args})
	if response.Error != nil {
		t.Fatalf("工具 %s 返回协议错误: %+v", name, response.Error)
	}
	isError, _ := response.Result["isError"].(bool)
	content, ok := response.Result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("工具 %s 缺少内容块: %+v", name, response.Result)
	}
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)
	if isError {
		return map[string]any{"text": text}, true
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		t.Fatalf("工具 %s 文本内容不是 JSON: %v（%s）", name, err, text)
	}
	return decoded, false
}

func TestInitializeNegotiatesProtocolVersion(t *testing.T) {
	server := newTestServer(t)

	response := call(t, server, adminIdentity(), "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "1.0.0"},
	})
	if response.Error != nil {
		t.Fatalf("initialize 失败: %+v", response.Error)
	}
	if got := response.Result["protocolVersion"]; got != "2025-06-18" {
		t.Fatalf("协议版本 = %v，期望回显 2025-06-18", got)
	}
	capabilities, ok := response.Result["capabilities"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 capabilities: %+v", response.Result)
	}
	if _, ok := capabilities["tools"]; !ok {
		t.Fatalf("capabilities 未声明 tools: %+v", capabilities)
	}

	fallback := call(t, server, adminIdentity(), "initialize", map[string]any{"protocolVersion": "1900-01-01"})
	if got := fallback.Result["protocolVersion"]; got != ProtocolLegacyFallback {
		t.Fatalf("未知版本回退 = %v，期望 %s", got, ProtocolLegacyFallback)
	}
}

func TestDiscoverListsSupportedVersions(t *testing.T) {
	server := newTestServer(t)
	response := call(t, server, adminIdentity(), "server/discover", nil)
	versions, ok := response.Result["supportedVersions"].([]any)
	if !ok || len(versions) == 0 || versions[0] != ProtocolLatest {
		t.Fatalf("supportedVersions = %+v", response.Result["supportedVersions"])
	}
	meta, ok := response.Result["_meta"].(map[string]any)
	if !ok {
		t.Fatalf("discover 缺少 _meta")
	}
	info, _ := meta[mcp.MetaKeyServerInfo].(map[string]any)
	if info["name"] != "chuanyan" {
		t.Fatalf("serverInfo = %+v", info)
	}
}

func TestToolsListDescribesSchemas(t *testing.T) {
	server := newTestServer(t)
	response := call(t, server, adminIdentity(), "tools/list", nil)
	rawTools, ok := response.Result["tools"].([]any)
	if !ok || len(rawTools) != len(server.toolOrder) {
		t.Fatalf("工具数量 = %v，期望 %d", response.Result["tools"], len(server.toolOrder))
	}
	names := make(map[string]bool, len(rawTools))
	for _, item := range rawTools {
		entry, _ := item.(map[string]any)
		name, _ := entry["name"].(string)
		names[name] = true
		decoded, ok := entry["inputSchema"].(map[string]any)
		if !ok || decoded["type"] != "object" {
			t.Fatalf("工具 %s 的参数模式无效: %+v", name, entry["inputSchema"])
		}
		if description, _ := entry["description"].(string); strings.TrimSpace(description) == "" {
			t.Fatalf("工具 %s 缺少说明", name)
		}
	}
	for _, required := range []string{"publish_message", "list_messages", "get_message", "list_topics", "set_message_read"} {
		if !names[required] {
			t.Fatalf("缺少工具 %s", required)
		}
	}
}

func TestUnknownMethodAndNotification(t *testing.T) {
	server := newTestServer(t)
	// 未知方法由 HTTP 包装层回 JSON-RPC -32601（见 http_test）；SDK 直连层只验通知与缺身份。
	rec := dispatchRaw(t, server, adminIdentity(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), nil)
	if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Fatalf("通知应回 202 空响应，实际 %d %q", rec.Code, rec.Body.String())
	}
	// 协议层 ping 不需要身份；工具层缺身份时以 isError 返回明确提示。
	result, isError := callTool(t, server, nil, "whoami", nil)
	if !isError || !strings.Contains(result["text"].(string), "缺少调用者身份") {
		t.Fatalf("缺少身份时调用工具应报错: %+v", result)
	}
}

func TestPublishThenReadArchiveFlow(t *testing.T) {
	server := newTestServer(t)
	identity := adminIdentity()

	published, isError := callTool(t, server, identity, "publish_message", map[string]any{
		"topic":    "app-deploy",
		"title":    "构建完成",
		"message":  "部署到生产环境",
		"priority": "high",
		"tags":     []string{"ci"},
	})
	if isError {
		t.Fatalf("发布失败: %v", published["text"])
	}
	id, _ := published["id"].(string)
	if id == "" {
		t.Fatalf("发布结果缺少 id: %+v", published)
	}
	if priority, _ := published["priority"].(float64); priority != 4 {
		t.Fatalf("优先级 = %v，期望 4", published["priority"])
	}

	listing, isError := callTool(t, server, identity, "list_messages", map[string]any{"topic": "app-deploy"})
	if isError {
		t.Fatalf("列表失败: %v", listing["text"])
	}
	if count, _ := listing["count"].(float64); count != 1 {
		t.Fatalf("消息数 = %v，期望 1", listing["count"])
	}

	detail, isError := callTool(t, server, identity, "get_message", map[string]any{"id": id})
	if isError {
		t.Fatalf("详情失败: %v", detail["text"])
	}
	if detail["title"] != "构建完成" {
		t.Fatalf("详情标题 = %v", detail["title"])
	}
	if _, ok := detail["retention"].(map[string]any); !ok {
		t.Fatalf("详情缺少保留策略: %+v", detail)
	}

	marked, isError := callTool(t, server, identity, "set_message_read", map[string]any{"id": id})
	if isError || marked["read"] != true {
		t.Fatalf("标记已读失败: %+v", marked)
	}
	unread, _ := callTool(t, server, identity, "list_messages", map[string]any{"topic": "app-deploy", "status": "unread"})
	if count, _ := unread["count"].(float64); count != 0 {
		t.Fatalf("未读数 = %v，期望 0", unread["count"])
	}

	archived, isError := callTool(t, server, identity, "set_message_archived", map[string]any{"id": id})
	if isError || archived["archived"] != true {
		t.Fatalf("归档失败: %+v", archived)
	}
	visible, _ := callTool(t, server, identity, "list_messages", map[string]any{"topic": "app-deploy"})
	if count, _ := visible["count"].(float64); count != 0 {
		t.Fatalf("归档后列表 = %v，期望 0", visible["count"])
	}
	archivedList, _ := callTool(t, server, identity, "list_messages", map[string]any{"topic": "app-deploy", "status": "archived"})
	if count, _ := archivedList["count"].(float64); count != 1 {
		t.Fatalf("归档列表 = %v，期望 1", archivedList["count"])
	}
}

func TestPublishRequiresPermissionAndScope(t *testing.T) {
	server := newTestServer(t)

	readonly := &auth.Identity{TokenID: 3, Name: "只读", Permissions: []string{auth.PermissionSubscribe}, TopicPatterns: []string{"*"}}
	result, isError := callTool(t, server, readonly, "publish_message", map[string]any{"topic": "ops", "message": "x"})
	if !isError || !strings.Contains(result["text"].(string), "publish") {
		t.Fatalf("缺少权限时应拒绝: %+v", result)
	}

	scoped := scopedIdentity("app-*")
	result, isError = callTool(t, server, scoped, "publish_message", map[string]any{"topic": "ops", "message": "x"})
	if !isError || !strings.Contains(result["text"].(string), "无权访问主题") {
		t.Fatalf("越界主题应拒绝: %+v", result)
	}

	result, isError = callTool(t, server, scoped, "publish_message", map[string]any{"topic": "app-ok", "message": "x"})
	if isError {
		t.Fatalf("范围内发布失败: %v", result["text"])
	}
}

func TestListMessagesRespectsTopicScope(t *testing.T) {
	server := newTestServer(t)
	admin := adminIdentity()
	for _, topic := range []string{"app-one", "app-two", "ops-three"} {
		if _, isError := callTool(t, server, admin, "publish_message", map[string]any{"topic": topic, "message": "m"}); isError {
			t.Fatalf("准备数据失败: %s", topic)
		}
	}
	scoped := scopedIdentity("app-*")
	listing, isError := callTool(t, server, scoped, "list_messages", nil)
	if isError {
		t.Fatalf("范围内列表失败: %v", listing["text"])
	}
	if count, _ := listing["count"].(float64); count != 2 {
		t.Fatalf("范围内消息数 = %v，期望 2", listing["count"])
	}

	topics, isError := callTool(t, server, scoped, "list_topics", nil)
	if isError {
		t.Fatalf("主题列表失败: %v", topics["text"])
	}
	items, _ := topics["topics"].([]any)
	if len(items) != 2 {
		t.Fatalf("可见主题数 = %d，期望 2", len(items))
	}

	if _, isError := callTool(t, server, scoped, "list_messages", map[string]any{"topic": "ops-three"}); !isError {
		t.Fatalf("越界主题查询应被拒绝")
	}
}

func TestAdminOnlyTools(t *testing.T) {
	server := newTestServer(t)
	scoped := scopedIdentity("app-*")

	if result, isError := callTool(t, server, scoped, "get_overview", nil); !isError {
		t.Fatalf("非管理员应被拒绝: %+v", result)
	}
	overview, isError := callTool(t, server, adminIdentity(), "get_overview", nil)
	if isError {
		t.Fatalf("管理员概览失败: %v", overview["text"])
	}
	if _, ok := overview["topics"]; !ok {
		t.Fatalf("概览缺少 topics: %+v", overview)
	}

	if result, isError := callTool(t, server, scoped, "create_topic", map[string]any{"name": "new-topic"}); !isError {
		t.Fatalf("非管理员建主题应被拒绝: %+v", result)
	}
	if result, isError := callTool(t, server, adminIdentity(), "create_topic", map[string]any{"name": "new-topic", "display_name": "新主题"}); isError {
		t.Fatalf("建主题失败: %v", result["text"])
	}
	if result, isError := callTool(t, server, adminIdentity(), "create_topic", map[string]any{"name": "new-topic"}); !isError {
		t.Fatalf("重复建主题应失败: %+v", result)
	}
	if result, isError := callTool(t, server, adminIdentity(), "create_topic", map[string]any{"name": "bad name!"}); !isError {
		t.Fatalf("非法主题名应失败: %+v", result)
	}
}

func TestResources(t *testing.T) {
	server := newTestServer(t)
	if _, isError := callTool(t, server, adminIdentity(), "publish_message", map[string]any{"topic": "res-topic", "message": "m"}); isError {
		t.Fatalf("准备数据失败")
	}

	response := call(t, server, adminIdentity(), "resources/read", map[string]any{"uri": topicsResourceURI})
	if response.Error != nil {
		t.Fatalf("读取主题资源失败: %+v", response.Error)
	}
	contents, _ := response.Result["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("资源内容数 = %d，期望 1", len(contents))
	}
	content, _ := contents[0].(map[string]any)
	if content["mimeType"] != "application/json" || !strings.Contains(content["text"].(string), "res-topic") {
		t.Fatalf("资源内容异常: %+v", content)
	}

	missing := call(t, server, adminIdentity(), "resources/read", map[string]any{"uri": "chuanyan://missing"})
	if missing.Error == nil || missing.Error.Code != codeInvalidParams {
		t.Fatalf("未知资源错误 = %+v", missing.Error)
	}

	scoped := scopedIdentity("app-*")
	denied := call(t, server, scoped, "resources/read", map[string]any{"uri": overviewResourceURI})
	if denied.Error == nil || denied.Error.Code != codeInvalidParams {
		t.Fatalf("非管理员读取概览资源 = %+v", denied.Error)
	}
}

func TestPublishValidatesArguments(t *testing.T) {
	server := newTestServer(t)
	identity := adminIdentity()
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"空正文", map[string]any{"topic": "ops", "message": ""}, "message 不能为空"},
		{"非法主题", map[string]any{"topic": "bad name", "message": "x"}, "主题名无效"},
		{"非法优先级", map[string]any{"topic": "ops", "message": "x", "priority": 9}, "priority"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			result, isError := callTool(t, server, identity, "publish_message", testCase.args)
			if !isError || !strings.Contains(result["text"].(string), testCase.want) {
				t.Fatalf("结果 = %+v，期望包含 %q", result, testCase.want)
			}
		})
	}
}
