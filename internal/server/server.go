package server

import (
	"bufio"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachments"
	"github.com/Felix2yu/chuanyan/internal/bridge"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/realtime"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/util"
)

type Principal struct {
	Admin  bool
	Source *model.Source
	Via    string
}

type Server struct {
	cfg        config.Config
	store      *store.Store
	hub        *realtime.Hub
	attach     *attachments.Store
	dispatcher *bridge.Dispatcher
	log        *slog.Logger
	web        fs.FS
	started    time.Time
}

func New(cfg config.Config, st *store.Store, hub *realtime.Hub, attach *attachments.Store, disp *bridge.Dispatcher, web fs.FS, log *slog.Logger) *Server {
	return &Server{
		cfg:        cfg,
		store:      st,
		hub:        hub,
		attach:     attach,
		dispatcher: disp,
		log:        log,
		web:        web,
		started:    time.Now(),
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	defer func() {
		if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") {
			s.log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "bytes", sw.bytes, "duration", time.Since(start).String())
		}
	}()
	s.setCORS(sw)
	if r.Method == http.MethodOptions {
		sw.WriteHeader(http.StatusNoContent)
		return
	}
	p := path.Clean(r.URL.Path)
	if p == "." {
		p = "/"
	}
	if strings.Contains(p, "..") {
		s.writeError(sw, http.StatusBadRequest, 400, "invalid path")
		return
	}
	if p == "/v1/health" || p == "/health" {
		s.handleHealth(sw, r)
		return
	}
	if p == "/v1/version" {
		writeJSON(sw, http.StatusOK, map[string]any{"version": config.Version, "commit": "dev", "date": ""})
		return
	}
	if p == "/api/v1/auth/status" {
		s.handleAuthStatus(sw, r)
		return
	}
	if p == "/api/v1/auth/login" && r.Method == http.MethodPost {
		s.handleAuthLogin(sw, r)
		return
	}
	if s.isWebAsset(p) {
		s.serveWebAsset(sw, r, p)
		return
	}
	if r.Method == http.MethodGet && p == "/" {
		s.serveIndex(sw, r)
		return
	}
	principal, err := s.authenticate(r)
	if err != nil {
		sw.Header().Set("WWW-Authenticate", `Bearer realm="chuanyan"`)
		s.writeError(sw, http.StatusUnauthorized, 401, "unauthorized")
		return
	}
	if strings.HasPrefix(p, "/api/v1/") {
		s.handleAdmin(sw, r, p, principal)
		return
	}
	if p == "/v1/topics" {
		s.handleTopicsAPI(sw, r, principal)
		return
	}
	if p == "/v1/search" {
		s.handleSearchAPI(sw, r, principal)
		return
	}
	if strings.HasPrefix(p, "/file/") {
		s.handleFile(sw, r, principal)
		return
	}
	if (r.Method == http.MethodPost || r.Method == http.MethodPut) && p == "/" {
		s.handlePublishRoot(sw, r, principal)
		return
	}
	if (r.Method == http.MethodPost || r.Method == http.MethodPut) && isTopicPath(p) {
		s.handlePublishTopic(sw, r, principal)
		return
	}
	if r.Method == http.MethodGet && isPublishPath(p) {
		s.handlePublishTopic(sw, r, principal)
		return
	}
	if r.Method == http.MethodGet && isSubscriptionPath(p) {
		s.handleSubscribe(sw, r, principal)
		return
	}
	if r.Method == http.MethodGet && isReadClearPath(p) {
		s.handleReadClear(sw, r, principal)
		return
	}
	if r.Method == http.MethodGet && r.Header.Get("Upgrade") != "" && strings.HasSuffix(p, "/ws") {
		s.handleWebSocket(sw, r, principal)
		return
	}
	if r.Method == http.MethodGet {
		// The SPA is publicly served; its APIs still require auth.
		s.serveIndex(sw, r)
		return
	}
	s.writeError(sw, http.StatusNotFound, 404, "not found")
}

func (s *Server) setCORS(w http.ResponseWriter) {
	origin := s.cfg.CORSOrigin
	if origin == "" {
		origin = "*"
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, POST, PATCH, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "*")
	w.Header().Set("Access-Control-Max-Age", "86400")
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"healthy": true,
		"name":    "chuanyan",
		"version": config.Version,
	})
}

func (s *Server) authenticate(r *http.Request) (*Principal, error) {
	token := ""
	via := ""
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			token = strings.TrimSpace(auth[7:])
			via = "bearer"
		} else if strings.HasPrefix(strings.ToLower(auth), "basic ") {
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(auth[6:]))
			if err == nil {
				user, pass, _ := strings.Cut(string(raw), ":")
				token = pass
				if token == "" || strings.EqualFold(token, "none") {
					token = user
				}
				via = "basic"
			}
		}
	}
	if token == "" {
		token = strings.TrimSpace(r.Header.Get("X-Chuanyan-Token"))
		if token != "" {
			via = "header"
		}
	}
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("token"))
		if token != "" {
			via = "query"
		}
	}
	if token != "" {
		if secureEqual(token, s.store.AdminToken()) {
			return &Principal{Admin: true, Via: via}, nil
		}
		if src, err := s.store.GetSourceByToken(token); err == nil {
			return &Principal{Source: src, Via: via}, nil
		}
		return nil, errors.New("invalid token")
	}
	if s.cfg.AllowLocalAnonymous && isLoopback(r.RemoteAddr) {
		return &Principal{Admin: true, Via: "local"}, nil
	}
	return nil, errors.New("authentication required")
}

func secureEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func isLoopback(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func (s *Server) isWebAsset(p string) bool {
	if p == "/favicon.svg" || p == "/favicon.ico" || p == "/manifest.webmanifest" {
		return true
	}
	return strings.HasPrefix(p, "/assets/")
}

func (s *Server) serveWebAsset(w http.ResponseWriter, r *http.Request, p string) {
	if s.web == nil {
		s.writeError(w, http.StatusNotFound, 404, "web assets not built")
		return
	}
	name := strings.TrimPrefix(p, "/")
	if name == "manifest.webmanifest" {
		writeJSON(w, http.StatusOK, map[string]any{
			"name": "传言", "short_name": "传言", "start_url": "/", "display": "standalone",
			"background_color": "#f7f5f0", "theme_color": "#e4572e",
		})
		return
	}
	if _, err := fs.Stat(s.web, name); err != nil {
		s.writeError(w, http.StatusNotFound, 404, "asset not found")
		return
	}
	http.FileServer(http.FS(s.web)).ServeHTTP(w, r)
}

func (s *Server) serveIndex(w http.ResponseWriter, _ *http.Request) {
	if s.web == nil {
		s.writeError(w, http.StatusServiceUnavailable, 503, "frontend not built; run make web")
		return
	}
	data, err := fs.ReadFile(s.web, "index.html")
	if err != nil {
		s.writeError(w, http.StatusServiceUnavailable, 503, "frontend not built; run make web")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func isTopicPath(p string) bool {
	return strings.Count(p, "/") == 1 && util.IsTopic(strings.TrimPrefix(p, "/"))
}

func isPublishPath(p string) bool {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if len(parts) != 2 || !util.IsTopic(parts[0]) {
		return false
	}
	return parts[1] == "publish" || parts[1] == "send" || parts[1] == "trigger"
}

func isSubscriptionPath(p string) bool {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if len(parts) != 2 {
		return false
	}
	switch parts[1] {
	case "json", "sse", "raw", "ws":
	default:
		return false
	}
	for _, t := range strings.Split(parts[0], ",") {
		if !util.IsTopic(t) {
			return false
		}
	}
	return true
}

func isReadClearPath(p string) bool {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if len(parts) != 3 || !util.IsTopic(parts[0]) {
		return false
	}
	if parts[2] != "read" && parts[2] != "clear" && parts[2] != "delete" {
		return false
	}
	for _, id := range strings.Split(parts[1], ",") {
		if id == "" {
			return false
		}
	}
	return true
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	settings := s.store.Settings()
	writeJSON(w, http.StatusOK, map[string]any{
		"name":                 settings.InstanceName,
		"version":              config.Version,
		"local_anonymous":      s.cfg.AllowLocalAnonymous && isLoopback(r.RemoteAddr),
		"requires_token":       !(s.cfg.AllowLocalAnonymous && isLoopback(r.RemoteAddr)),
		"base_url":             s.publicBaseURL(r),
		"apps_root_configured": s.cfg.AppsRoot != "",
		"started_at":           s.started.Unix(),
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &body, 4096); err != nil {
		s.writeError(w, http.StatusBadRequest, 400, "invalid JSON")
		return
	}
	token := strings.TrimSpace(body.Token)
	if secureEqual(token, s.store.AdminToken()) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "role": "admin"})
		return
	}
	if src, err := s.store.GetSourceByToken(token); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "role": "source", "source": src.ID})
		return
	}
	s.writeError(w, http.StatusUnauthorized, 401, "invalid token")
}

func (s *Server) publicBaseURL(r *http.Request) string {
	if s.cfg.BaseURL != "" {
		return s.cfg.BaseURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if xf := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); xf == "http" || xf == "https" {
		scheme = xf
	}
	host := r.Host
	if host == "" {
		host = "127.0.0.1"
	}
	return scheme + "://" + host
}

func (s *Server) absoluteURL(r *http.Request, p string) string {
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		return p
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return s.publicBaseURL(r) + p
}

func (s *Server) writeError(w http.ResponseWriter, status, code int, message string) {
	writeJSON(w, status, map[string]any{"code": code, "http": status, "error": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func readJSON(r *http.Request, v any, limit int64) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	return dec.Decode(v)
}

func parseInt(s string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return fallback
	}
	return n
}

func parseBool(s string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on", "y":
		return true
	case "0", "false", "no", "off", "n":
		return false
	default:
		return fallback
	}
}

func priorityName(p int) string {
	switch p {
	case 1:
		return "min"
	case 2:
		return "low"
	case 4:
		return "high"
	case 5:
		return "urgent"
	default:
		return "default"
	}
}

func parsePriority(s string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "3", "default":
		return 3, nil
	case "1", "min":
		return 1, nil
	case "2", "low":
		return 2, nil
	case "4", "high":
		return 4, nil
	case "5", "max", "urgent":
		return 5, nil
	}
	return 0, fmt.Errorf("invalid priority %q", s)
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijacking not supported")
	}
	return h.Hijack()
}
