// Package server 组装 HTTP 路由：认证、管理 API、健康检查与前端静态资源。
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/bridge"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/ingress"
	"github.com/Felix2yu/chuanyan/internal/mcp"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/secret"
	"github.com/Felix2yu/chuanyan/internal/static"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/stream"
)

// RuleBridge 是管理端规则测试与人工重试需要的执行器能力。
type RuleBridge interface {
	RetryNow(ctx context.Context, deliveryID int64) error
	TestTarget(ctx context.Context, rule store.Rule) bridge.TestResult
}

// Server 持有 HTTP 层依赖。
type Server struct {
	cfg            config.Config
	store          *store.Store
	auth           *auth.Service
	message        *message.Service
	attachments    *attachment.Store
	hub            *stream.Hub
	cipher         *secret.Cipher
	bridge         RuleBridge
	httpClient     *http.Client
	mcp            *mcp.HTTPHandler
	logger         *slog.Logger
	limiter        *loginLimiter
	ingressLimiter *rateLimiter
	hubProgress    *hubProgress
	hubConnSeq     int64
}

// Option 定制 HTTP 层可选依赖。
type Option func(*Server)

// WithCipher 注入敏感字段加解密能力。
func WithCipher(cipher *secret.Cipher) Option {
	return func(s *Server) {
		if cipher != nil {
			s.cipher = cipher
		}
	}
}

// WithRuleBridge 注入规则执行器，用于测试目标与人工重试。
func WithRuleBridge(ruleBridge RuleBridge) Option {
	return func(s *Server) {
		if ruleBridge != nil {
			s.bridge = ruleBridge
		}
	}
}

