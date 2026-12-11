package server

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachments"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/realtime"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/util"
)

func (s *Server) publish(w http.ResponseWriter, r *http.Request, principal *Principal, req *publishRequest) {
	now := time.Now()
	if principal != nil && principal.Source != nil {
		if req.Topic != principal.Source.DefaultTopic {
			s.writeError(w, http.StatusForbidden, 403, "source token may only publish to its default topic")
			return
		}
		req.Source = principal.Source.ID
		req.SourceKind = "source"
	}
	if req.Source == "" {
		if src, err := s.store.SourceForTopic(req.Topic); err == nil {
			req.Source = src.ID
			req.SourceKind = "topic-map"
		}
	} else if src, err := s.store.GetSource(req.Source); err == nil {
		req.Source = src.ID
		if req.SourceKind == "" {
			req.SourceKind = "source"
		}
	}
	if req.SourceKind == "" {
		if strings.Contains(strings.ToLower(r.UserAgent()), "apprise") {
			req.SourceKind = "apprise"
		} else {
			req.SourceKind = "api"
		}
	}
	deliverAt := now
	if req.Delay != "" {
		var err error
		deliverAt, err = parseDelay(req.Delay, now)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, 40004, err.Error())
			return
		}
	}
	if int64(len(req.Message)) > s.cfg.MessageMaxBytes {
		s.writeError(w, http.StatusRequestEntityTooLarge, 41301, "message too large")
		return
	}
	if err := s.store.EnsureTopic(req.Topic); err != nil {
		s.serverError(w, err)
		return
	}
	topic, err := s.store.GetTopic(req.Topic)
	if err != nil {
		s.serverError(w, err)
		return
	}
	expires := s.expiryFor(topic, deliverAt.Unix(), req)
	id := ""
	for i := 0; i < 8; i++ {
		id = util.RandomID(12)
		exists, err := s.store.MessageIDExists(id)
		if err == nil && !exists {
			break
		}
		id = ""
	}
	if id == "" {
		s.serverError(w, errors.New("could not allocate message id"))
		return
	}
	att, localPath, cleanup, err := s.buildAttachment(r, id, req, expires)
	if err != nil {
		if errors.Is(err, attachments.ErrTooLarge) {
			s.writeError(w, http.StatusRequestEntityTooLarge, 41301, "attachment too large")
		} else {
			s.writeError(w, http.StatusBadRequest, 400, err.Error())
		}
		return
	}
	if req.Message == "" {
		if att != nil {
			req.Message = fmt.Sprintf("You received a file: %s", att.Name)
		} else {
			req.Message = "triggered"
		}
	}
	if req.SequenceID == "" {
		req.SequenceID = id
	}
	m := &model.AdminMessage{
		Message: model.Message{
			ID:          id,
			SequenceID:  req.SequenceID,
			Time:        deliverAt.Unix(),
			Expires:     expires,
			Event:       model.EventMessage,
			Topic:       req.Topic,
			Title:       req.Title,
			Message:     req.Message,
			Priority:    req.Priority,
			Tags:        req.Tags,
			Click:       req.Click,
			Icon:        req.Icon,
			Actions:     req.Actions,
			Attachment:  att,
			ContentType: "text/plain",
		},
		Source:     req.Source,
		SourceKind: req.SourceKind,
		CreatedAt:  now.Unix(),
		DeliverAt:  deliverAt.Unix(),
		Pinned:     req.Pin,
	}
	if req.Markdown {
		m.ContentType = "text/markdown"
	}
	m.LocalPath = localPath
	if !req.Cache && localPath != "" {
		cleanup()
		s.writeError(w, http.StatusBadRequest, 400, "ephemeral messages cannot carry attachments")
		return
	}
	if req.Cache {
		if err := s.store.InsertMessage(m); err != nil {
			cleanup()
			s.serverError(w, err)
			return
		}
		if req.Source != "" {
			s.store.TouchSource(req.Source, now.Unix())
		}
	} else {
		m.Seq = 0
		m.Scheduled = false
		m.Ephemeral = true
	}
	if m.Scheduled {
		s.log.Info("message scheduled", "id", m.ID, "topic", m.Topic, "at", m.Time)
	} else {
		s.deliverMessage(m)
	}
	writeJSON(w, http.StatusOK, m.Message)
}

