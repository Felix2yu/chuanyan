package server

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/realtime"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/util"
)

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request, p string, principal *Principal) {
	if principal == nil {
		s.writeError(w, http.StatusUnauthorized, 401, "unauthorized")
		return
	}
	if principal.Source != nil {
		if strings.HasPrefix(p, "/api/v1/bridge/") {
			s.handleBridgeAPI(w, r, p, principal)
			return
		}
		s.writeError(w, http.StatusForbidden, 403, "admin token required")
		return
	}
	if !principal.Admin {
		s.writeError(w, http.StatusForbidden, 403, "admin token required")
		return
	}
	switch {
	case p == "/api/v1/bootstrap" && r.Method == http.MethodGet:
		s.handleBootstrap(w, r)
	case p == "/api/v1/stream" && r.Method == http.MethodGet:
		s.handleAdminStream(w, r, principal)
	case p == "/api/v1/messages" && r.Method == http.MethodGet:
		s.handleMessagesList(w, r)
	case p == "/api/v1/messages" && r.Method == http.MethodPost:
		s.handleAdminPublish(w, r, principal)
	case p == "/api/v1/messages/bulk" && r.Method == http.MethodPost:
		s.handleMessagesBulk(w, r)
	case p == "/api/v1/messages/read-all" && r.Method == http.MethodPost:
		s.handleMessagesReadAll(w, r)
	case strings.HasPrefix(p, "/api/v1/messages/") && (r.Method == http.MethodGet || r.Method == http.MethodPatch || r.Method == http.MethodDelete):
		s.handleMessageItem(w, r, strings.TrimPrefix(p, "/api/v1/messages/"))
	case p == "/api/v1/topics" && r.Method == http.MethodGet:
		s.handleTopicsAdmin(w, r)
	case p == "/api/v1/topics" && r.Method == http.MethodPost:
		s.handleTopicCreate(w, r)
	case strings.HasPrefix(p, "/api/v1/topics/") && strings.HasSuffix(p, "/clear") && r.Method == http.MethodPost:
		id, _ := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(p, "/api/v1/topics/"), "/clear"))
		s.handleTopicClear(w, r, id)
	case strings.HasPrefix(p, "/api/v1/topics/") && (r.Method == http.MethodPatch || r.Method == http.MethodDelete || r.Method == http.MethodGet):
		id, _ := url.PathUnescape(strings.TrimPrefix(p, "/api/v1/topics/"))
		s.handleTopicItem(w, r, id)
	case p == "/api/v1/settings" && r.Method == http.MethodGet:
		s.handleSettingsGet(w, r)
	case p == "/api/v1/settings" && r.Method == http.MethodPatch:
		s.handleSettingsPatch(w, r)
	case p == "/api/v1/settings/token" && r.Method == http.MethodPost:
		s.handleTokenRotate(w)
	case p == "/api/v1/maintenance/prune" && r.Method == http.MethodPost:
		s.pruneOnce()
		st, _ := s.store.Stats()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stats": st})
	case strings.HasPrefix(p, "/api/v1/bridge/"):
		s.handleBridgeAPI(w, r, p, principal)
	case p == "/api/v1/bridge":
		s.handleBridgeAPI(w, r, p, principal)
	default:
		s.writeError(w, http.StatusNotFound, 404, "not found")
	}
}

func (s *Server) handleBootstrap(w http.ResponseWriter, _ *http.Request) {
	settings := s.store.Settings()
	stats, err := s.store.Stats()
	if err != nil {
		s.serverError(w, err)
		return
	}
	topics, err := s.store.ListTopics()
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instance": map[string]any{
			"name":            settings.InstanceName,
			"version":         config.Version,
			"base_url":        s.cfg.BaseURL,
			"local_anonymous": s.cfg.AllowLocalAnonymous,
			"apps_root":       s.cfg.AppsRoot,
			"started_at":      s.started.Unix(),
			"uptime_seconds":  int64(time.Since(s.started).Seconds()),
			"subscribers":     s.hub.SubscriberCount(),
		},
		"stats":  stats,
		"topics": topics,
		"settings": map[string]any{
			"instance_name":             settings.InstanceName,
			"default_retention_seconds": settings.DefaultRetentionSeconds,
			"default_max_messages":      settings.DefaultMaxMessages,
		},
		"bridge": map[string]any{
			"sources": stats.Sources,
			"routes":  stats.Routes,
		},
	})
}

