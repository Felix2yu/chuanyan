package ingress

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 本测试回放 apprise-go 生成的 golden 请求（internal/notify/chuanyan_golden_test.go），
// 是 chuanyan:// 契约的服务端一半。重新生成 golden 后需复制到 testdata/。

type contractRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

type contractExpect struct {
	Topic          string   `json:"topic"`
	Title          string   `json:"title"`
	Message        string   `json:"message"`
	Priority       int      `json:"priority"`
	Tags           []string `json:"tags"`
	Click          string   `json:"click"`
	ContentType    string   `json:"content_type"`
	AttachmentName string   `json:"attachment_name"`
	AttachmentURL  string   `json:"attachment_url"`
}

type contractCase struct {
	Name     string            `json:"name"`
	Expect   []contractExpect  `json:"expect"`
	Requests []contractRequest `json:"requests"`
}

type contractFile struct {
	AuthToken string         `json:"auth_token"`
	Cases     []contractCase `json:"cases"`
}

func TestChuanyanContractGolden(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "chuanyan_golden.json"))
	if err != nil {
		t.Fatalf("读取 golden 失败: %v", err)
	}
	var golden contractFile
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatalf("解析 golden 失败: %v", err)
	}
	if golden.AuthToken == "" || len(golden.Cases) == 0 {
		t.Fatal("golden 缺少 auth_token 或 cases")
	}

	env := newTestEnvWithToken(t, golden.AuthToken)
	for _, tc := range golden.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			for index, request := range tc.Requests {
				parsed, err := url.Parse(request.URL)
				if err != nil {
					t.Fatalf("请求 %d URL 解析失败: %v", index+1, err)
				}
				target := parsed.EscapedPath()
				if target == "" {
					target = "/"
				}
				if parsed.RawQuery != "" {
					target += "?" + parsed.RawQuery
				}
				httpRequest := httptest.NewRequest(request.Method, target, strings.NewReader(request.Body))
				for key, value := range request.Headers {
					httpRequest.Header.Set(key, value)
				}
				recorder := httptest.NewRecorder()
				env.handler.ServeHTTP(recorder, httpRequest)
				if recorder.Code != http.StatusOK {
					t.Fatalf("请求 %d 状态 = %d，期望 200；body=%s", index+1, recorder.Code, recorder.Body.String())
				}
			}
			for _, want := range tc.Expect {
				assertContractMessage(t, env, want)
			}
		})
	}
}

func assertContractMessage(t *testing.T, env *testEnv, want contractExpect) {
	t.Helper()
	items, err := env.store.CurrentMessages(context.Background(), want.Topic, 10)
	if err != nil {
		t.Fatalf("查询主题 %s 失败: %v", want.Topic, err)
	}
	if len(items) == 0 {
		t.Fatalf("主题 %s 没有消息", want.Topic)
	}
	got := items[0].Message
	if want.Title != "" && got.Title != want.Title {
		t.Fatalf("title = %q，期望 %q", got.Title, want.Title)
	}
	if want.Message != "" && got.Message != want.Message {
		t.Fatalf("message = %q，期望 %q", got.Message, want.Message)
	}
	if want.Priority != 0 && got.Priority != want.Priority {
		t.Fatalf("priority = %d，期望 %d", got.Priority, want.Priority)
	}
	if len(want.Tags) > 0 && strings.Join(got.Tags, ",") != strings.Join(want.Tags, ",") {
		t.Fatalf("tags = %v，期望 %v", got.Tags, want.Tags)
	}
	if want.Click != "" && got.Click != want.Click {
		t.Fatalf("click = %q，期望 %q", got.Click, want.Click)
	}
	if want.ContentType != "" && got.ContentType != want.ContentType {
		t.Fatalf("content_type = %q，期望 %q", got.ContentType, want.ContentType)
	}
	if want.AttachmentName != "" {
		if got.Attachment == nil || got.Attachment.Name != want.AttachmentName {
			t.Fatalf("attachment = %+v，期望名称 %q", got.Attachment, want.AttachmentName)
		}
	}
	if want.AttachmentURL != "" {
		if got.Attachment == nil || got.Attachment.URL != want.AttachmentURL {
			t.Fatalf("attachment URL = %+v，期望 %q", got.Attachment, want.AttachmentURL)
		}
	}
}
