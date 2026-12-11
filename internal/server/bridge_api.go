package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Felix2yu/chuanyan/internal/discovery"
	"github.com/Felix2yu/chuanyan/internal/model"
)

func (s *Server) handleBridgeAPI(w http.ResponseWriter, r *http.Request, p string, principal *Principal) {
	rest := strings.TrimPrefix(p, "/api/v1/bridge")
	rest = strings.TrimPrefix(rest, "/")
	if rest == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	segments := strings.Split(rest, "/")
	switch segments[0] {
	case "overview":
		if !principal.Admin {
			s.writeError(w, http.StatusForbidden, 403, "admin token required")
			return
		}
		s.handleBridgeOverview(w, r)
	case "sources":
		if !principal.Admin {
			s.writeError(w, http.StatusForbidden, 403, "admin token required")
			return
		}
		s.handleBridgeSources(w, r, segments)
	case "routes":
		if !principal.Admin {
			s.writeError(w, http.StatusForbidden, 403, "admin token required")
			return
		}
		s.handleBridgeRoutes(w, r, segments)
	case "deliveries":
		if !principal.Admin {
			s.writeError(w, http.StatusForbidden, 403, "admin token required")
			return
		}
		s.handleBridgeDeliveries(w, r, segments)
	case "discover":
		if !principal.Admin {
			s.writeError(w, http.StatusForbidden, 403, "admin token required")
			return
		}
		s.handleBridgeDiscover(w, r, segments)
	default:
		s.handleBridgeInbound(w, r, segments, principal)
	}
}

func (s *Server) handleBridgeOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.writeError(w, http.StatusMethodNotAllowed, 405, "method not allowed")
		return
	}
	sources, err := s.store.ListSources()
	if err != nil {
		s.serverError(w, err)
		return
	}
	routes, err := s.store.ListRoutes()
	if err != nil {
		s.serverError(w, err)
		return
	}
	deliveries, err := s.store.ListDeliveries(30)
	if err != nil {
		s.serverError(w, err)
		return
	}
	stats, err := s.store.Stats()
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sources":    sources,
		"routes":     routes,
		"deliveries": deliveries,
		"stats":      stats,
		"apps_root":  s.cfg.AppsRoot,
	})
}

func (s *Server) handleBridgeSources(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) == 1 {
		switch r.Method {
		case http.MethodGet:
			sources, err := s.store.ListSources()
			if err != nil {
				s.serverError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"sources": sources})
		case http.MethodPost:
			var body struct {
				ID           string `json:"id"`
				Name         string `json:"name"`
				Description  string `json:"description"`
				DefaultTopic string `json:"default_topic"`
			}
			if err := readJSON(r, &body, 64*1024); err != nil {
				s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
				return
			}
			if strings.TrimSpace(body.Name) == "" {
				s.writeError(w, http.StatusBadRequest, 400, "name is required")
				return
			}
			src, err := s.store.CreateSource(model.Source{
				ID:           body.ID,
				Name:         body.Name,
				Description:  body.Description,
				DefaultTopic: body.DefaultTopic,
				Enabled:      true,
			})
			if err != nil {
				s.writeError(w, http.StatusBadRequest, 400, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, src)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, 405, "method not allowed")
		}
		return
	}
	if len(segments) == 3 && segments[2] == "rotate" && r.Method == http.MethodPost {
		id, _ := url.PathUnescape(segments[1])
		src, err := s.store.UpdateSource(id, "", "", "", nil, true)
		if err != nil {
			s.writeError(w, http.StatusNotFound, 404, "source not found")
			return
		}
		writeJSON(w, http.StatusOK, src)
		return
	}
	if len(segments) != 2 {
		s.writeError(w, http.StatusNotFound, 404, "not found")
		return
	}
	id, _ := url.PathUnescape(segments[1])
	switch r.Method {
	case http.MethodPatch, http.MethodPost:
		var body struct {
			Name         *string `json:"name"`
			Description  *string `json:"description"`
			DefaultTopic *string `json:"default_topic"`
			Enabled      *bool   `json:"enabled"`
			RotateToken  bool    `json:"rotate_token"`
		}
		if err := readJSON(r, &body, 64*1024); err != nil {
			s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
			return
		}
		name, desc, topic := "", "", ""
		if body.Name != nil {
			name = *body.Name
		}
		if body.Description != nil {
			desc = *body.Description
		}
		if body.DefaultTopic != nil {
			topic = *body.DefaultTopic
		}
		src, err := s.store.UpdateSource(id, name, desc, topic, body.Enabled, body.RotateToken)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, 400, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, src)
	case http.MethodDelete:
		if err := s.store.DeleteSource(id); err != nil {
			s.serverError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		s.writeError(w, http.StatusMethodNotAllowed, 405, "method not allowed")
	}
}

