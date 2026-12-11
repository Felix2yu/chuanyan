package server

import (
	"net/http"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/store"
)

func TestMaintenanceEndpoint(t *testing.T) {
	handler, st := newAuthHandler(t)
	cookie := login(t, handler)

	recorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/maintenance", "", cookie, "")
	var view struct {
		LastCleanup             *store.CleanupStats `json:"last_cleanup"`
		AttachmentCount         int64               `json:"attachment_count"`
		AttachmentBytes         int64               `json:"attachment_bytes"`
		MaxTotalAttachmentBytes int64               `json:"max_total_attachment_bytes"`
	}
	decodeData(t, recorder, env, &view)
	if view.LastCleanup != nil || view.AttachmentCount != 0 || view.AttachmentBytes != 0 {
		t.Fatalf("初始维护状态异常: %+v", view)
	}

	if err := st.RecordCleanup(t.Context(), store.CleanupStats{
		At: 100, Projections: 2, ControlEvents: 1, Attachments: 3,
	}); err != nil {
		t.Fatalf("写入清理统计失败: %v", err)
	}
	recorder, env = doJSON(t, handler, http.MethodGet, "/api/v1/maintenance", "", cookie, "")
	decodeData(t, recorder, env, &view)
	if view.LastCleanup == nil || view.LastCleanup.Projections != 2 ||
		view.LastCleanup.ControlEvents != 1 || view.LastCleanup.Attachments != 3 {
		t.Fatalf("清理统计异常: %+v", view.LastCleanup)
	}
}

func TestSettingsExposeReadOnlyEnvironmentConfig(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	recorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/settings", "", cookie, "")
	var view settingsView
	decodeData(t, recorder, env, &view)
	if !view.RetentionEditable {
		t.Fatal("全局保留应可编辑")
	}
	controlled := make(map[string]bool, len(view.EnvironmentControlled))
	for _, key := range view.EnvironmentControlled {
		controlled[key] = true
	}
	for _, key := range []string{
		"max_message_bytes", "max_attachment_bytes",
		"max_total_attachment_bytes", "cleanup_interval_seconds",
	} {
		if !controlled[key] {
			t.Fatalf("环境变量只读项缺少 %s: %+v", key, view.EnvironmentControlled)
		}
	}
}