func (s *Server) handleMessagesList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.ListFilter{
		View:      q.Get("view"),
		Topic:     q.Get("topic"),
		Query:     q.Get("q"),
		Tag:       q.Get("tag"),
		Source:    q.Get("source"),
		Priority:  parseInt(q.Get("priority"), 0),
		Limit:     parseInt(q.Get("limit"), 100),
		BeforeSeq: parseInt64(q.Get("before")),
		Scheduled: parseBool(q.Get("scheduled"), false),
	}
	if f.View == "" {
		f.View = "all"
	}
	res, err := s.store.ListMessages(f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMessageItem(w http.ResponseWriter, r *http.Request, id string) {
	id, _ = url.PathUnescape(id)
	switch r.Method {
	case http.MethodGet:
		m, err := s.store.GetMessage(id)
		if err != nil {
			s.writeError(w, http.StatusNotFound, 404, "message not found")
			return
		}
		writeJSON(w, http.StatusOK, m)
	case http.MethodDelete:
		m, err := s.store.DeleteMessage(id)
		if err != nil {
			s.writeError(w, http.StatusNotFound, 404, "message not found")
			return
		}
		_ = s.attach.Delete(m.LocalPath)
		s.hub.Broadcast(realtime.Event{Event: model.EventDelete, ID: m.ID, Topic: m.Topic, Time: time.Now().Unix()})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case http.MethodPatch:
		var body struct {
			Read   *bool `json:"read"`
			Pinned *bool `json:"pinned"`
		}
		if err := readJSON(r, &body, 64*1024); err != nil {
			s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
			return
		}
		m, err := s.store.GetMessage(id)
		if err != nil {
			s.writeError(w, http.StatusNotFound, 404, "message not found")
			return
		}
		if body.Read != nil {
			m, err = s.store.SetRead(id, *body.Read)
			if err != nil {
				s.serverError(w, err)
				return
			}
		}
		if body.Pinned != nil {
			m, err = s.store.SetPinned(id, *body.Pinned)
			if err != nil {
				s.serverError(w, err)
				return
			}
		}
		s.hub.Broadcast(realtime.Event{Event: model.EventUpdate, Message: m, Topic: m.Topic, Time: time.Now().Unix(), AdminOnly: true})
		writeJSON(w, http.StatusOK, m)
	}
}

func (s *Server) handleMessagesBulk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs    []string `json:"ids"`
		Action string   `json:"action"`
	}
	if err := readJSON(r, &body, 256*1024); err != nil {
		s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
		return
	}
	if len(body.IDs) == 0 {
		s.writeError(w, http.StatusBadRequest, 400, "ids is required")
		return
	}
	affected := 0
	switch body.Action {
	case "delete":
		deleted, err := s.store.DeleteMessages(body.IDs)
		if err != nil {
			s.serverError(w, err)
			return
		}
		for _, d := range deleted {
			_ = s.attach.Delete(d.AttachmentPath)
			s.hub.Broadcast(realtime.Event{Event: model.EventDelete, ID: d.ID, Topic: d.Topic, Time: time.Now().Unix()})
		}
		affected = len(deleted)
	case "read", "unread":
		for _, id := range body.IDs {
			m, err := s.store.SetRead(id, body.Action == "read")
			if err != nil {
				continue
			}
			affected++
			s.hub.Broadcast(realtime.Event{Event: model.EventUpdate, Message: m, Topic: m.Topic, Time: time.Now().Unix(), AdminOnly: true})
		}
	case "pin", "unpin":
		for _, id := range body.IDs {
			m, err := s.store.SetPinned(id, body.Action == "pin")
			if err != nil {
				continue
			}
			affected++
			s.hub.Broadcast(realtime.Event{Event: model.EventUpdate, Message: m, Topic: m.Topic, Time: time.Now().Unix(), AdminOnly: true})
		}
	default:
		s.writeError(w, http.StatusBadRequest, 400, "unknown action")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "affected": affected})
}

func (s *Server) handleMessagesReadAll(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Topic string `json:"topic"`
	}
	_ = readJSON(r, &body, 8192)
	n, err := s.store.MarkAllRead(body.Topic)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.hub.Broadcast(realtime.Event{Event: model.EventClear, Topic: body.Topic, Time: time.Now().Unix(), AdminOnly: true})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "affected": n})
}

func (s *Server) handleTopicsAdmin(w http.ResponseWriter, _ *http.Request) {
	topics, err := s.store.ListTopics()
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"topics": topics})
}