func (s *Server) handleBridgeRoutes(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) == 1 {
		switch r.Method {
		case http.MethodGet:
			routes, err := s.store.ListRoutes()
			if err != nil {
				s.serverError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"routes": routes})
		case http.MethodPost:
			var body struct {
				Name        string `json:"name"`
				Enabled     *bool  `json:"enabled"`
				MatchTopic  string `json:"match_topic"`
				MatchSource string `json:"match_source"`
				MinPriority int    `json:"min_priority"`
				TargetType  string `json:"target_type"`
				TargetURL   string `json:"target_url"`
				Secret      string `json:"secret"`
			}
			if err := readJSON(r, &body, 64*1024); err != nil {
				s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
				return
			}
			enabled := true
			if body.Enabled != nil {
				enabled = *body.Enabled
			}
			route, err := s.store.CreateRoute(model.Route{
				Name:        body.Name,
				Enabled:     enabled,
				MatchTopic:  body.MatchTopic,
				MatchSource: body.MatchSource,
				MinPriority: body.MinPriority,
				TargetType:  body.TargetType,
				TargetURL:   body.TargetURL,
				Secret:      body.Secret,
			})
			if err != nil {
				s.writeError(w, http.StatusBadRequest, 400, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, route)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, 405, "method not allowed")
		}
		return
	}
	if len(segments) != 2 {
		s.writeError(w, http.StatusNotFound, 404, "not found")
		return
	}
	id, _ := url.PathUnescape(segments[1])
	cur, err := s.store.GetRoute(id)
	if err != nil {
		s.writeError(w, http.StatusNotFound, 404, "route not found")
		return
	}
	switch r.Method {
	case http.MethodPatch, http.MethodPost:
		var body struct {
			Name        *string `json:"name"`
			Enabled     *bool   `json:"enabled"`
			MatchTopic  *string `json:"match_topic"`
			MatchSource *string `json:"match_source"`
			MinPriority *int    `json:"min_priority"`
			TargetType  *string `json:"target_type"`
			TargetURL   *string `json:"target_url"`
			Secret      *string `json:"secret"`
		}
		if err := readJSON(r, &body, 64*1024); err != nil {
			s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
			return
		}
		if body.Name != nil {
			cur.Name = *body.Name
		}
		if body.Enabled != nil {
			cur.Enabled = *body.Enabled
		}
		if body.MatchTopic != nil {
			cur.MatchTopic = *body.MatchTopic
		}
		if body.MatchSource != nil {
			cur.MatchSource = *body.MatchSource
		}
		if body.MinPriority != nil {
			cur.MinPriority = *body.MinPriority
		}
		if body.TargetType != nil {
			cur.TargetType = *body.TargetType
		}
		if body.TargetURL != nil {
			cur.TargetURL = *body.TargetURL
		}
		if body.Secret != nil {
			cur.Secret = *body.Secret
		}
		updated, err := s.store.UpdateRoute(*cur)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, 400, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		if err := s.store.DeleteRoute(id); err != nil {
			s.serverError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		s.writeError(w, http.StatusMethodNotAllowed, 405, "method not allowed")
	}
}

func (s *Server) handleBridgeDeliveries(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) == 1 && r.Method == http.MethodGet {
		limit := parseInt(r.URL.Query().Get("limit"), 100)
		list, err := s.store.ListDeliveries(limit)
		if err != nil {
			s.serverError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deliveries": list})
		return
	}
	if len(segments) == 3 && segments[2] == "retry" && r.Method == http.MethodPost {
		id := parseInt64(segments[1])
		if err := s.store.RetryDelivery(id); err != nil {
			s.serverError(w, err)
			return
		}
		s.dispatcher.Kick()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	s.writeError(w, http.StatusNotFound, 404, "not found")
}

func (s *Server) handleBridgeDiscover(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) == 2 && segments[1] == "register" && r.Method == http.MethodPost {
		var body struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Path         string `json:"path"`
			DefaultTopic string `json:"default_topic"`
			Description  string `json:"description"`
		}
		if err := readJSON(r, &body, 64*1024); err != nil {
			s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
			return
		}
		if body.Name == "" {
			body.Name = body.ID
		}
		src, err := s.store.CreateSource(model.Source{
			ID:           body.ID,
			Name:         body.Name,
			Description:  firstNonEmpty(body.Description, body.Path),
			DefaultTopic: body.DefaultTopic,
			Enabled:      true,
		})
		if err != nil {
			s.writeError(w, http.StatusBadRequest, 400, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, src)
		return
	}
	if r.Method != http.MethodGet {
		s.writeError(w, http.StatusMethodNotAllowed, 405, "method not allowed")
		return
	}
	if s.cfg.AppsRoot == "" {
		s.writeError(w, http.StatusBadRequest, 400, "CHUANYAN_APPS_ROOT is not configured")
		return
	}
	sources, err := s.store.ListSources()
	if err != nil {
		s.serverError(w, err)
		return
	}
	registered := make(map[string]bool, len(sources))
	for _, src := range sources {
		registered[src.ID] = true
	}
	apps, err := discovery.Scan(s.cfg.AppsRoot, registered)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, 400, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps, "root": s.cfg.AppsRoot})
}

