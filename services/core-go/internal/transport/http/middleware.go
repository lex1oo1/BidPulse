package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

const (
	SessionCookieName = "__Host-bidpulse_session"
	CSRFHeaderName    = "X-CSRF-Token"
	maxJSONBodyBytes  = 1 << 20 // 1 MiB
)

type authCtxKey struct{}

type AuthContext struct {
	Session domain.UserSession
	User    domain.User
}

func AuthFromContext(ctx context.Context) (AuthContext, bool) {
	v, ok := ctx.Value(authCtxKey{}).(AuthContext)
	return v, ok
}

type RateLimiter struct {
	mu       sync.Mutex
	limiters map[string]*visitorLimiter
	rps      rate.Limit
	burst    int
}

type visitorLimiter struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

func NewRateLimiter(rps float64, burst int) *RateLimiter {
	return &RateLimiter{
		limiters: make(map[string]*visitorLimiter),
		rps:      rate.Limit(rps),
		burst:    burst,
	}
}

var validTraceRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func (rl *RateLimiter) Allow(key string) bool {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if len(rl.limiters) >= 10000 {
		for k, v := range rl.limiters {
			if now.Sub(v.lastSeen) > 10*time.Minute {
				delete(rl.limiters, k)
			}
		}
		evicted := 0
		for k := range rl.limiters {
			if len(rl.limiters) < 10000 || evicted >= 128 {
				break
			}
			if k != key {
				delete(rl.limiters, k)
				evicted++
			}
		}
	}

	v, ok := rl.limiters[key]
	if !ok {
		v = &visitorLimiter{
			limiter: rate.NewLimiter(rl.rps, rl.burst),
		}
		rl.limiters[key] = v
	}
	v.lastSeen = now
	return v.limiter.Allow()
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (s *HTTPServer) withCommonMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if !validTraceRequestID.MatchString(reqID) {
			reqID = uuid.NewString()
		}
		traceID := strings.TrimSpace(r.Header.Get("X-Trace-ID"))
		if !validTraceRequestID.MatchString(traceID) {
			traceID = reqID
		}
		ctx := observability.WithTraceContext(r.Context(), traceID, reqID)
		r = r.WithContext(ctx)

		w.Header().Set("X-Request-ID", reqID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}

		// Strict CORS allow-list.
		origin := r.Header.Get("Origin")
		if origin != "" {
			if s.isOriginAllowed(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-CSRF-Token, Idempotency-Key, X-Request-ID")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
				w.Header().Set("Vary", "Origin")
			}
		}

		switch r.Method {
		case http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodOptions:
		default:
			writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "http method not allowed")
			return
		}

		if r.Method == http.MethodOptions {
			if origin != "" && !s.isOriginAllowed(origin) {
				writeError(w, r, http.StatusForbidden, "FORBIDDEN", "origin not allowed")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Rate limit per client IP.
		ipStr := s.clientIP(r)
		if !s.limiter.Allow(ipStr) {
			writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many requests")
			return
		}

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if recov := recover(); recov != nil {
				s.logger.ErrorContext(r.Context(), "http panic recovered",
					slog.Any("panic", recov),
					slog.String("stack", string(debug.Stack())),
				)
				writeError(rec, r, http.StatusInternalServerError, "INTERNAL_ERROR", "an unexpected error occurred")
			}
			if s.metrics != nil {
				route := r.Pattern
				if route == "" {
					route = "unmatched"
				}
				s.metrics.HTTPRequestsTotal.WithLabelValues(r.Method, route, strconv.Itoa(rec.status)).Inc()
			}
			s.logger.InfoContext(r.Context(), "http request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rec.status),
				slog.Duration("duration", time.Since(start)),
			)
		}()

		next.ServeHTTP(rec, r)
	})
}

func (s *HTTPServer) requireAuth(requireCSRF bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(SessionCookieName)
		if err != nil || strings.TrimSpace(cookie.Value) == "" {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
			return
		}

		sess, user, err := s.auth.AuthenticateSession(r.Context(), cookie.Value)
		if err != nil {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired session")
			return
		}

		if requireCSRF && isStateChangingMethod(r.Method) {
			csrfToken := r.Header.Get(CSRFHeaderName)
			if !s.auth.ValidateCSRF(sess, csrfToken) {
				writeError(w, r, http.StatusForbidden, "CSRF_INVALID", "missing or invalid CSRF token")
				return
			}
		}

		ctx := context.WithValue(r.Context(), authCtxKey{}, AuthContext{Session: sess, User: user})
		next(w, r.WithContext(ctx))
	}
}

func (s *HTTPServer) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(true, func(w http.ResponseWriter, r *http.Request) {
		authCtx, ok := AuthFromContext(r.Context())
		if !ok || authCtx.User.Role != domain.RoleAdmin {
			writeError(w, r, http.StatusForbidden, "FORBIDDEN", "admin privileges required")
			return
		}
		next(w, r)
	})
}

func (s *HTTPServer) isOriginAllowed(origin string) bool {
	for _, allowed := range s.allowedOrigins {
		if origin == allowed {
			return true
		}
	}
	return false
}

func isStateChangingMethod(method string) bool {
	return method == http.MethodPost || method == http.MethodPatch || method == http.MethodPut || method == http.MethodDelete
}

func (s *HTTPServer) clientIP(r *http.Request) string {
	remote := clientIP(r)
	if len(s.trustedProxies) == 0 {
		return remote
	}
	peerIP := net.ParseIP(remote)
	if peerIP == nil || !ipInCIDRs(peerIP, s.trustedProxies) {
		return remote
	}
	xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if xff == "" {
		return remote
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		candidate := strings.TrimSpace(parts[i])
		ip := net.ParseIP(candidate)
		if ip == nil {
			return remote
		}
		if !ipInCIDRs(ip, s.trustedProxies) {
			return ip.String()
		}
	}
	return remote
}

func ipInCIDRs(ip net.IP, cidrs []*net.IPNet) bool {
	for _, n := range cidrs {
		if n != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func decodeJSONStrict(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	reqID := observability.RequestIDFromContext(r.Context())
	writeJSON(w, status, map[string]string{
		"code":       code,
		"message":    msg,
		"request_id": reqID,
	})
}

func writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, msg := domain.HTTPStatusFromError(err)
	if status >= 500 {
		slog.Default().ErrorContext(r.Context(), "internal domain error", slog.String("error", err.Error()))
	}
	writeError(w, r, status, code, msg)
}

var _ = service.AuthService{}