// New 创建 HTTP 处理器。
func New(cfg config.Config, st *store.Store, authService *auth.Service, messageService *message.Service, attachments *attachment.Store, hub *stream.Hub, logger *slog.Logger, options ...Option) *Server {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	server := &Server{
		cfg:            cfg,
		store:          st,
		auth:           authService,
		message:        messageService,
		attachments:    attachments,
		hub:            hub,
		logger:         logger,
		limiter:        newLoginLimiter(5, 5*time.Minute),
		ingressLimiter: newRateLimiter(cfg.IngressRate, cfg.IngressBurst),
		hubProgress:    newHubProgress(),
		mcp: mcp.NewHTTPHandler(
			mcp.New(st, messageService, cfg.RetentionSeconds,
				mcp.WithLogger(logger), mcp.WithMaxMessageBytes(cfg.MaxMessageBytes)),
			authService, logger,
		),
		httpClient: &http.Client{
			Timeout: cfg.HTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	for _, option := range options {
		option(server)
	}
	return server
}

// Handler 返回带安全响应头与跨站写保护的完整路由。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/v1/auth/rotate-admin", s.authed("", true, s.handleRotateAdmin))
	mux.HandleFunc("GET /api/v1/auth/me", s.authed("", false, s.handleMe))
	mux.HandleFunc("GET /api/v1/tokens", s.authed("", true, s.handleListTokens))
	mux.HandleFunc("POST /api/v1/tokens", s.authed("", true, s.handleCreateToken))
	mux.HandleFunc("DELETE /api/v1/tokens/{id}", s.authed("", true, s.handleRevokeToken))
	mux.HandleFunc("GET /api/v1/events", s.authed("", true, s.handleEvents))
	mux.HandleFunc("GET /api/v1/overview", s.authed("", true, s.handleOverview))
	mux.HandleFunc("GET /api/v1/topics", s.authed("", true, s.handleListTopics))
	mux.HandleFunc("GET /api/v1/discovery", s.authed("", true, s.handleDiscovery))
	mux.HandleFunc("GET /api/v1/topics/{name}", s.authed("", true, s.handleGetTopic))
	mux.HandleFunc("POST /api/v1/topics", s.authed("", true, s.handleCreateTopic))
	mux.HandleFunc("DELETE /api/v1/topics/{name}", s.authed("", true, s.handleDeleteTopicAdmin))
	mux.HandleFunc("PATCH /api/v1/topics/{name}", s.authed("", true, s.handleUpdateTopic))
	mux.HandleFunc("POST /api/v1/topics/{name}/clear", s.authed("", true, s.handleClearTopic))
	mux.HandleFunc("GET /api/v1/messages", s.authed("", true, s.handleListMessages))
	mux.HandleFunc("GET /api/v1/messages/{id}", s.authed("", true, s.handleGetMessage))
	// 已读是消费侧动作：持 subscribe 且主题在令牌范围内即可，不必是管理员。
	// 钉住/归档/删除仍要管理员（见各 handler 内的校验）。
	mux.HandleFunc("PUT /api/v1/messages/{id}/read", s.authed("", false, s.handleSetMessageRead))
	mux.HandleFunc("POST /api/v1/messages/{id}/pin", s.authed("", true, s.handleSetMessagePinned))
	mux.HandleFunc("PUT /api/v1/messages/{id}/archive", s.authed("", true, s.handleSetMessageArchived))
	mux.HandleFunc("POST /api/v1/messages/batch", s.authed("", false, s.handleBatchMessages))
	mux.HandleFunc("GET /api/v1/messages/export", s.authed("", true, s.handleExportMessages))
	// 中枢面：应用令牌按 publish/subscribe 与主题模式访问。
	mux.HandleFunc("GET /api/v1/hub/topics", s.handleHubTopics)
	mux.HandleFunc("GET /api/v1/hub/messages", s.handleHubSearch)
	mux.HandleFunc("POST /api/v1/hub/topics/{topic}/messages", s.handleHubPublish)
	mux.HandleFunc("GET /api/v1/hub/topics/{topic}/messages", s.handleHubMessages)
	mux.HandleFunc("DELETE /api/v1/hub/topics/{topic}/messages/{id}", s.handleHubDeleteMessage)
	mux.HandleFunc("GET /api/v1/hub/topics/{topic}/state", s.handleHubStates)
	mux.HandleFunc("GET /api/v1/hub/topics/{topic}/state/{key}", s.handleHubState)
	mux.HandleFunc("GET /api/v1/hub/topics/{topic}/events", s.handleHubEvents)
	mux.HandleFunc("GET /api/v1/hub/topics/{topic}/wait", s.handleHubTopicWait)
	mux.HandleFunc("GET /api/v1/hub/events", s.handleHubStream)
	mux.HandleFunc("GET /api/v1/hub/stats", s.authed("", true, s.handleHubStats))
	mux.HandleFunc("GET /api/v1/hub/apps", s.authed("", true, s.handleHubApps))
	mux.HandleFunc("DELETE /api/v1/messages/{id}", s.authed("", true, s.handleDeleteMessageAdmin))
	mux.HandleFunc("POST /api/v1/messages/read-all", s.authed("", true, s.handleReadAll))
	mux.HandleFunc("GET /api/v1/settings", s.authed("", true, s.handleGetSettings))
	mux.HandleFunc("PUT /api/v1/settings", s.authed("", true, s.handleUpdateSettings))
	mux.HandleFunc("GET /api/v1/maintenance", s.authed("", true, s.handleMaintenance))
	mux.HandleFunc("POST /api/v1/actions/execute", s.authed("", true, s.handleExecuteAction))
	mux.HandleFunc("GET /api/v1/rules", s.authed("", true, s.handleListRules))
	mux.HandleFunc("POST /api/v1/rules", s.authed("", true, s.handleCreateRule))
	mux.HandleFunc("GET /api/v1/rules/{id}", s.authed("", true, s.handleGetRule))
	mux.HandleFunc("PUT /api/v1/rules/{id}", s.authed("", true, s.handleUpdateRule))
	mux.HandleFunc("DELETE /api/v1/rules/{id}", s.authed("", true, s.handleDeleteRule))
	mux.HandleFunc("POST /api/v1/rules/{id}/test-match", s.authed("", true, s.handleTestRuleMatch))
	mux.HandleFunc("POST /api/v1/rules/{id}/test-target", s.authed("", true, s.handleTestRuleTarget))
	mux.HandleFunc("GET /api/v1/deliveries", s.authed("", true, s.handleListDeliveries))
	mux.HandleFunc("POST /api/v1/deliveries/{id}/retry", s.authed("", true, s.handleRetryDelivery))
	ingressHandler := ingress.New(s.message, s.auth, s.store, s.attachments,
		s.cfg.MaxMessageBytes, s.cfg.MaxAttachmentBytes, s.cfg.MaxTotalAttachmentBytes, s.cfg.BaseURL, s.logger)
	ingressHandler.Register(mux)
	files := ingressHandler.FileHandler()
	mux.Handle("/", static.Handler())
	// 健康检查、MCP 与附件下载在 mux 之外处理：它们与投递路由的路径模式重叠。
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/healthz":
			s.handleHealth(w, r)
		case r.URL.Path == "/mcp":
			// MCP 单端点：方法、鉴权与跨站校验都由 mcp.HTTPHandler 负责。
			s.mcp.ServeHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, "/file/"):
			files.ServeHTTP(w, r)
		case isAPIPath(r.URL.Path):
			// 未匹配的管理 API 返回统一 JSON 错误，避免被 SPA 静态回退成 HTML。
			if _, pattern := mux.Handler(r); pattern == "/" {
				writeError(w, http.StatusNotFound, "not_found", "接口不存在")
				return
			}
			mux.ServeHTTP(w, r)
		default:
			if isUnsupportedNtfyRequest(r) {
				s.handleUnsupportedNtfy(w, r)
				return
			}
			mux.ServeHTTP(w, r)
		}
	})
	return securityHeaders(withRequestID(s.withAccessLog(csrfProtect(s.withIngressLimit(handler)))))
}

