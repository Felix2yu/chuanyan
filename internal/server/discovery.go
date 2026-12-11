package server

import (
	"net/http"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/discovery"
)

// handleDiscovery 扫描本机应用，并用现有主题表标注是否已接入。
// 扫描本身只读文件系统；注册状态来自 topics，不引入新的存储表。
func (s *Server) handleDiscovery(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	if s.cfg.AppsRoot == "" {
		writeError(w, http.StatusBadRequest, "apps_root_not_configured", "尚未配置 CHUANYAN_APPS_ROOT，无法扫描本机应用")
		return
	}
	names, err := s.store.TopicNames(r.Context())
	if err != nil {
		s.logger.Error("读取主题列表失败", "err", err)
		writeError(w, http.StatusInternalServerError, "topic_lookup_failed", "读取主题列表失败")
		return
	}
	known := make(map[string]bool, len(names))
	for _, name := range names {
		known[name] = true
	}
	apps, err := discovery.Scan(s.cfg.AppsRoot, nil)
	if err != nil {
		s.logger.Error("扫描本机应用失败", "err", err, "root", s.cfg.AppsRoot)
		writeError(w, http.StatusBadRequest, "scan_failed", "扫描目录失败，请检查 CHUANYAN_APPS_ROOT")
		return
	}
	for i := range apps {
		apps[i].Registered = known[apps[i].SuggestedTopic]
	}
	writeData(w, http.StatusOK, map[string]any{"root": s.cfg.AppsRoot, "apps": apps})
}