func (s *Server) expiryFor(topic *model.Topic, deliverAt int64, req *publishRequest) int64 {
	if req.Pin {
		return 0
	}
	if strings.TrimSpace(req.Retain) != "" {
		v := strings.ToLower(strings.TrimSpace(req.Retain))
		switch v {
		case "forever", "never", "infinite", "0":
			return 0
		case "default", "inherit":
		default:
			d, err := config.ParseDuration(v)
			if err != nil || d <= 0 {
				return 0
			}
			return deliverAt + int64(d/time.Second)
		}
	}
	ret := topic.RetentionSeconds
	if ret < 0 {
		ret = s.store.DefaultRetentionSeconds()
	}
	if ret <= 0 {
		return 0
	}
	return deliverAt + ret
}

func (s *Server) buildAttachment(r *http.Request, id string, req *publishRequest, expires int64) (*model.Attachment, string, func(), error) {
	cleanup := func() {}
	if req.Attach != "" && !req.BodyIsFile {
		u, err := url.Parse(req.Attach)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, "", cleanup, errors.New("attachment URL is invalid")
		}
		name := req.Filename
		if name == "" {
			name = filepath.Base(u.Path)
		}
		if name == "" || name == "." || name == "/" {
			name = "attachment"
		}
		a := &model.Attachment{
			Name: attachments.SafeName(name),
			Type: mime.TypeByExtension(filepath.Ext(name)),
			URL:  req.Attach,
		}
		if expires > 0 {
			a.Expires = expires
		}
		return a, "", cleanup, nil
	}
	if !req.BodyIsFile && len(req.BodyBytes) == 0 {
		return nil, "", cleanup, nil
	}
	name := req.Filename
	if name == "" {
		name = "attachment"
	}
	path, typ, err := s.attach.Save(id, name, req.BodyBytes)
	if err != nil {
		return nil, "", cleanup, err
	}
	localPath := path
	cleanup = func() {
		if localPath != "" {
			_ = s.attach.Delete(localPath)
		}
	}
	a := &model.Attachment{
		Name: attachments.SafeName(name),
		Type: typ,
		Size: int64(len(req.BodyBytes)),
		URL:  s.absoluteURL(r, "/file/"+id),
	}
	if expires > 0 {
		a.Expires = expires
	}
	return a, path, cleanup, nil
}

func (s *Server) deliverMessage(m *model.AdminMessage) {
	m.Scheduled = false
	s.hub.Broadcast(realtime.Event{Event: model.EventMessage, Message: m, Topic: m.Topic, Time: time.Now().Unix()})
	if m.Seq > 0 {
		_ = s.store.TouchTopic(m.Topic, m.DeliverAt)
	}
	s.dispatcher.Enqueue(m)
}

func (s *Server) RunBackground(ctx context.Context) {
	go s.scheduler(ctx)
	go s.pruner(ctx)
}

func (s *Server) scheduler(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		now := time.Now().Unix()
		due, err := s.store.DueScheduled(now, 50)
		if err != nil {
			s.log.Warn("scheduler query", "error", err)
			continue
		}
		for i := range due {
			ok, err := s.store.MarkDelivered(due[i].ID, now)
			if err != nil || !ok {
				continue
			}
			m := due[i]
			m.Scheduled = false
			m.DeliverAt = m.Time
			s.deliverMessage(&m)
			s.log.Info("scheduled message delivered", "id", m.ID, "topic", m.Topic)
		}
	}
}

func (s *Server) pruner(ctx context.Context) {
	interval := s.cfg.PruneInterval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	s.pruneOnce()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.pruneOnce()
		}
	}
}

