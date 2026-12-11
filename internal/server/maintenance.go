package server

import (
	"net/http"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// maintenanceView 汇总最近清理结果与当前附件占用。
type maintenanceView struct {
	LastCleanup             *store.CleanupStats `json:"last_cleanup,omitempty"`
	AttachmentCount         int64               `json:"attachment_count"`
	AttachmentBytes         int64               `json:"attachment_bytes"`
	MaxTotalAttachmentBytes int64               `json:"max_total_attachment_bytes"`
}

func (s *Server) handleMaintenance(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	stats, err := s.store.LastCleanup(r.Context())
	if err != nil {
		s.logger.Error("读取清理统计失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "读取清理统计失败")
		return
	}
	count, bytes, err := s.store.AttachmentUsage(r.Context())
	if err != nil {
		s.logger.Error("统计附件占用失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "统计附件占用失败")
		return
	}
	writeData(w, http.StatusOK, maintenanceView{
		LastCleanup:             stats,
		AttachmentCount:         count,
		AttachmentBytes:         bytes,
		MaxTotalAttachmentBytes: s.cfg.MaxTotalAttachmentBytes,
	})
}
