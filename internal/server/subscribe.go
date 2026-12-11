package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/realtime"
	"github.com/Felix2yu/chuanyan/internal/util"
	"github.com/gorilla/websocket"
)

var messageIDRegex = regexp.MustCompile(`^[A-Za-z0-9]{12}$`)

type sinceMarker struct {
	mode string // none, all, latest, seq, time
	seq  int64
	at   int64
}

type subscribeFilter struct {
	id         string
	message    string
	title      string
	tags       []string
	priorities map[int]bool
}

func (s *Server) handleSubscribe(w http.ResponseWriter, r *http.Request, principal *Principal) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != 2 {
		s.writeError(w, http.StatusNotFound, 404, "not found")
		return
	}
	topics := strings.Split(parts[0], ",")
	format := parts[1]
	if principal != nil && principal.Source != nil {
		if len(topics) != 1 || topics[0] != principal.Source.DefaultTopic {
			s.writeError(w, http.StatusForbidden, 403, "forbidden")
			return
		}
	}
	if format == "ws" {
		s.handleWebSocket(w, r, principal)
		return
	}
	poll := readBoolParam(r, false, "poll", "po", "x-poll")
	scheduled := readBoolParam(r, false, "scheduled", "sched", "x-scheduled")
	since, err := s.parseSince(r, poll)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, 400, err.Error())
		return
	}
	filter, err := parseSubscribeFilter(r)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, 400, err.Error())
		return
	}
	if poll {
		msgs, truncated, err := s.replayMessages(topics, since, scheduled)
		if err != nil {
			s.serverError(w, err)
			return
		}
		if truncated {
			w.Header().Set("X-Messages-Truncated", "1")
		}
		writeReplay(w, format, topics, msgs, filter, false)
		return
	}
	if format == "raw" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else if format == "sse" {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Incremental", "?1")
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, 500, "streaming unsupported")
		return
	}
	sub := s.hub.Subscribe(topics, false)
	defer sub.Close()
	seen := make(map[string]bool)
	sendMessage := func(m *model.AdminMessage) bool {
		if m == nil || seen[m.ID] || !filter.Pass(&m.Message) {
			return true
		}
		seen[m.ID] = true
		if err := writeStreamEvent(w, format, model.EventMessage, &m.Message); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	msgs, truncated, err := s.replayMessages(topics, since, scheduled)
	if err != nil {
		return
	}
	if truncated {
		w.Header().Set("X-Messages-Truncated", "1")
	}
	openTopic := strings.Join(topics, ",")
	open := model.Message{ID: util.RandomID(12), Time: time.Now().Unix(), Event: model.EventOpen, Topic: openTopic}
	if err := writeStreamEvent(w, format, model.EventOpen, &open); err != nil {
		return
	}
	flusher.Flush()
	for i := range msgs {
		if !sendMessage(&msgs[i]) {
			return
		}
	}
	ticker := time.NewTicker(s.cfg.Keepalive)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			keep := model.Message{ID: util.RandomID(12), Time: time.Now().Unix(), Event: model.EventKeepalive, Topic: openTopic}
			if err := writeStreamEvent(w, format, model.EventKeepalive, &keep); err != nil {
				return
			}
			flusher.Flush()
		case ev := <-sub.C:
			switch ev.Event {
			case model.EventMessage:
				if !sendMessage(ev.Message) {
					return
				}
			case model.EventDelete, model.EventClear:
				action := model.Message{ID: ev.ID, SequenceID: ev.ID, Time: ev.Time, Event: ev.Event, Topic: ev.Topic}
				if !filter.Pass(&action) {
					continue
				}
				if err := writeStreamEvent(w, format, ev.Event, &action); err != nil {
					return
				}
			default:
				continue
			}
			flusher.Flush()
		}
	}
}

func (s *Server) parseSince(r *http.Request, poll bool) (sinceMarker, error) {
	v := strings.TrimSpace(readParam(r, "x-since", "since", "si"))
	if v == "" {
		if poll {
			return sinceMarker{mode: "all"}, nil
		}
		return sinceMarker{mode: "none"}, nil
	}
	switch strings.ToLower(v) {
	case "all":
		return sinceMarker{mode: "all"}, nil
	case "none":
		return sinceMarker{mode: "none"}, nil
	case "latest":
		return sinceMarker{mode: "latest"}, nil
	}
	if messageIDRegex.MatchString(v) {
		seq, err := s.store.ResolveSinceID(v)
		if err != nil {
			return sinceMarker{}, fmt.Errorf("message not found")
		}
		return sinceMarker{mode: "seq", seq: seq}, nil
	}
	if n, err := parseInt64Safe(v); err == nil {
		return sinceMarker{mode: "time", at: n}, nil
	}
	if d, err := config.ParseDuration(v); err == nil && d > 0 {
		return sinceMarker{mode: "time", at: time.Now().Add(-d).Unix()}, nil
	}
	return sinceMarker{}, fmt.Errorf("invalid since parameter")
}

func parseInt64Safe(v string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(v), 10, 64)
}

func parseSubscribeFilter(r *http.Request) (subscribeFilter, error) {
	f := subscribeFilter{
		id:         readParam(r, "x-id", "id"),
		message:    readParam(r, "x-message", "message", "m"),
		title:      readParam(r, "x-title", "title", "ti", "t"),
		tags:       readCommaParam(r, "x-tags", "tags", "tag", "ta"),
		priorities: map[int]bool{},
	}
	for _, p := range readCommaParam(r, "x-priority", "priority", "prio", "p") {
		n, err := parsePriority(p)
		if err != nil {
			return f, err
		}
		f.priorities[n] = true
	}
	return f, nil
}

