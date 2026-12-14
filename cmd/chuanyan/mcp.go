package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

// mcpBridgeTimeout 是单条消息的转发超时；工具调用可能触发规则投递，留足余量。
const mcpBridgeTimeout = 2 * time.Minute

// runMCPCommand 实现 `chuanyan mcp`：把 stdio 上的 JSON-RPC 消息转发到运行中的服务。
// 只做字节级转发，协议语义、鉴权与权限判断全部由服务端负责，避免出现第二套实现。
func runMCPCommand(ctx context.Context, args []string, logger *slog.Logger) int {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	endpoint := flags.String("url", "", "传言服务地址，默认取 CHUANYAN_BASE_URL 或 CHUANYAN_ADDR")
	token := flags.String("token", "", "应用令牌，默认取 CHUANYAN_TOKEN 或 CHUANYAN_ADMIN_TOKEN")
	flags.Usage = func() {
		fmt.Fprint(os.Stderr, "用法：chuanyan mcp [--url http://127.0.0.1:8090] [--token tk_...]\n\n"+
			"在 stdio 上提供 MCP，并转发给运行中的传言服务。仅支持转发到传言自身的 /mcp 端点。\n\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	rawToken := firstNonEmpty(*token, os.Getenv("CHUANYAN_TOKEN"), os.Getenv("CHUANYAN_ADMIN_TOKEN"))
	if rawToken == "" {
		logger.Error("缺少令牌：请通过 --token、CHUANYAN_TOKEN 或 CHUANYAN_ADMIN_TOKEN 提供")
		return 2
	}
	if err := bridgeMCP(ctx, os.Stdin, os.Stdout, resolveMCPEndpoint(*endpoint), rawToken, logger); err != nil {
		if ctx.Err() != nil {
			return 0
		}
		logger.Error("MCP 桥接中断", "err", err)
		return 1
	}
	return 0
}

// resolveMCPEndpoint 把服务地址补全为 /mcp 端点。
func resolveMCPEndpoint(explicit string) string {
	base := strings.TrimSpace(explicit)
	if base == "" {
		base = strings.TrimSpace(os.Getenv("CHUANYAN_BASE_URL"))
	}
	if base == "" {
		addr := strings.TrimSpace(os.Getenv("CHUANYAN_ADDR"))
		if addr == "" {
			addr = "127.0.0.1:8090"
		}
		base = "http://" + addr
	}
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/mcp") {
		return base
	}
	return base + "/mcp"
}

// bridgeMCP 逐行读取 stdin 上的 JSON-RPC 消息并转发到 HTTP 端点。
// 响应按行写回 stdout；stdout 只允许出现 JSON-RPC 消息，诊断信息一律走 stderr。
func bridgeMCP(ctx context.Context, stdin io.Reader, stdout io.Writer, endpoint, token string, logger *slog.Logger) error {
	client := &http.Client{Timeout: mcpBridgeTimeout}
	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	writer := bufio.NewWriter(stdout)
	defer func() {
		_ = writer.Flush()
	}()

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		payload := append([]byte(nil), line...)
		response, status, err := forwardMCP(ctx, client, endpoint, token, payload)
		if err != nil {
			logger.Error("转发 MCP 消息失败", "err", err)
			if writeErr := writeBridgeFailure(writer, payload, err); writeErr != nil {
				return writeErr
			}
			continue
		}
		if status == http.StatusAccepted || len(bytes.TrimSpace(response)) == 0 {
			// 通知没有响应体。
			continue
		}
		if _, err := writer.Write(bytes.TrimSpace(response)); err != nil {
			return err
		}
		if err := writer.WriteByte('\n'); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// forwardMCP 发送一条消息并返回响应体与状态码。
func forwardMCP(ctx context.Context, client *http.Client, endpoint, token string, payload []byte) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err := client.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, response.StatusCode, err
	}
	if response.StatusCode >= 300 {
		message := strings.TrimSpace(string(body))
		if len(message) > 300 {
			message = message[:300]
		}
		return nil, response.StatusCode, fmt.Errorf("服务返回 %d：%s", response.StatusCode, message)
	}
	return body, response.StatusCode, nil
}

// writeBridgeFailure 把转发失败包装成带原 id 的 JSON-RPC 错误，避免客户端一直等待。
func writeBridgeFailure(writer *bufio.Writer, request []byte, cause error) error {
	var envelope struct {
		ID json.RawMessage `json:"id"`
	}
	_ = json.Unmarshal(request, &envelope)
	id := envelope.ID
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    -32603,
			"message": "无法连接传言服务：" + cause.Error(),
		},
	})
	if err != nil {
		return err
	}
	if _, err := writer.Write(payload); err != nil {
		return err
	}
	if err := writer.WriteByte('\n'); err != nil {
		return err
	}
	return writer.Flush()
}

// firstNonEmpty 返回第一个非空的去空白值。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