func (s *Server) handleTopicCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID               string `json:"id"`
		Description      string `json:"description"`
		Color            string `json:"color"`
		RetentionSeconds *int64 `json:"retention_seconds"`
		MaxMessages      int64  `json:"max_messages"`
	}
	if err := readJSON(r, &body, 64*1024); err != nil {
		s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
		return
	}
	if !util.IsTopic(body.ID) {
		s.writeError(w, http.StatusBadRequest, 400, "invalid topic")
		return
	}
	retention := int64(-1)
	if body.RetentionSeconds != nil {
		retention = *body.RetentionSeconds
	}
	t, err := s.store.UpdateTopic(body.ID, body.Description, body.Color, retention, body.MaxMessages)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.hub.Broadcast(realtime.Event{Event: model.EventTopicUpdate, Topic: body.ID, TopicObj: t, Time: time.Now().Unix(), AdminOnly: true})
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleTopicItem(w http.ResponseWriter, r *http.Request, id string) {
	if !util.IsTopic(id) {
		s.writeError(w, http.StatusBadRequest, 400, "invalid topic")
		return
	}
	switch r.Method {
	case http.MethodGet:
		t, err := s.store.GetTopic(id)
		if err != nil {
			s.writeError(w, http.StatusNotFound, 404, "topic not found")
			return
		}
		writeJSON(w, http.StatusOK, t)
	case http.MethodPatch:
		current, err := s.store.GetTopic(id)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.serverError(w, err)
			return
		}
		if current == nil {
			current = &model.Topic{ID: id, RetentionSeconds: -1}
		}
		var body struct {
			Description      *string `json:"description"`
			Color            *string `json:"color"`
			RetentionSeconds *int64  `json:"retention_seconds"`
			MaxMessages      *int64  `json:"max_messages"`
		}
		if err := readJSON(r, &body, 64*1024); err != nil {
			s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
			return
		}
		if body.Description != nil {
			current.Description = *body.Description
		}
		if body.Color != nil {
			current.Color = *body.Color
		}
		if body.RetentionSeconds != nil {
			current.RetentionSeconds = *body.RetentionSeconds
		}
		if body.MaxMessages != nil {
			current.MaxMessages = *body.MaxMessages
		}
		t, err := s.store.UpdateTopic(id, current.Description, current.Color, current.RetentionSeconds, current.MaxMessages)
		if err != nil {
			s.serverError(w, err)
			return
		}
		s.hub.Broadcast(realtime.Event{Event: model.EventTopicUpdate, Topic: id, TopicObj: t, Time: time.Now().Unix(), AdminOnly: true})
		writeJSON(w, http.StatusOK, t)
	case http.MethodDelete:
		deleted, err := s.store.DeleteTopic(id)
		if err != nil {
			s.serverError(w, err)
			return
		}
		for _, d := range deleted {
			_ = s.attach.Delete(d.AttachmentPath)
			s.hub.Broadcast(realtime.Event{Event: model.EventDelete, ID: d.ID, Topic: d.Topic, Time: time.Now().Unix()})
		}
		s.hub.Broadcast(realtime.Event{Event: model.EventTopicUpdate, Topic: id, Time: time.Now().Unix(), AdminOnly: true})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_messages": len(deleted)})
	}
}

func (s *Server) handleTopicClear(w http.ResponseWriter, _ *http.Request, id string) {
	if !util.IsTopic(id) {
		s.writeError(w, http.StatusBadRequest, 400, "invalid topic")
		return
	}
	deleted, err := s.store.ClearTopic(id)
	if err != nil {
		s.serverError(w, err)
		return
	}
	for _, d := range deleted {
		_ = s.attach.Delete(d.AttachmentPath)
	}
	s.hub.Broadcast(realtime.Event{Event: model.EventClear, Topic: id, Time: time.Now().Unix()})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_messages": len(deleted)})
}

func (s *Server) handleSettingsGet(w http.ResponseWriter, _ *http.Request) {
	settings := s.store.Settings()
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": settings,
		"runtime": map[string]any{
			"base_url":        s.cfg.BaseURL,
			"listen":          s.cfg.Listen,
			"data_dir":        s.cfg.DataDir,
			"apps_root":       s.cfg.AppsRoot,
			"version":         config.Version,
			"local_anonymous": s.cfg.AllowLocalAnonymous,
			"subscribers":     s.hub.SubscriberCount(),
		},
	})
}

func (s *Server) handleSettingsPatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InstanceName            *string `json:"instance_name"`
		DefaultRetentionSeconds *int64  `json:"default_retention_seconds"`
		DefaultMaxMessages      *int64  `json:"default_max_messages"`
	}
	if err := readJSON(r, &body, 64*1024); err != nil {
		s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
		return
	}
	name := ""
	if body.InstanceName != nil {
		name = strings.TrimSpace(*body.InstanceName)
		if name == "" {
			s.writeError(w, http.StatusBadRequest, 400, "instance_name must not be empty")
			return
		}
	}
	retention := int64(-1)
	if body.DefaultRetentionSeconds != nil {
		retention = *body.DefaultRetentionSeconds
		if retention < 0 {
			s.writeError(w, http.StatusBadRequest, 400, "default_retention_seconds must be >= 0")
			return
		}
	}
	max := int64(-1)
	if body.DefaultMaxMessages != nil {
		max = *body.DefaultMaxMessages
		if max < 0 {
			s.writeError(w, http.StatusBadRequest, 400, "default_max_messages must be >= 0")
			return
		}
	}
	if err := s.store.UpdateSettings(name, retention, max); err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.store.Settings())
}

func (s *Server) handleTokenRotate(w http.ResponseWriter) {
	token := util.RandomToken("tk_", 32)
	if err := s.store.SetAdminToken(token); err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

func (s *Server) handleAdminPublish(w http.ResponseWriter, r *http.Request, principal *Principal) {
	var body publishJSON
	if err := readJSON(r, &body, s.cfg.MessageMaxBytes*3+64*1024); err != nil {
		s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
		return
	}
	if !util.IsTopic(body.Topic) {
		s.writeError(w, http.StatusBadRequest, 400, "invalid topic")
		return
	}
	req, err := s.requestFromParams(r, body.Topic, body, nil)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, 400, err.Error())
		return
	}
	s.publish(w, r, principal, req)
}