func (f subscribeFilter) Pass(m *model.Message) bool {
	if m == nil {
		return false
	}
	if f.id != "" && m.ID != f.id {
		return false
	}
	if f.message != "" && !strings.EqualFold(m.Message, f.message) {
		return false
	}
	if f.title != "" && !strings.EqualFold(m.Title, f.title) {
		return false
	}
	// ntfy's tags filter is a logical AND: every requested tag must be present.
	for _, want := range f.tags {
		found := false
		for _, got := range m.Tags {
			if strings.EqualFold(want, got) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if len(f.priorities) > 0 && !f.priorities[m.Priority] {
		return false
	}
	return true
}

func (s *Server) replayMessages(topics []string, since sinceMarker, scheduled bool) ([]model.AdminMessage, bool, error) {
	switch since.mode {
	case "none":
		return nil, false, nil
	case "latest":
		msgs, err := s.store.LatestMessages(topics, scheduled, 1000)
		return msgs, false, err
	case "all":
		return s.store.StreamMessages(topics, 0, 0, scheduled, 500)
	case "seq":
		return s.store.StreamMessages(topics, since.seq, 0, scheduled, 500)
	case "time":
		return s.store.StreamMessages(topics, 0, since.at, scheduled, 500)
	default:
		return nil, false, nil
	}
}

func writeReplay(w http.ResponseWriter, format string, topics []string, msgs []model.AdminMessage, filter subscribeFilter, open bool) {
	if format == "raw" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else if format == "sse" {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	}
	if open {
		_ = writeStreamEvent(w, format, model.EventOpen, &model.Message{
			ID: util.RandomID(12), Time: time.Now().Unix(), Event: model.EventOpen, Topic: strings.Join(topics, ","),
		})
	}
	for i := range msgs {
		if !filter.Pass(&msgs[i].Message) {
			continue
		}
		_ = writeStreamEvent(w, format, model.EventMessage, &msgs[i].Message)
	}
}

func writeStreamEvent(w http.ResponseWriter, format, event string, m *model.Message) error {
	if format == "raw" {
		if event == model.EventMessage {
			_, err := fmt.Fprintln(w, strings.ReplaceAll(m.Message, "\n", " "))
			return err
		}
		_, err := fmt.Fprintln(w)
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if format == "sse" {
		if event == model.EventMessage || event == model.EventDelete || event == model.EventClear {
			_, err = fmt.Fprintf(w, "data: %s\n\n", b)
		} else {
			_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		}
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", b)
	return err
}

func (s *Server) handleAdminStream(w http.ResponseWriter, r *http.Request, principal *Principal) {
	if principal == nil || !principal.Admin {
		s.writeError(w, http.StatusForbidden, 403, "admin token required")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, 500, "streaming unsupported")
		return
	}
	sub := s.hub.Subscribe(nil, true)
	defer sub.Close()
	writeSSEJSON(w, realtime.Event{Event: model.EventHello, Time: time.Now().Unix()})
	flusher.Flush()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case ev := <-sub.C:
			writeSSEJSON(w, ev)
			flusher.Flush()
		}
	}
}

func writeSSEJSON(w http.ResponseWriter, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
}

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request, principal *Principal) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != 2 || parts[1] != "ws" {
		s.writeError(w, http.StatusNotFound, 404, "not found")
		return
	}
	topics := strings.Split(parts[0], ",")
	if principal != nil && principal.Source != nil && (len(topics) != 1 || topics[0] != principal.Source.DefaultTopic) {
		s.writeError(w, http.StatusForbidden, 403, "forbidden")
		return
	}
	upgrader := websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		CheckOrigin:     func(_ *http.Request) bool { return true },
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	poll := false
	scheduled := readBoolParam(r, false, "scheduled", "sched", "x-scheduled")
	since, err := s.parseSince(r, poll)
	if err != nil {
		_ = conn.WriteJSON(map[string]any{"event": "error", "error": err.Error()})
		return
	}
	filter, err := parseSubscribeFilter(r)
	if err != nil {
		_ = conn.WriteJSON(map[string]any{"event": "error", "error": err.Error()})
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				cancel()
				return
			}
		}
	}()
	sub := s.hub.Subscribe(topics, false)
	defer sub.Close()
	open := model.Message{ID: util.RandomID(12), Time: time.Now().Unix(), Event: model.EventOpen, Topic: strings.Join(topics, ",")}
	_ = conn.WriteJSON(open)
	msgs, _, err := s.replayMessages(topics, since, scheduled)
	if err == nil {
		for i := range msgs {
			if filter.Pass(&msgs[i].Message) {
				_ = conn.WriteJSON(msgs[i].Message)
			}
		}
	}
	ticker := time.NewTicker(s.cfg.Keepalive)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = conn.WriteJSON(model.Message{ID: util.RandomID(12), Time: time.Now().Unix(), Event: model.EventKeepalive, Topic: strings.Join(topics, ",")})
		case ev := <-sub.C:
			if ev.Message != nil && filter.Pass(&ev.Message.Message) {
				_ = conn.WriteJSON(ev.Message.Message)
			}
		}
	}
}