func (s *Server) pruneOnce() {
	deleted, err := s.store.PurgeExpired()
	if err != nil {
		s.log.Warn("prune expired", "error", err)
	}
	limited, err := s.store.PruneTopicLimits()
	if err != nil {
		s.log.Warn("prune topic limits", "error", err)
	}
	deleted = append(deleted, limited...)
	for _, d := range deleted {
		_ = s.attach.Delete(d.AttachmentPath)
		s.hub.Broadcast(realtime.Event{Event: model.EventDelete, ID: d.ID, Topic: d.Topic, Time: time.Now().Unix()})
	}
	if len(deleted) > 0 {
		s.log.Info("retention cleanup", "deleted", len(deleted))
	}
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request, principal *Principal) {
	id := strings.TrimPrefix(r.URL.Path, "/file/")
	id = strings.TrimSuffix(id, "/")
	if !util.IsTopic(id) {
		s.writeError(w, http.StatusBadRequest, 400, "invalid file id")
		return
	}
	m, err := s.store.GetMessage(id)
	if err != nil || m.Attachment == nil {
		s.writeError(w, http.StatusNotFound, 404, "file not found")
		return
	}
	if principal != nil && principal.Source != nil && m.Source != principal.Source.ID {
		s.writeError(w, http.StatusForbidden, 403, "forbidden")
		return
	}
	if m.LocalPath == "" {
		if m.Attachment.URL != "" {
			http.Redirect(w, r, m.Attachment.URL, http.StatusFound)
			return
		}
		s.writeError(w, http.StatusNotFound, 404, "file not found")
		return
	}
	f, err := os.Open(m.LocalPath)
	if err != nil {
		s.writeError(w, http.StatusNotFound, 404, "file not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, 500, "file error")
		return
	}
	if m.Attachment.Type != "" {
		w.Header().Set("Content-Type", m.Attachment.Type)
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": m.Attachment.Name}))
	http.ServeContent(w, r, m.Attachment.Name, info.ModTime(), f)
}

func (s *Server) handleTopicsAPI(w http.ResponseWriter, _ *http.Request, principal *Principal) {
	if principal != nil && principal.Source != nil {
		writeJSON(w, http.StatusOK, map[string]any{"topics": []string{principal.Source.DefaultTopic}})
		return
	}
	topics, err := s.store.TopicNames()
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"topics": topics})
}

func (s *Server) handleSearchAPI(w http.ResponseWriter, r *http.Request, principal *Principal) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		s.writeError(w, http.StatusBadRequest, 400, "query parameter 'q' is required")
		return
	}
	limit := parseInt(r.URL.Query().Get("limit"), 50)
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	f := store.ListFilter{View: "all", Query: q, Limit: limit}
	f.Topic = r.URL.Query().Get("topic")
	f.Priority = parseInt(r.URL.Query().Get("priority"), 0)
	f.Since = parseInt64(r.URL.Query().Get("since"))
	f.Until = parseInt64(r.URL.Query().Get("until"))
	if principal != nil && principal.Source != nil {
		f.Topic = principal.Source.DefaultTopic
	}
	res, err := s.store.ListMessages(f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	msgs := make([]model.Message, 0, len(res.Messages))
	for _, m := range res.Messages {
		msgs = append(msgs, m.Message)
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

func (s *Server) handleReadClear(w http.ResponseWriter, r *http.Request, principal *Principal) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != 3 {
		s.writeError(w, http.StatusNotFound, 404, "not found")
		return
	}
	topic, idsPart, action := parts[0], parts[1], parts[2]
	if principal != nil && principal.Source != nil && topic != principal.Source.DefaultTopic {
		s.writeError(w, http.StatusForbidden, 403, "forbidden")
		return
	}
	ids := strings.Split(idsPart, ",")
	for _, id := range ids {
		if action == "delete" {
			m, err := s.store.GetMessage(id)
			if err != nil {
				continue
			}
			if m.Topic != topic {
				continue
			}
			_ = s.attach.Delete(m.LocalPath)
			_, _ = s.store.DeleteMessage(id)
			s.hub.Broadcast(realtime.Event{Event: model.EventDelete, ID: id, Topic: topic, Time: time.Now().Unix()})
			continue
		}
		updated, err := s.store.SetRead(id, true)
		if err != nil {
			continue
		}
		event := model.EventRead
		if action == "clear" {
			event = model.EventClear
		}
		s.hub.Broadcast(realtime.Event{Event: event, ID: id, Topic: topic, Message: updated, Time: time.Now().Unix(), AdminOnly: true})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func parseInt64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func (s *Server) serverError(w http.ResponseWriter, err error) {
	s.log.Error("request failed", "error", err)
	s.writeError(w, http.StatusInternalServerError, 500, "internal server error")
}
