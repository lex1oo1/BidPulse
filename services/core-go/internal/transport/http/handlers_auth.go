package httptransport

import (
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
)

type registerRequest struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *HTTPServer) handleRegister(w http.ResponseWriter, r *http.Request) {
	reqIP := s.clientIP(r)
	if !s.authIPLimiter.Allow(reqIP) {
		writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many authentication attempts")
		return
	}
	var req registerRequest
	if err := decodeJSONStrict(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "invalid request payload")
		return
	}
	if emailKey := strings.ToLower(strings.TrimSpace(req.Email)); emailKey != "" && !s.authAccountLimiter.Allow(emailKey) {
		writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many authentication attempts")
		return
	}

	res, err := s.auth.Register(
		r.Context(),
		req.Email,
		req.DisplayName,
		req.Password,
		domain.RoleBidder,
		s.initialBalanceCents,
		net.ParseIP(reqIP),
		r.UserAgent(),
	)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}

	setSessionCookie(w, res.SessionToken, res.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{
		"user_id":      res.User.ID.String(),
		"display_name": res.User.DisplayName,
		"role":         res.User.Role,
		"csrf_token":   res.CSRFToken,
	})
}

func (s *HTTPServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	reqIP := s.clientIP(r)
	if !s.authIPLimiter.Allow(reqIP) {
		writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many authentication attempts")
		return
	}
	var req loginRequest
	if err := decodeJSONStrict(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "invalid request payload")
		return
	}
	if emailKey := strings.ToLower(strings.TrimSpace(req.Email)); emailKey != "" && !s.authAccountLimiter.Allow(emailKey) {
		writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many authentication attempts")
		return
	}

	res, err := s.auth.Login(r.Context(), req.Email, req.Password, net.ParseIP(reqIP), r.UserAgent())
	if err != nil {
		writeDomainError(w, r, err)
		return
	}

	setSessionCookie(w, res.SessionToken, res.ExpiresAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":      res.User.ID.String(),
		"display_name": res.User.DisplayName,
		"role":         res.User.Role,
		"csrf_token":   res.CSRFToken,
	})
}

func (s *HTTPServer) handleLogout(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	if err := s.auth.Logout(r.Context(), authCtx.User.ID); err != nil {
		writeDomainError(w, r, err)
		return
	}
	clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *HTTPServer) handleMe(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":      authCtx.User.ID.String(),
		"display_name": authCtx.User.DisplayName,
		"role":         authCtx.User.Role,
		"csrf_token":   s.auth.DeriveSessionCSRF(authCtx.Session.ID),
	})
}

func (s *HTTPServer) handleIssueWSTicket(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	res, err := s.auth.IssueWSTicket(r.Context(), authCtx.User)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ticket":     res.Ticket,
		"expires_at": res.ExpiresAt.UTC().Format(time.RFC3339Nano),
	})
}

func setSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}
