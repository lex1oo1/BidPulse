package httptransport

import (
	"net/http"
)

func (s *HTTPServer) handleGetWallet(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	wallet, err := s.wallets.GetWallet(r.Context(), authCtx.User.ID)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":         wallet.UserID.String(),
		"currency":        wallet.Currency,
		"available_cents": wallet.AvailableCents,
		"locked_cents":    wallet.LockedCents,
		"version":         wallet.Version,
	})
}

func (s *HTTPServer) handleListWalletLedger(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := AuthFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return
	}
	entries, err := s.wallets.ListLedger(r.Context(), authCtx.User.ID, 50)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		var auctionID any
		if e.AuctionID != nil {
			auctionID = e.AuctionID.String()
		}
		out = append(out, map[string]any{
			"id":                      e.ID.String(),
			"auction_id":              auctionID,
			"entry_type":              e.EntryType,
			"delta_available_cents":   e.DeltaAvailableCents,
			"delta_locked_cents":      e.DeltaLockedCents,
			"balance_available_after": e.BalanceAvailableAfter,
			"balance_locked_after":    e.BalanceLockedAfter,
			"created_at":              e.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out})
}
