package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mcpCall 发送一条 MCP JSON-RPC 消息并返回原始响应。
func mcpCall(t *testing.T, handler http.Handler, body, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestMCPEndpointThroughMiddleware(t *testing.T) {
	handler, _ := newAuthHandler(t)

	unauthorized := mcpCall(t, handler, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "")
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("未带令牌状态码 = %d，期望 401", unauthorized.Code)
	}

	initialize := mcpCall(t, handler,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
		testAdminToken)
	if initialize.Code != http.StatusOK {
		t.Fatalf("initialize 状态码 = %d：%s", initialize.Code, initialize.Body.String())
	}
	var response struct {
		Result map[string]any `json:"result"`
		Error  any            `json:"error"`
	}
	if err := json.Unmarshal(initialize.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if response.Result["protocolVersion"] != "2025-11-25" {
		t.Fatalf("协商版本 = %v", response.Result["protocolVersion"])
	}

	// GET 必须返回 405，而不是落进 SPA 回退返回 HTML。
	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if get.Code != http.StatusMethodNotAllowed || !strings.Contains(get.Body.String(), `"jsonrpc"`) {
		t.Fatalf("GET /mcp = %d %q", get.Code, get.Body.String())
	}
}

func TestMCPPublishVisibleToAdminAPI(t *testing.T) {
	handler, _ := newAuthHandler(t)

	publish := mcpCall(t, handler,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"publish_message","arguments":{"topic":"mcp-topic","title":"来自 MCP","message":"hello"}}}`,
		testAdminToken)
	if publish.Code != http.StatusOK {
		t.Fatalf("发布状态码 = %d：%s", publish.Code, publish.Body.String())
	}
	var result struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(publish.Body.Bytes(), &result); err != nil {
		t.Fatalf("解析发布结果失败: %v", err)
	}
	if result.Result.IsError {
		t.Fatalf("发布失败: %s", result.Result.Content[0].Text)
	}

	recorder, envelope := doJSON(t, handler, http.MethodGet, "/api/v1/messages?topic=mcp-topic", "", nil, testAdminToken)
	if recorder.Code != http.StatusOK {
		t.Fatalf("管理 API 状态码 = %d：%s", recorder.Code, recorder.Body.String())
	}
	var page struct {
		Items []struct {
			Topic string `json:"topic"`
			Title string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal(envelope.Data, &page); err != nil {
		t.Fatalf("解析消息列表失败: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Topic != "mcp-topic" || page.Items[0].Title != "来自 MCP" {
		t.Fatalf("消息列表 = %+v", page.Items)
	}
}
