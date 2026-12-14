package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResolveMCPEndpoint(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:8090":      "http://127.0.0.1:8090/mcp",
		"http://127.0.0.1:8090/":     "http://127.0.0.1:8090/mcp",
		"https://notify.example/mcp": "https://notify.example/mcp",
	}
	for input, want := range cases {
		if got := resolveMCPEndpoint(input); got != want {
			t.Fatalf("resolveMCPEndpoint(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestBridgeMCPForwardsMessages(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/mcp" {
			t.Errorf("路径 = %q，期望 /mcp", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tk_test" {
			t.Errorf("Authorization = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("读取请求体失败: %v", err)
		}
		var request struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			t.Errorf("请求体不是 JSON: %v", err)
		}
		if len(request.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"ok":true}}`, request.ID)
	}))
	defer server.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		"",
	}, "\n")
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := bridgeMCP(context.Background(), strings.NewReader(input), &output, server.URL+"/mcp", "tk_test", logger); err != nil {
		t.Fatalf("桥接失败: %v", err)
	}
	if calls != 2 {
		t.Fatalf("转发次数 = %d，期望 2", calls)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("输出行数 = %d，期望 1（通知不应有响应）：%q", len(lines), output.String())
	}
	if !strings.Contains(lines[0], `"id":1`) || !strings.Contains(lines[0], `"ok":true`) {
		t.Fatalf("输出内容异常: %s", lines[0])
	}
}

func TestBridgeMCPReportsTransportFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer server.Close()

	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	input := `{"jsonrpc":"2.0","id":9,"method":"ping"}` + "\n"
	if err := bridgeMCP(context.Background(), strings.NewReader(input), &output, server.URL+"/mcp", "tk_test", logger); err != nil {
		t.Fatalf("桥接不应直接失败: %v", err)
	}
	var response struct {
		ID    json.RawMessage `json:"id"`
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &response); err != nil {
		t.Fatalf("输出不是 JSON-RPC 错误: %v（%q）", err, output.String())
	}
	if string(response.ID) != "9" || response.Error.Code != -32603 {
		t.Fatalf("错误响应 = %+v", response)
	}
	if !strings.Contains(response.Error.Message, "500") {
		t.Fatalf("错误信息未包含状态码: %q", response.Error.Message)
	}
}
