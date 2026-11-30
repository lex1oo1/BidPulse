package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/observability"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/orchestrator"
)

type ControlServer struct {
	orch      *orchestrator.Orchestrator
	authToken string
	handler   http.Handler
}

func NewControlServer(orch *orchestrator.Orchestrator, authToken string, _ *observability.Metrics) *ControlServer {
	s := &ControlServer{
		orch:      orch,
		authToken: authToken,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	mux.HandleFunc("POST /internal/demo/start", s.requireBearer(s.handleStart))
	mux.HandleFunc("POST /internal/demo/stop", s.requireBearer(s.handleStop))
	mux.HandleFunc("GET /internal/demo/status", s.requireBearer(s.handleStatus))

	s.handler = mux
	return s
}

func (s *ControlServer) Handler() http.Handler {
	return s.handler
}

func (s *ControlServer) requireBearer(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if !strings.HasPrefix(auth, prefix) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "UNAUTHORIZED", "message": "bearer token required"})
			return
		}
		provided := strings.TrimPrefix(auth, prefix)
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.authToken)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "UNAUTHORIZED", "message": "invalid token"})
			return
		}
		next(w, r)
	}
}

func (s *ControlServer) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"checks": map[string]string{"process": "ok"},
	})
}

func (s *ControlServer) handleReadyz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"checks": map[string]string{"orchestrator": "ok"},
	})
}

func (s *ControlServer) handleStart(w http.ResponseWriter, r *http.Request) {
	var req orchestrator.StartConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_JSON", "message": "invalid request body"})
		return
	}
	status, err := s.orch.Start(context.WithoutCancel(r.Context()), req)
	if err != nil {
		slog.Default().WarnContext(r.Context(), "demo start rejected", slog.String("error", err.Error()))
		msg := "failed to start demo mode"
		if strings.Contains(err.Error(), "must be") || strings.Contains(err.Error(), "already running") {
			msg = err.Error()
		}
		writeJSON(w, http.StatusConflict, map[string]string{"code": "DEMO_START_FAILED", "message": msg})
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (s *ControlServer) handleStop(w http.ResponseWriter, _ *http.Request) {
	status := s.orch.Stop()
	writeJSON(w, http.StatusOK, status)
}

func (s *ControlServer) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.orch.Status())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
