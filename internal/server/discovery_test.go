package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/discovery"
)

func TestDiscoveryRequiresAdminAndConfiguredRoot(t *testing.T) {
	handler, _ := newAuthHandler(t)

	rec, _ := doJSON(t, handler, http.MethodGet, "/api/v1/discovery", "", nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未认证状态码 = %d，期望 401", rec.Code)
	}

	rec, env := doJSON(t, handler, http.MethodGet, "/api/v1/discovery", "", nil, testAdminToken)
	if rec.Code != http.StatusBadRequest || env.Error == nil || env.Error.Code != "apps_root_not_configured" {
		t.Fatalf("未配置根目录：状态码 %d，响应 %s", rec.Code, rec.Body.String())
	}
}

func TestDiscoveryMarksRegisteredByExistingTopic(t *testing.T) {
	root := t.TempDir()
	for name, signal := range map[string]string{
		"alpha-app": "ntfy webhook apprise",
		"beta-app":  "ntfy",
	} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(signal), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	handler, _ := newAuthHandlerWith(t, func(cfg *config.Config) { cfg.AppsRoot = root })
	publishMessage(t, handler, testAdminToken, "app-alpha-app", nil, "hello")

	rec, env := doJSON(t, handler, http.MethodGet, "/api/v1/discovery", "", nil, testAdminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，响应 %s", rec.Code, rec.Body.String())
	}
	var data struct {
		Root string          `json:"root"`
		Apps []discovery.App `json:"apps"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if data.Root != root || len(data.Apps) != 2 {
		t.Fatalf("响应不符: root=%q apps=%+v", data.Root, data.Apps)
	}
	marked := map[string]bool{}
	for _, app := range data.Apps {
		marked[app.ID] = app.Registered
	}
	if !marked["alpha-app"] || marked["beta-app"] {
		t.Fatalf("注册状态未按主题联动: %+v", marked)
	}
}
