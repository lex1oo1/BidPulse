package httptransport

import (
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/google/uuid"
)

type createAuctionRequest struct {
	Title                  string `json:"title"`
	Description            string `json:"description"`
	Condition              string `json:"condition"`
	Currency               string `json:"currency"`
	StartingPriceCents     int64  `json:"starting_price_cents"`
	MinIncrementCents      int64  `json:"min_increment_cents"`
	ReservePriceCents      *int64 `json:"reserve_price_cents"`
	StartsAt               string `json:"starts_at"`
	EndsAt                 string `json:"ends_at"`
	AntiSnipeWindowSeconds *int32 `json:"anti_snipe_window_seconds"`
	AntiSnipeExtendSeconds *int32 `json:"anti_snipe_extend_seconds"`
	MaxExtensions          *int32 `json:"max_extensions"`
}

func (s *HTTPServer) handleAdminCreateAuction(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if err := domain.ValidateIdempotencyKey(idemKey); err != nil {
		writeDomainError(w, r, err)
		return
	}

	var req createAuctionRequest
	if err := decodeJSONStrict(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "invalid request payload")
		return
	}
	startsAt, err := time.Parse(time.RFC3339, req.StartsAt)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "starts_at must be RFC3339")
		return
	}
	endsAt, err := time.Parse(time.RFC3339, req.EndsAt)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "ends_at must be RFC3339")
		return
	}

	windowSec := int32(10)
	if req.AntiSnipeWindowSeconds != nil {
		windowSec = *req.AntiSnipeWindowSeconds
	}
	extendSec := int32(15)
	if req.AntiSnipeExtendSeconds != nil {
		extendSec = *req.AntiSnipeExtendSeconds
	}
	maxExt := int32(20)
	if req.MaxExtensions != nil {
		maxExt = *req.MaxExtensions
	}

	created, err := s.auctions.CreateAuction(r.Context(), domain.CreateAuctionInput{
		SellerID:               authCtx.User.ID,
		Title:                  req.Title,
		Description:            req.Description,
		Condition:              domain.AuctionCondition(req.Condition),
		Currency:               req.Currency,
		StartingPriceCents:     req.StartingPriceCents,
		MinIncrementCents:      req.MinIncrementCents,
		ReservePriceCents:      req.ReservePriceCents,
		StartsAt:               startsAt.UTC(),
		EndsAt:                 endsAt.UTC(),
		AntiSnipeWindowSeconds: windowSec,
		AntiSnipeExtendSeconds: extendSec,
		MaxExtensions:          maxExt,
		IdempotencyKey:         idemKey,
		RequestID:              observability.RequestIDFromContext(r.Context()),
		IPAddress:              clientIP(r),
	})
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, serializeAuction(created))
}

func (s *HTTPServer) handleAdminCancelAuction(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	auctionID, err := uuid.Parse(r.PathValue("auctionId"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "invalid auctionId")
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if err := domain.ValidateIdempotencyKey(idemKey); err != nil {
		writeDomainError(w, r, err)
		return
	}

	cancelled, err := s.auctions.CancelAuction(
		r.Context(),
		auctionID,
		authCtx.User.ID,
		string(authCtx.User.Role),
		idemKey,
		observability.RequestIDFromContext(r.Context()),
		clientIP(r),
	)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, serializeAuction(cancelled))
}

type adminDepositRequest struct {
	AmountCents int64 `json:"amount_cents"`
}

func (s *HTTPServer) handleAdminWalletDeposit(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	userID, err := uuid.Parse(r.PathValue("userId"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "invalid userId")
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if err := domain.ValidateIdempotencyKey(idemKey); err != nil {
		writeDomainError(w, r, err)
		return
	}
	var req adminDepositRequest
	if err := decodeJSONStrict(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "invalid request payload")
		return
	}
	wallet, err := s.wallets.Deposit(r.Context(), userID, req.AmountCents, idemKey)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	_ = s.audits.Record(r.Context(), domain.AuditLog{
		ActorID:      &authCtx.User.ID,
		ActorRole:    string(authCtx.User.Role),
		Action:       "wallet.deposit",
		ResourceType: "wallet",
		ResourceID:   &userID,
		RequestID:    observability.RequestIDFromContext(r.Context()),
		IPAddress:    clientIP(r),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":         wallet.UserID.String(),
		"currency":        wallet.Currency,
		"available_cents": wallet.AvailableCents,
		"locked_cents":    wallet.LockedCents,
		"version":         wallet.Version,
	})
}

func (s *HTTPServer) handleAdminDemoProxy(w http.ResponseWriter, r *http.Request) {
	if s.botFleetURL == "" {
		writeError(w, r, http.StatusServiceUnavailable, "BOT_FLEET_UNAVAILABLE", "bot-fleet service is not configured")
		return
	}

	var targetPath string
	switch r.URL.Path {
	case "/api/v1/admin/demo/start":
		targetPath = "/internal/demo/start"
	case "/api/v1/admin/demo/stop":
		targetPath = "/internal/demo/stop"
	case "/api/v1/admin/demo/status":
		targetPath = "/internal/demo/status"
	default:
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "unknown demo route")
		return
	}

	parsedBase, err := url.Parse(strings.TrimRight(s.botFleetURL, "/"))
	if err != nil || (parsedBase.Scheme != "http" && parsedBase.Scheme != "https") || parsedBase.Host == "" {
		writeError(w, r, http.StatusServiceUnavailable, "BOT_FLEET_UNAVAILABLE", "invalid bot-fleet base URL")
		return
	}
	targetURL := (&url.URL{
		Scheme: parsedBase.Scheme,
		Host:   parsedBase.Host,
		Path:   targetPath,
	}).String()

	var bodyReader io.Reader
	if r.Body != nil {
		bodyReader = io.LimitReader(r.Body, maxJSONBodyBytes)
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bodyReader)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to construct bot-fleet request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if s.botFleetToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.botFleetToken)
	}

	// #nosec G704 -- target host comes strictly from trusted server config (BOT_FLEET_URL) and path is allow-listed
	resp, err := s.botHTTPClient.Do(req)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "BOT_FLEET_ERROR", "failed to reach bot-fleet service")
		return
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			s.logger.WarnContext(r.Context(), "failed to close bot-fleet response body", slog.String("error", closeErr.Error()))
		}
	}()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "BOT_FLEET_ERROR", "failed to read bot-fleet response")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

func (s *HTTPServer) handleAdminAuditLogs(w http.ResponseWriter, r *http.Request) {
	entries, err := s.audits.ListRecent(r.Context(), 50)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		var actorID any
		if e.ActorID != nil {
			actorID = e.ActorID.String()
		}
		var resID any
		if e.ResourceID != nil {
			resID = e.ResourceID.String()
		}
		out = append(out, map[string]any{
			"id":            e.ID,
			"actor_id":      actorID,
			"actor_role":    e.ActorRole,
			"action":        e.Action,
			"resource_type": e.ResourceType,
			"resource_id":   resID,
			"created_at":    e.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out})
}