// unsupportedNtfyActions 是 ntfy 的订阅/状态端点；本版不实现，显式拒绝。
var unsupportedNtfyActions = map[string]bool{
	"json": true, "sse": true, "ws": true, "raw": true,
	"publish": true, "send": true, "trigger": true, "auth": true,
}

// isUnsupportedNtfyRequest 识别会落到 SPA 回退的 ntfy 请求，避免它们得到 200 HTML。
func isUnsupportedNtfyRequest(r *http.Request) bool {
	trimmed := strings.Trim(r.URL.Path, "/")
	if r.Method == http.MethodPut {
		// SPA 只用 GET；单段路径的 PUT 只可能是 ntfy 发布。
		return trimmed != "" && !strings.Contains(trimmed, "/")
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		return false
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 || parts[0] == "" {
		return false
	}
	return unsupportedNtfyActions[parts[1]]
}

func (s *Server) handleUnsupportedNtfy(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotImplemented, "not_supported", "该 ntfy 端点不受支持；投递请使用 POST / 或 POST /<topic>")
}

// isAPIPath 判断请求是否指向管理 API 命名空间。
func isAPIPath(path string) bool {
	return path == "/api/v1" || strings.HasPrefix(path, "/api/v1/")
}

type authedHandler func(http.ResponseWriter, *http.Request, *auth.Identity)

// authed 解析令牌或会话，并按需校验管理员身份与权限。
func (s *Server) authed(permission string, adminOnly bool, next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, err := s.auth.AuthenticateRequest(r.Context(), r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "需要有效的令牌或登录会话")
			return
		}
		if adminOnly && !identity.IsAdmin {
			writeError(w, http.StatusForbidden, "forbidden", "需要管理员权限")
			return
		}
		if permission != "" && !identity.Can(permission) {
			writeError(w, http.StatusForbidden, "forbidden", "缺少所需权限")
			return
		}
		next(w, r, identity)
	}
}

