package httptransport

import (
	"context"
	"net/http"
	"time"
)

func (s *HTTPServer) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"checks": map[string]string{
			"process": "ok",
		},
	})
}

func (s *HTTPServer) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	checks := map[string]string{}
	healthy := true

	if s.dbPinger != nil {
		if err := s.dbPinger.Ping(ctx); err != nil {
			checks["postgres"] = "down"
			healthy = false
		} else {
			checks["postgres"] = "ok"
		}
	} else {
		checks["postgres"] = "unconfigured"
	}

	if s.redisPinger != nil {
		if err := s.redisPinger.Ping(ctx); err != nil {
			checks["redis"] = "down"
			healthy = false
		} else {
			checks["redis"] = "ok"
		}
	} else {
		checks["redis"] = "unconfigured"
	}

	statusCode := http.StatusOK
	statusLabel := "ok"
	if !healthy {
		statusCode = http.StatusServiceUnavailable
		statusLabel = "degraded"
	}
	writeJSON(w, statusCode, map[string]any{
		"status": statusLabel,
		"checks": checks,
	})
}
