package httptransport

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
)

type updatePrefsRequest struct {
	EmailEnabled  *bool   `json:"email_enabled"`
	WebhookURL    *string `json:"webhook_url"`
	WebhookSecret *string `json:"webhook_secret"`
}

func (s *HTTPServer) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	unreadOnly := strings.EqualFold(r.URL.Query().Get("unread_only"), "true")
	limit := 30
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 100 {
			writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "limit must be between 1 and 100")
			return
		}
		limit = parsed
	}

	items, unreadCount, err := s.notifications.ListByUser(r.Context(), authCtx.User.ID, unreadOnly, limit)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}

	out := make([]map[string]any, 0, len(items))
	for _, n := range items {
		out = append(out, serializeNotification(n))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"notifications": out,
		"unread_count":  unreadCount,
	})
}

func (s *HTTPServer) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	notifID, err := uuid.Parse(r.PathValue("notificationId"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "invalid notificationId")
		return
	}
	n, err := s.notifications.MarkRead(r.Context(), authCtx.User.ID, notifID)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, serializeNotification(n))
}

func (s *HTTPServer) handleMarkAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	updated, unread, err := s.notifications.MarkAllRead(r.Context(), authCtx.User.ID)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated_count": updated,
		"unread_count":  unread,
	})
}

func (s *HTTPServer) handleGetNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	prefs, err := s.notifications.GetPreferences(r.Context(), authCtx.User.ID)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"email_enabled": prefs.EmailEnabled,
		"webhook_url":   prefs.WebhookURL,
	})
}

func (s *HTTPServer) handleUpdateNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	var req updatePrefsRequest
	if err := decodeJSONStrict(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "invalid request payload")
		return
	}

	clearWebhook := false
	if req.WebhookURL != nil && strings.TrimSpace(*req.WebhookURL) == "" {
		clearWebhook = true
	}

	prefs, err := s.notifications.UpdatePreferences(r.Context(), authCtx.User.ID, req.EmailEnabled, req.WebhookURL, clearWebhook, req.WebhookSecret)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"email_enabled": prefs.EmailEnabled,
		"webhook_url":   prefs.WebhookURL,
	})
}

func serializeNotification(n domain.Notification) map[string]any {
	var readAt any
	if n.ReadAt != nil {
		readAt = n.ReadAt.UTC().Format(time.RFC3339Nano)
	}
	var meta map[string]any
	if len(n.Metadata) > 0 {
		_ = json.Unmarshal(n.Metadata, &meta)
	}
	if meta == nil {
		meta = map[string]any{}
	}
	return map[string]any{
		"id":         n.ID.String(),
		"auction_id": n.AuctionID.String(),
		"type":       n.Type,
		"title":      n.Title,
		"body":       n.Body,
		"metadata":   meta,
		"read_at":    readAt,
		"created_at": n.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}
