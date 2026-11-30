package httptransport

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
)

func (s *HTTPServer) handleListAuctions(w http.ResponseWriter, r *http.Request) {
	var statusFilter *domain.AuctionStatus
	if rawStatus := strings.TrimSpace(r.URL.Query().Get("status")); rawStatus != "" {
		st := domain.AuctionStatus(rawStatus)
		switch st {
		case domain.AuctionStatusScheduled, domain.AuctionStatusActive, domain.AuctionStatusSettled, domain.AuctionStatusNoBids, domain.AuctionStatusCancelled:
			statusFilter = &st
		default:
			writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "invalid status filter")
			return
		}
	}

	limit := 20
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 100 {
			writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "limit must be between 1 and 100")
			return
		}
		limit = parsed
	}

	items, err := s.auctions.ListAuctions(r.Context(), statusFilter, limit)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}

	resp := make([]map[string]any, 0, len(items))
	for _, a := range items {
		resp = append(resp, serializeAuction(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auctions":    resp,
		"server_time": time.Now().UTC().Format(time.RFC3339Nano),
	})
}

func (s *HTTPServer) handleGetAuction(w http.ResponseWriter, r *http.Request) {
	auctionID, err := uuid.Parse(r.PathValue("auctionId"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "invalid auctionId")
		return
	}
	a, err := s.auctions.GetAuctionState(r.Context(), auctionID)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, serializeAuction(a))
}

func (s *HTTPServer) handleListBids(w http.ResponseWriter, r *http.Request) {
	auctionID, err := uuid.Parse(r.PathValue("auctionId"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_INPUT", "invalid auctionId")
		return
	}
	bids, err := s.auctions.ListBids(r.Context(), auctionID, 50)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(bids))
	for _, b := range bids {
		out = append(out, map[string]any{
			"id":                  b.ID.String(),
			"auction_id":          b.AuctionID.String(),
			"bidder_id":           b.BidderID.String(),
			"amount_cents":        b.AmountCents,
			"status":              b.Status,
			"triggered_extension": b.TriggeredExtension,
			"created_at":          b.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"bids": out})
}

func serializeAuction(a domain.Auction) map[string]any {
	var highBidder any
	if a.CurrentHighBidderID != nil {
		highBidder = a.CurrentHighBidderID.String()
	}
	return map[string]any{
		"id":                     a.ID.String(),
		"seller_id":              a.SellerID.String(),
		"title":                  a.Title,
		"description":            a.Description,
		"condition":              a.Condition,
		"currency":               a.Currency,
		"starting_price_cents":   a.StartingPriceCents,
		"min_increment_cents":    a.MinIncrementCents,
		"current_price_cents":    a.CurrentPriceCents,
		"min_next_bid_cents":     domain.MinNextBidCents(a),
		"bid_count":              a.BidCount,
		"current_high_bidder_id": highBidder,
		"status":                 a.Status,
		"starts_at":              a.StartsAt.UTC().Format(time.RFC3339Nano),
		"original_ends_at":       a.OriginalEndsAt.UTC().Format(time.RFC3339Nano),
		"ends_at":                a.EndsAt.UTC().Format(time.RFC3339Nano),
		"extension_count":        a.ExtensionCount,
		"max_extensions":         a.MaxExtensions,
		"version":                a.Version,
	}
}
