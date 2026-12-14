package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const requestIDHeader = "X-Request-ID"

type requestIDKey struct{}

// withRequestID 为每个请求生成关联 ID，并回写到响应头。
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		if id == "" || len(id) > 64 {
			id = newRequestID()
		}
		w.Header().Set(requestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// requestIDFromContext 读取当前请求的关联 ID。
func requestIDFromContext(ctx context.Context) string {
	if value, ok := ctx.Value(requestIDKey{}).(string); ok {
		return value
	}
	return ""
}

// withAccessLog 记录方法、路径、状态码与耗时，便于关联排查。
func (s *Server) withAccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		s.logger.Info("http 请求",
			"request_id", requestIDFromContext(r.Context()),
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

// statusRecorder 捕获响应状态码，同时保留 SSE 所需的 Flush 能力。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(data)
}

// Unwrap 让 http.ResponseController 能拿到底层 ResponseWriter（SSE 写超时需要）。
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// loginLimiter 按来源 IP 统计登录失败次数，超过阈值后在窗口内拒绝请求。
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*loginAttempt
	limit    int
	window   time.Duration
	now      func() time.Time
}

type loginAttempt struct {
	count   int
	resetAt time.Time
}

func newLoginLimiter(limit int, window time.Duration) *loginLimiter {
	return &loginLimiter{attempts: make(map[string]*loginAttempt), limit: limit, window: window, now: time.Now}
}

// allow 判断当前 IP 是否还能尝试登录。
func (l *loginLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	attempt := l.attempts[key]
	if attempt == nil {
		return true
	}
	if l.now().After(attempt.resetAt) {
		delete(l.attempts, key)
		return true
	}
	return attempt.count < l.limit
}

// fail 记录一次失败；窗口内首次失败时启动计时。
func (l *loginLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.attempts) > 1024 {
		for existing, attempt := range l.attempts {
			if now.After(attempt.resetAt) {
				delete(l.attempts, existing)
			}
		}
	}
	attempt := l.attempts[key]
	if attempt == nil || now.After(attempt.resetAt) {
		l.attempts[key] = &loginAttempt{count: 1, resetAt: now.Add(l.window)}
		return
	}
	attempt.count++
}

// reset 在登录成功后清除该 IP 的失败记录。
func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}

// rateLimiter 是投递入口的令牌桶：rate 为每秒恢复的令牌数，burst 为桶容量。
// 按令牌哈希或来源 IP 计，避免单个泄露令牌或单个来源写满磁盘。
type rateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*rateBucket
	rate    float64
	burst   float64
	now     func() time.Time
}

type rateBucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(rate float64, burst int) *rateLimiter {
	if rate <= 0 {
		rate = 1
	}
	if burst <= 0 {
		burst = 1
	}
	return &rateLimiter{buckets: make(map[string]*rateBucket), rate: rate, burst: float64(burst), now: time.Now}
}

func (l *rateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	bucket := l.buckets[key]
	if bucket == nil {
		if len(l.buckets) > 4096 {
			l.pruneLocked(now)
		}
		l.buckets[key] = &rateBucket{tokens: l.burst - 1, last: now}
		return true
	}
	if elapsed := now.Sub(bucket.last).Seconds(); elapsed > 0 {
		bucket.tokens = math.Min(l.burst, bucket.tokens+elapsed*l.rate)
		bucket.last = now
	}
	if bucket.tokens < 1 {
		return false
	}
	bucket.tokens--
	return true
}

func (l *rateLimiter) pruneLocked(now time.Time) {
	idle := l.burst/l.rate*2 + 60
	for key, bucket := range l.buckets {
		if now.Sub(bucket.last).Seconds() > idle {
			delete(l.buckets, key)
		}
	}
}

// withIngressLimit 限制投递入口（非管理 API 的 POST）的请求速率。
func (s *Server) withIngressLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 投递入口与中枢发布共用限流；其余管理 API 与 MCP 端点不受影响。
		if r.Method != http.MethodPost || r.URL.Path == "/mcp" || (isAPIPath(r.URL.Path) && !strings.HasPrefix(r.URL.Path, "/api/v1/hub/")) {
			next.ServeHTTP(w, r)
			return
		}
		if !s.ingressLimiter.allow(ingressKey(r)) {
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusTooManyRequests, "too_many_requests", "投递过于频繁，请稍后重试")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ingressKey 优先按凭据计流（同一令牌在 NAT 后仍单独限流），否则按来源 IP。
func ingressKey(r *http.Request) string {
	prefix := "ip:" + clientIP(r)
	if header := strings.TrimSpace(r.Header.Get("Authorization")); header != "" {
		sum := sha256.Sum256([]byte(header))
		prefix = "token:" + hex.EncodeToString(sum[:8])
	}
	// 中枢发布按令牌 + 主题计流：一个应用刷某个主题不应拖垮其它主题。
	const hubPrefix = "/api/v1/hub/topics/"
	if strings.HasPrefix(r.URL.Path, hubPrefix) {
		rest := strings.TrimPrefix(r.URL.Path, hubPrefix)
		if topic, _, ok := strings.Cut(rest, "/"); ok && topic != "" {
			return prefix + ":topic:" + topic
		}
	}
	return prefix
}

// clientIP 返回用于登录限流的来源地址。只有本机反向代理传入的 X-Forwarded-For
// 才被信任，避免公网客户端伪造该头绕过限流。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if isLoopbackHost(host) {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			if first, _, ok := strings.Cut(forwarded, ","); ok && strings.TrimSpace(first) != "" {
				return strings.TrimSpace(first)
			}
			return strings.TrimSpace(forwarded)
		}
	}
	return host
}

// isLoopbackHost 判断来源是否为回环地址，兼容 localhost 与 IPv6 写法。
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	parsed := net.ParseIP(strings.Trim(host, "[]"))
	return parsed != nil && parsed.IsLoopback()
}

func newRequestID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(buf)
}