// handleRotateAdmin 生成新的管理员令牌；令牌只出现在本次响应中。
func (s *Server) handleRotateAdmin(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	token, err := s.auth.RotateAdmin(r.Context())
	if err != nil {
		s.logger.Error("轮换管理员令牌失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "轮换管理员令牌失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.logger.Warn("管理员令牌已轮换：旧令牌与全部会话立即失效")
	writeData(w, http.StatusOK, map[string]any{"token": token})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	key := clientIP(r)
	if !s.limiter.allow(key) {
		writeError(w, http.StatusTooManyRequests, "too_many_requests", "登录尝试过于频繁，请稍后再试")
		return
	}
	var request struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体必须是包含 token 的 JSON")
		return
	}
	cookie, identity, err := s.auth.Login(r.Context(), r, request.Token)
	if err != nil {
		s.limiter.fail(key)
		if errors.Is(err, auth.ErrForbidden) {
			writeError(w, http.StatusForbidden, "forbidden", "该令牌不能用于 Web 登录")
			return
		}
		writeError(w, http.StatusUnauthorized, "unauthorized", "管理员令牌无效")
		return
	}
	s.limiter.reset(key)
	http.SetCookie(w, cookie)
	writeData(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"name":          identity.Name,
		"is_admin":      identity.IsAdmin,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, s.auth.Logout(r.Context(), r))
	writeData(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, identity *auth.Identity) {
	writeData(w, http.StatusOK, map[string]any{
		"authenticated":  true,
		"name":           identity.Name,
		"is_admin":       identity.IsAdmin,
		"permissions":    identity.Permissions,
		"topic_patterns": identity.TopicPatterns,
	})
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	tokens, err := s.auth.ListTokens(r.Context())
	if err != nil {
		s.logger.Error("查询令牌列表失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询令牌列表失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var request struct {
		Name          string   `json:"name"`
		Permissions   []string `json:"permissions"`
		TopicPatterns []string `json:"topic_patterns"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体格式无效")
		return
	}
	raw, meta, err := s.auth.CreateToken(r.Context(), auth.CreateTokenInput{
		Name:          request.Name,
		Permissions:   request.Permissions,
		TopicPatterns: request.TopicPatterns,
	})
	if err != nil {
		if errors.Is(err, auth.ErrInvalidInput) {
			writeError(w, http.StatusBadRequest, "invalid_token", err.Error())
			return
		}
		s.logger.Error("创建令牌失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "创建令牌失败")
		return
	}
	writeData(w, http.StatusCreated, struct {
		auth.TokenMeta
		Token string `json:"token"`
	}{TokenMeta: meta, Token: raw})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "令牌 ID 无效")
		return
	}
	if err := s.auth.RevokeToken(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "令牌不存在、已撤销或是管理员令牌")
			return
		}
		s.logger.Error("撤销令牌失败", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "撤销令牌失败")
		return
	}
	writeData(w, http.StatusOK, map[string]any{"revoked": true})
}

// handleEvents 提供管理端 SSE，只推送数据变更通知，不承载完整消息正文。
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal_error", "当前连接不支持流式响应")
		return
	}
	sub := s.hub.Subscribe(nil)
	defer sub.Close()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	// 半开连接会让 Fprintf 永久阻塞并占住 goroutine；每次写前刷新写超时。
	controller := http.NewResponseController(w)
	refreshDeadline := func() {
		_ = controller.SetWriteDeadline(time.Now().Add(35 * time.Second))
	}
	refreshDeadline()
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, "event: open\ndata: {\"authenticated\":true}\n\n")
	flusher.Flush()

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case msg, ok := <-sub.Messages():
			if !ok {
				return
			}
			payload, err := json.Marshal(map[string]any{
				"event":       msg.Event,
				"topic":       msg.Topic,
				"id":          msg.ID,
				"sequence_id": msg.SequenceID,
			})
			if err != nil {
				continue
			}
			refreshDeadline()
			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			refreshDeadline()
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// handleHealth 只暴露可用性，不返回路径、SQL、令牌或版本细节。
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"status": "error"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if decoder.More() {
		return errors.New("请求体包含多余内容")
	}
	return nil
}

func writeData(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, map[string]any{"data": data})
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		// 最小 CSP：禁止插件、跨站嵌入与 <base> 劫持；不限制脚本以兼容首屏主题内联脚本。
		w.Header().Set("Content-Security-Policy", "base-uri 'self'; object-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// csrfProtect 拒绝管理 API 的跨站写请求，Bearer/Basic 调用不受浏览器环境限制。
func csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !auth.IsUnsafeMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		_, cookieErr := r.Cookie(auth.SessionCookieName)
		hasSession := cookieErr == nil
		// 投递入口也接受会话 Cookie（测试发送），因此带 Cookie 的写请求同样校验来源。
		if !isAPIPath(r.URL.Path) && !hasSession {
			next.ServeHTTP(w, r)
			return
		}
		if !auth.SameOrigin(r) {
			writeError(w, http.StatusForbidden, "forbidden", "拒绝跨站写请求")
			return
		}
		// 浏览器写请求一定带 Origin 或 Sec-Fetch-Site；带会话 Cookie 却两者都缺，
		// 无法证明来源，按跨站处理。Bearer 客户端不受影响。
		if hasSession && strings.TrimSpace(r.Header.Get("Origin")) == "" && strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")) == "" {
			writeError(w, http.StatusForbidden, "forbidden", "拒绝缺少来源信息的写请求")
			return
		}
		next.ServeHTTP(w, r)
	})
}