func (s *Server) handleBridgeInbound(w http.ResponseWriter, r *http.Request, segments []string, principal *Principal) {
	sourceID, _ := url.PathUnescape(segments[0])
	if principal == nil {
		s.writeError(w, http.StatusUnauthorized, 401, "unauthorized")
		return
	}
	if principal.Source != nil && principal.Source.ID != sourceID {
		s.writeError(w, http.StatusForbidden, 403, "source token does not match path")
		return
	}
	src, err := s.store.GetSource(sourceID)
	if err != nil {
		s.writeError(w, http.StatusNotFound, 404, "source not found")
		return
	}
	if !src.Enabled {
		s.writeError(w, http.StatusForbidden, 403, "source disabled")
		return
	}
	if len(segments) == 2 && segments[1] == "events" {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, 405, "method not allowed")
			return
		}
		since := strings.TrimSpace(r.URL.Query().Get("since"))
		after := int64(0)
		if since != "" {
			if messageIDRegex.MatchString(since) {
				if seq, err := s.store.ResolveSinceID(since); err == nil {
					after = seq
				}
			} else {
				after = parseInt64(since)
			}
		}
		limit := parseInt(r.URL.Query().Get("limit"), 200)
		msgs, err := s.store.MessagesForTopicSince(src.DefaultTopic, after, limit)
		if err != nil {
			s.serverError(w, err)
			return
		}
		next := after
		if len(msgs) > 0 {
			next = msgs[len(msgs)-1].Seq
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"source":      src.ID,
			"topic":       src.DefaultTopic,
			"messages":    msgs,
			"next_cursor": next,
		})
		return
	}
	if len(segments) != 1 || r.Method != http.MethodPost {
		s.writeError(w, http.StatusNotFound, 404, "not found")
		return
	}
	body, err := ioReadAll(r, s.cfg.MessageMaxBytes*3+64*1024)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, 400, "could not read body")
		return
	}
	var in struct {
		Topic    string          `json:"topic"`
		Title    string          `json:"title"`
		Message  string          `json:"message"`
		Text     string          `json:"text"`
		Body     string          `json:"body"`
		Priority int             `json:"priority"`
		Tags     []string        `json:"tags"`
		Click    string          `json:"click"`
		Icon     string          `json:"icon"`
		Attach   string          `json:"attach"`
		Filename string          `json:"filename"`
		Markdown bool            `json:"markdown"`
		Actions  json.RawMessage `json:"actions"`
		Delay    string          `json:"delay"`
		Retain   string          `json:"retain"`
		Pin      bool            `json:"pin"`
		Cache    *bool           `json:"cache"`
	}
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "json") {
		if err := json.Unmarshal(body, &in); err != nil {
			s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
			return
		}
	} else {
		in.Message = strings.TrimSpace(string(body))
	}
	msg := firstNonEmpty(in.Message, in.Text, in.Body)
	topic := firstNonEmpty(in.Topic, src.DefaultTopic)
	if principal.Source != nil && topic != src.DefaultTopic {
		s.writeError(w, http.StatusForbidden, 403, "source token may only publish to its default topic")
		return
	}
	priority := in.Priority
	if priority == 0 {
		priority = 3
	}
	if priority < 1 || priority > 5 {
		s.writeError(w, http.StatusBadRequest, 400, "invalid priority")
		return
	}
	actions, err := parseActions(r, in.Actions)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, 400, "invalid actions")
		return
	}
	cache := true
	if in.Cache != nil {
		cache = *in.Cache
	}
	req := &publishRequest{
		Topic:      topic,
		Title:      in.Title,
		Message:    msg,
		Priority:   priority,
		Tags:       model.NormalizeTags(in.Tags),
		Click:      in.Click,
		Icon:       in.Icon,
		Attach:     in.Attach,
		Filename:   in.Filename,
		Markdown:   in.Markdown,
		Actions:    actions,
		Delay:      in.Delay,
		Cache:      cache,
		Retain:     in.Retain,
		Pin:        in.Pin,
		Source:     src.ID,
		SourceKind: "source",
	}
	s.publish(w, r, principal, req)
}

func ioReadAll(r *http.Request, limit int64) ([]byte, error) {
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("body too large")
	}
	return data, nil
}
