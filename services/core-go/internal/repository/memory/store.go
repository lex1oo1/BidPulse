package memory

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	bidpulsev1 "github.com/bidpulse/bidpulse/contracts/gen/go/bidpulse/v1"
	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
)

type idempotencyRecord struct {
	requestHash []byte
	status      string
	payload     []byte
}

type Store struct {
	mu             sync.Mutex
	usersByID      map[uuid.UUID]domain.User
	usersByEmail   map[string]uuid.UUID
	sessionsByHash map[string]domain.UserSession
	wallets        map[uuid.UUID]domain.Wallet
	ledger         []domain.WalletLedgerEntry
	ledgerKeys     map[string]struct{}
	auctions       map[uuid.UUID]domain.Auction
	bids           []domain.Bid
	notifications  []domain.Notification
	notifDedupe    map[string]struct{}
	preferences    map[uuid.UUID]domain.NotificationPreferences
	deliveries     []domain.NotificationDelivery
	outbox         []domain.OutboxEvent
	nextOutboxID   int64
	auditLogs      []domain.AuditLog
	nextAuditID    int64
	idempotency    map[string]idempotencyRecord
	clockOffset    time.Duration
}

func NewStore() *Store {
	return &Store{
		usersByID:      make(map[uuid.UUID]domain.User),
		usersByEmail:   make(map[string]uuid.UUID),
		sessionsByHash: make(map[string]domain.UserSession),
		wallets:        make(map[uuid.UUID]domain.Wallet),
		ledgerKeys:     make(map[string]struct{}),
		auctions:       make(map[uuid.UUID]domain.Auction),
		notifDedupe:    make(map[string]struct{}),
		preferences:    make(map[uuid.UUID]domain.NotificationPreferences),
		idempotency:    make(map[string]idempotencyRecord),
		nextOutboxID:   1,
		nextAuditID:    1,
	}
}

func (s *Store) SetClockOffset(offset time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clockOffset = offset
}

func (s *Store) nowUTC() time.Time {
	return time.Now().UTC().Add(s.clockOffset)
}

func (s *Store) Ping(_ context.Context) error {
	return nil
}

func (s *Store) CreateWithWallet(_ context.Context, user domain.User, currency string, initialAvailableCents int64) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	normEmail := strings.ToLower(strings.TrimSpace(user.Email))
	if _, exists := s.usersByEmail[normEmail]; exists {
		return domain.User{}, fmt.Errorf("%w: email already registered", domain.ErrConflict)
	}
	now := s.nowUTC()
	if user.ID == uuid.Nil {
		user.ID = uuid.New()
	}
	user.Email = normEmail
	user.CreatedAt = now
	user.UpdatedAt = now
	s.usersByID[user.ID] = user
	s.usersByEmail[normEmail] = user.ID

	s.wallets[user.ID] = domain.Wallet{
		UserID:         user.ID,
		Currency:       currency,
		AvailableCents: initialAvailableCents,
		LockedCents:    0,
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if initialAvailableCents > 0 {
		key := "init_deposit:" + user.ID.String()
		s.ledgerKeys[key] = struct{}{}
		s.ledger = append(s.ledger, domain.WalletLedgerEntry{
			ID:                    uuid.New(),
			UserID:                user.ID,
			EntryType:             domain.LedgerDeposit,
			DeltaAvailableCents:   initialAvailableCents,
			BalanceAvailableAfter: initialAvailableCents,
			BalanceLockedAfter:    0,
			IdempotencyKey:        key,
			CreatedAt:             now,
		})
	}
	s.preferences[user.ID] = domain.NotificationPreferences{
		UserID:       user.ID,
		EmailEnabled: true,
		UpdatedAt:    now,
	}
	return user, nil
}

func (s *Store) GetByEmail(_ context.Context, email string) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.usersByEmail[strings.ToLower(strings.TrimSpace(email))]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	u := s.usersByID[id]
	if u.DeletedAt != nil {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}

func (s *Store) GetUserByID(_ context.Context, id uuid.UUID) (domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.usersByID[id]
	if !ok || u.DeletedAt != nil {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}

func (s *Store) CreateSession(_ context.Context, session domain.UserSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session.ID == uuid.Nil {
		session.ID = uuid.New()
	}
	session.CreatedAt = s.nowUTC()
	s.sessionsByHash[string(session.TokenHash)] = session
	return nil
}

func (s *Store) GetSessionByTokenHash(_ context.Context, tokenHash []byte) (domain.UserSession, domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessionsByHash[string(tokenHash)]
	if !ok || sess.RevokedAt != nil || !s.nowUTC().Before(sess.ExpiresAt) {
		return domain.UserSession{}, domain.User{}, domain.ErrUnauthorized
	}
	u, ok := s.usersByID[sess.UserID]
	if !ok || !u.IsActive || u.DeletedAt != nil {
		return domain.UserSession{}, domain.User{}, domain.ErrUnauthorized
	}
	return sess, u, nil
}

func (s *Store) RevokeAllUserSessions(_ context.Context, userID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	for k, sess := range s.sessionsByHash {
		if sess.UserID == userID && sess.RevokedAt == nil {
			sess.RevokedAt = &now
			s.sessionsByHash[k] = sess
		}
	}
	return nil
}

func (s *Store) GetByUserID(_ context.Context, userID uuid.UUID) (domain.Wallet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.wallets[userID]
	if !ok {
		return domain.Wallet{}, domain.ErrNotFound
	}
	return w, nil
}

func (s *Store) ListLedger(_ context.Context, userID uuid.UUID, limit int) ([]domain.WalletLedgerEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []domain.WalletLedgerEntry
	for i := len(s.ledger) - 1; i >= 0; i-- {
		if s.ledger[i].UserID == userID {
			out = append(out, s.ledger[i])
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (s *Store) Deposit(_ context.Context, userID uuid.UUID, amountCents int64, idempotencyKey string) (domain.Wallet, error) {
	if err := domain.ValidateAmountCents(amountCents); err != nil {
		return domain.Wallet{}, fmt.Errorf("%w: deposit amount invalid", err)
	}
	if err := domain.ValidateIdempotencyKey(idempotencyKey); err != nil {
		return domain.Wallet{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reqHash := domain.CanonicalRequestHash(userID.String(), fmt.Sprintf("%d", amountCents))
	if cached, ok, err := s.checkIdempotency("wallet_deposit", userID, idempotencyKey, reqHash); err != nil {
		return domain.Wallet{}, err
	} else if ok {
		var res domain.Wallet
		_ = json.Unmarshal(cached, &res)
		return res, nil
	}
	w, ok := s.wallets[userID]
	if !ok {
		return domain.Wallet{}, domain.ErrNotFound
	}
	newAvailable, err := domain.CheckedAddInt64(w.AvailableCents, amountCents)
	if err != nil {
		return domain.Wallet{}, fmt.Errorf("%w: wallet balance overflow", err)
	}
	now := s.nowUTC()
	w.AvailableCents = newAvailable
	w.Version++
	w.UpdatedAt = now
	s.wallets[userID] = w
	ledgerKey := "deposit:" + hex.EncodeToString(domain.CanonicalRequestHash(userID.String(), idempotencyKey))
	s.ledgerKeys[ledgerKey] = struct{}{}
	s.ledger = append(s.ledger, domain.WalletLedgerEntry{
		ID:                    uuid.New(),
		UserID:                userID,
		EntryType:             domain.LedgerDeposit,
		DeltaAvailableCents:   amountCents,
		BalanceAvailableAfter: w.AvailableCents,
		BalanceLockedAfter:    w.LockedCents,
		IdempotencyKey:        ledgerKey,
		CreatedAt:             now,
	})
	s.saveIdempotency("wallet_deposit", userID, idempotencyKey, reqHash, w)
	return w, nil
}

func (s *Store) Create(_ context.Context, input domain.CreateAuctionInput) (domain.Auction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	if input.IdempotencyKey != "" {
		reqHash := domain.CanonicalRequestHash(
			input.SellerID.String(), input.Title, input.Description, string(input.Condition), input.Currency,
			fmt.Sprintf("%d", input.StartingPriceCents), fmt.Sprintf("%d", input.MinIncrementCents),
		)
		if cached, ok, err := s.checkIdempotency("create_auction", input.SellerID, input.IdempotencyKey, reqHash); err != nil {
			return domain.Auction{}, err
		} else if ok {
			var out domain.Auction
			_ = json.Unmarshal(cached, &out)
			return out, nil
		}
	}
	status := domain.AuctionStatusScheduled
	if !input.StartsAt.After(now) {
		status = domain.AuctionStatusActive
	}
	a := domain.Auction{
		ID:                     uuid.New(),
		SellerID:               input.SellerID,
		Title:                  input.Title,
		Description:            input.Description,
		Condition:              input.Condition,
		Currency:               input.Currency,
		StartingPriceCents:     input.StartingPriceCents,
		MinIncrementCents:      input.MinIncrementCents,
		ReservePriceCents:      input.ReservePriceCents,
		CurrentPriceCents:      input.StartingPriceCents,
		Status:                 status,
		StartsAt:               input.StartsAt,
		OriginalEndsAt:         input.EndsAt,
		EndsAt:                 input.EndsAt,
		AntiSnipeWindowSeconds: input.AntiSnipeWindowSeconds,
		AntiSnipeExtendSeconds: input.AntiSnipeExtendSeconds,
		MaxExtensions:          input.MaxExtensions,
		Version:                1,
		CreatedAt:              now,
		UpdatedAt:              now,
	}
	s.auctions[a.ID] = a
	lobbyPayload, _ := json.Marshal(map[string]any{
		"auction_id":          a.ID.String(),
		"status":              a.Status,
		"current_price_cents": a.CurrentPriceCents,
		"bid_count":           a.BidCount,
		"ends_at":             a.EndsAt.UTC().Format(time.RFC3339Nano),
		"version":             a.Version,
	})
	s.appendOutbox("auction", a.ID, "auction_status_changed", "bidpulse:lobby", lobbyPayload, input.RequestID)
	s.appendAudit(&input.SellerID, string(domain.RoleAdmin), "auction.create", "auction", &a.ID, map[string]any{"title": a.Title}, input.RequestID, input.IPAddress)
	if input.IdempotencyKey != "" {
		reqHash := domain.CanonicalRequestHash(
			input.SellerID.String(), input.Title, input.Description, string(input.Condition), input.Currency,
			fmt.Sprintf("%d", input.StartingPriceCents), fmt.Sprintf("%d", input.MinIncrementCents),
		)
		s.saveIdempotency("create_auction", input.SellerID, input.IdempotencyKey, reqHash, a)
	}
	return a, nil
}

func (s *Store) GetAuctionByID(_ context.Context, auctionID uuid.UUID) (domain.Auction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.auctions[auctionID]
	if !ok || a.DeletedAt != nil {
		return domain.Auction{}, domain.ErrNotFound
	}
	return a, nil
}

func (s *Store) List(_ context.Context, statusFilter *domain.AuctionStatus, limit int) ([]domain.Auction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var out []domain.Auction
	for _, a := range s.auctions {
		if a.DeletedAt != nil {
			continue
		}
		if statusFilter != nil && a.Status != *statusFilter {
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].EndsAt.Before(out[j].EndsAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) ListActive(ctx context.Context, limit int) ([]domain.Auction, error) {
	st := domain.AuctionStatusActive
	return s.List(ctx, &st, limit)
}

func (s *Store) ListBids(_ context.Context, auctionID uuid.UUID, limit int) ([]domain.Bid, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	a, ok := s.auctions[auctionID]
	if !ok || a.DeletedAt != nil {
		return []domain.Bid{}, nil
	}
	var out []domain.Bid
	for _, b := range s.bids {
		if b.AuctionID == auctionID {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AmountCents != out[j].AmountCents {
			return out[i].AmountCents > out[j].AmountCents
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) PlaceBidTx(_ context.Context, input domain.PlaceBidInput) (domain.PlaceBidResult, error) {
	if err := domain.ValidateIdempotencyKey(input.IdempotencyKey); err != nil {
		return domain.PlaceBidResult{}, err
	}
	if err := domain.ValidateAmountCents(input.AmountCents); err != nil {
		return domain.PlaceBidResult{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowUTC()
	reqHash := domain.CanonicalRequestHash(input.AuctionID.String(), input.BidderID.String(), fmt.Sprintf("%d", input.AmountCents))
	if cached, ok, err := s.checkIdempotency("place_bid", input.BidderID, input.IdempotencyKey, reqHash); err != nil {
		return domain.PlaceBidResult{
			Accepted:        false,
			RejectionReason: bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_IDEMPOTENCY_CONFLICT,
			Message:         "idempotency key reused with different payload",
			AuctionID:       input.AuctionID,
			ServerTime:      now,
		}, nil
	} else if ok {
		var res domain.PlaceBidResult
		_ = json.Unmarshal(cached, &res)
		return res, nil
	}

	a, ok := s.auctions[input.AuctionID]
	if !ok || a.DeletedAt != nil {
		res := domain.PlaceBidResult{
			Accepted:        false,
			RejectionReason: bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_NOT_FOUND,
			Message:         "auction not found",
			AuctionID:       input.AuctionID,
			ServerTime:      now,
		}
		s.saveIdempotency("place_bid", input.BidderID, input.IdempotencyKey, reqHash, res)
		return res, nil
	}

	minNext := domain.MinNextBidCents(a)
	reject := func(reason bidpulsev1.BidRejectionReason, msg string) domain.PlaceBidResult {
		res := domain.PlaceBidResult{
			Accepted:          false,
			RejectionReason:   reason,
			Message:           msg,
			AuctionID:         a.ID,
			CurrentPriceCents: a.CurrentPriceCents,
			MinNextBidCents:   minNext,
			BidCount:          a.BidCount,
			EndsAt:            a.EndsAt,
			ExtensionCount:    a.ExtensionCount,
			Version:           a.Version,
			ServerTime:        now,
		}
		s.saveIdempotency("place_bid", input.BidderID, input.IdempotencyKey, reqHash, res)
		return res
	}

	if a.Status != domain.AuctionStatusActive {
		return reject(bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_NOT_ACTIVE, "auction is not active"), nil
	}
	if !now.Before(a.EndsAt) {
		return reject(bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_ENDED, "auction has already ended"), nil
	}
	if input.BidderID == a.SellerID {
		return reject(bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_SELLER_CANNOT_BID, "seller cannot bid on own auction"), nil
	}
	if a.CurrentHighBidderID != nil && *a.CurrentHighBidderID == input.BidderID {
		return reject(bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_ALREADY_HIGHEST_BIDDER, "already the highest bidder"), nil
	}
	if input.AmountCents < minNext {
		return reject(bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_BID_TOO_LOW, fmt.Sprintf("bid must be at least %d cents", minNext)), nil
	}

	bidderWallet, ok := s.wallets[input.BidderID]
	if !ok {
		return domain.PlaceBidResult{}, fmt.Errorf("bidder wallet: %w", domain.ErrNotFound)
	}
	if bidderWallet.AvailableCents < input.AmountCents {
		return reject(bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_INSUFFICIENT_FUNDS, "insufficient available wallet balance"), nil
	}

	bidID := uuid.New()
	newEndsAt, extended, newExtCount := domain.EvaluateAntiSniping(a, now)

	bidderWallet.AvailableCents -= input.AmountCents
	bidderWallet.LockedCents += input.AmountCents
	bidderWallet.Version++
	bidderWallet.UpdatedAt = now
	s.wallets[input.BidderID] = bidderWallet
	s.appendLedger(input.BidderID, &a.ID, &bidID, domain.LedgerEscrowLock, -input.AmountCents, input.AmountCents, bidderWallet.AvailableCents, bidderWallet.LockedCents, "bid_lock:"+bidID.String(), now)

	var prevBidderID *uuid.UUID
	var releasedEscrow int64
	if a.CurrentHighBidderID != nil {
		prevID := *a.CurrentHighBidderID
		prevBidderID = &prevID
		prevWallet := s.wallets[prevID]
		releasedEscrow = a.CurrentPriceCents
		prevWallet.AvailableCents += releasedEscrow
		prevWallet.LockedCents -= releasedEscrow
		prevWallet.Version++
		prevWallet.UpdatedAt = now
		s.wallets[prevID] = prevWallet
		s.appendLedger(prevID, &a.ID, &bidID, domain.LedgerEscrowRelease, releasedEscrow, -releasedEscrow, prevWallet.AvailableCents, prevWallet.LockedCents, "bid_release:"+bidID.String(), now)

		if a.CurrentHighBidID != nil {
			for i := range s.bids {
				if s.bids[i].ID == *a.CurrentHighBidID {
					s.bids[i].Status = domain.BidStatusOutbid
					break
				}
			}
		}
	}

	bidderName := s.usersByID[input.BidderID].DisplayName
	s.bids = append(s.bids, domain.Bid{
		ID:                 bidID,
		AuctionID:          a.ID,
		BidderID:           input.BidderID,
		BidderDisplayName:  bidderName,
		AmountCents:        input.AmountCents,
		IdempotencyKey:     input.IdempotencyKey,
		Status:             domain.BidStatusAccepted,
		TriggeredExtension: extended,
		CreatedAt:          now,
	})

	a.CurrentPriceCents = input.AmountCents
	a.CurrentHighBidID = &bidID
	a.CurrentHighBidderID = &input.BidderID
	a.CurrentHighBidderName = bidderName
	a.BidCount++
	a.EndsAt = newEndsAt
	a.ExtensionCount = newExtCount
	a.Version++
	a.UpdatedAt = now
	s.auctions[a.ID] = a

	nextMin, err := domain.CheckedAddInt64(input.AmountCents, a.MinIncrementCents)
	if err != nil {
		return domain.PlaceBidResult{}, fmt.Errorf("%w: next minimum bid overflow", err)
	}
	bidPayload, _ := json.Marshal(map[string]any{
		"auction_id":          a.ID.String(),
		"bid_id":              bidID.String(),
		"bidder_id":           input.BidderID.String(),
		"bidder_display_name": bidderName,
		"amount_cents":        input.AmountCents,
		"min_next_bid_cents":  nextMin,
		"bid_count":           a.BidCount,
		"ends_at":             a.EndsAt.UTC().Format(time.RFC3339Nano),
		"extended":            extended,
		"extension_count":     a.ExtensionCount,
		"version":             a.Version,
		"server_time":         now.UTC().Format(time.RFC3339Nano),
	})
	s.appendOutbox("auction", a.ID, "bid_accepted", "bidpulse:auction:"+a.ID.String(), bidPayload, input.TraceID)

	if extended {
		extPayload, _ := json.Marshal(map[string]any{
			"auction_id":          a.ID.String(),
			"trigger_bid_id":      bidID.String(),
			"previous_ends_at":    a.EndsAt.Add(-time.Duration(a.AntiSnipeExtendSeconds) * time.Second).UTC().Format(time.RFC3339Nano),
			"new_ends_at":         a.EndsAt.UTC().Format(time.RFC3339Nano),
			"extended_by_seconds": a.AntiSnipeExtendSeconds,
			"extension_count":     a.ExtensionCount,
			"max_extensions":      a.MaxExtensions,
			"version":             a.Version,
			"server_time":         now.UTC().Format(time.RFC3339Nano),
		})
		s.appendOutbox("auction", a.ID, "auction_extended", "bidpulse:auction:"+a.ID.String(), extPayload, input.TraceID)
	}

	lobbyPayload, _ := json.Marshal(map[string]any{
		"auction_id":          a.ID.String(),
		"status":              a.Status,
		"current_price_cents": a.CurrentPriceCents,
		"bid_count":           a.BidCount,
		"ends_at":             a.EndsAt.UTC().Format(time.RFC3339Nano),
		"version":             a.Version,
	})
	s.appendOutbox("auction", a.ID, "auction_status_changed", "bidpulse:lobby", lobbyPayload, input.TraceID)

	if prevBidderID != nil {
		s.appendUserNotification(*prevBidderID, a.ID, domain.NotificationOutbid,
			fmt.Sprintf("Outbid on %s", a.Title),
			fmt.Sprintf("You were outbid at %d cents. %d cents escrow was released back to your available balance.", input.AmountCents, releasedEscrow),
			map[string]any{"escrow_released_cents": releasedEscrow, "new_price_cents": input.AmountCents},
			"outbid:"+bidID.String(), input.TraceID, now,
		)
	}

	res := domain.PlaceBidResult{
		Accepted:             true,
		RejectionReason:      bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_UNSPECIFIED,
		Message:              "bid accepted",
		BidID:                bidID,
		AuctionID:            a.ID,
		AmountCents:          input.AmountCents,
		CurrentPriceCents:    a.CurrentPriceCents,
		MinNextBidCents:      nextMin,
		BidCount:             a.BidCount,
		EndsAt:               a.EndsAt,
		Extended:             extended,
		ExtensionCount:       a.ExtensionCount,
		PreviousHighBidderID: prevBidderID,
		ReleasedEscrowCents:  releasedEscrow,
		Version:              a.Version,
		ServerTime:           now,
	}
	s.saveIdempotency("place_bid", input.BidderID, input.IdempotencyKey, reqHash, res)
	return res, nil
}

func (s *Store) SettleAuctionTx(_ context.Context, auctionID uuid.UUID, idempotencyKey, traceID string) (domain.SettleAuctionResult, error) {
	if err := domain.ValidateIdempotencyKey(idempotencyKey); err != nil {
		return domain.SettleAuctionResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowUTC()
	reqHash := domain.CanonicalRequestHash("settle", auctionID.String())
	if cached, ok, err := s.checkIdempotency("settle_auction", auctionID, idempotencyKey, reqHash); err != nil {
		return domain.SettleAuctionResult{}, err
	} else if ok {
		var res domain.SettleAuctionResult
		_ = json.Unmarshal(cached, &res)
		return res, nil
	}

	a, ok := s.auctions[auctionID]
	if !ok || a.DeletedAt != nil {
		return domain.SettleAuctionResult{}, domain.ErrNotFound
	}
	if a.Status == domain.AuctionStatusSettled || a.Status == domain.AuctionStatusNoBids || a.Status == domain.AuctionStatusCancelled {
		settledAt := now
		if a.SettledAt != nil {
			settledAt = *a.SettledAt
		}
		res := domain.SettleAuctionResult{
			AuctionID:         a.ID,
			Status:            a.Status,
			WinnerID:          a.CurrentHighBidderID,
			WinnerDisplayName: a.CurrentHighBidderName,
			FinalPriceCents:   a.CurrentPriceCents,
			TotalBids:         a.BidCount,
			SettledAt:         settledAt,
			Version:           a.Version,
		}
		s.saveIdempotency("settle_auction", auctionID, idempotencyKey, reqHash, res)
		return res, nil
	}
	if a.Status != domain.AuctionStatusActive {
		return domain.SettleAuctionResult{}, fmt.Errorf("%w: cannot settle status %s", domain.ErrAuctionNotActive, a.Status)
	}
	if now.Before(a.EndsAt) {
		return domain.SettleAuctionResult{}, fmt.Errorf("%w: auction has not ended yet", domain.ErrConflict)
	}

	a.Version++
	a.SettledAt = &now
	a.UpdatedAt = now

	if a.CurrentHighBidderID == nil || a.BidCount == 0 {
		a.Status = domain.AuctionStatusNoBids
		s.auctions[a.ID] = a
		payload, _ := json.Marshal(map[string]any{
			"auction_id": a.ID.String(), "status": a.Status, "winner_id": nil, "winner_display_name": nil,
			"final_price_cents": 0, "total_bids": 0, "settled_at": now.UTC().Format(time.RFC3339Nano), "version": a.Version,
		})
		s.appendOutbox("auction", a.ID, "auction_settled", "bidpulse:auction:"+a.ID.String(), payload, traceID)
		res := domain.SettleAuctionResult{AuctionID: a.ID, Status: a.Status, SettledAt: now, Version: a.Version}
		s.saveIdempotency("settle_auction", auctionID, idempotencyKey, reqHash, res)
		return res, nil
	}

	if a.ReservePriceCents != nil && a.CurrentPriceCents < *a.ReservePriceCents {
		highBidderID := *a.CurrentHighBidderID
		lockedAmount := a.CurrentPriceCents
		highW := s.wallets[highBidderID]
		newAvail, err := domain.CheckedAddInt64(highW.AvailableCents, lockedAmount)
		if err != nil {
			return domain.SettleAuctionResult{}, fmt.Errorf("%w: wallet balance overflow", err)
		}
		highW.AvailableCents = newAvail
		highW.LockedCents -= lockedAmount
		highW.Version++
		highW.UpdatedAt = now
		s.wallets[highBidderID] = highW
		s.appendLedger(highBidderID, &a.ID, a.CurrentHighBidID, domain.LedgerEscrowRelease, lockedAmount, -lockedAmount, highW.AvailableCents, highW.LockedCents, "settle_reserve_release:"+a.ID.String(), now)

		for i := range s.bids {
			if s.bids[i].AuctionID == a.ID {
				s.bids[i].Status = domain.BidStatusLost
			}
		}

		a.Status = domain.AuctionStatusNoBids
		s.auctions[a.ID] = a
		payload, _ := json.Marshal(map[string]any{
			"auction_id": a.ID.String(), "status": a.Status, "winner_id": nil, "winner_display_name": nil,
			"final_price_cents": 0, "total_bids": a.BidCount, "settled_at": now.UTC().Format(time.RFC3339Nano), "version": a.Version,
		})
		s.appendOutbox("auction", a.ID, "auction_settled", "bidpulse:auction:"+a.ID.String(), payload, traceID)
		res := domain.SettleAuctionResult{AuctionID: a.ID, Status: a.Status, TotalBids: a.BidCount, SettledAt: now, Version: a.Version}
		s.saveIdempotency("settle_auction", auctionID, idempotencyKey, reqHash, res)
		return res, nil
	}

	winnerID := *a.CurrentHighBidderID
	finalPrice := a.CurrentPriceCents
	winnerW := s.wallets[winnerID]
	winnerW.LockedCents -= finalPrice
	winnerW.Version++
	winnerW.UpdatedAt = now
	s.wallets[winnerID] = winnerW
	s.appendLedger(winnerID, &a.ID, a.CurrentHighBidID, domain.LedgerEscrowCapture, 0, -finalPrice, winnerW.AvailableCents, winnerW.LockedCents, "settle_capture:"+a.ID.String(), now)

	sellerW := s.wallets[a.SellerID]
	newSellerAvail, err := domain.CheckedAddInt64(sellerW.AvailableCents, finalPrice)
	if err != nil {
		return domain.SettleAuctionResult{}, fmt.Errorf("%w: seller wallet balance overflow", err)
	}
	sellerW.AvailableCents = newSellerAvail
	sellerW.Version++
	sellerW.UpdatedAt = now
	s.wallets[a.SellerID] = sellerW
	s.appendLedger(a.SellerID, &a.ID, a.CurrentHighBidID, domain.LedgerDeposit, finalPrice, 0, sellerW.AvailableCents, sellerW.LockedCents, "settle_proceeds:"+a.ID.String(), now)

	losersSeen := make(map[uuid.UUID]struct{})
	for i := range s.bids {
		if s.bids[i].AuctionID != a.ID {
			continue
		}
		if a.CurrentHighBidID != nil && s.bids[i].ID == *a.CurrentHighBidID {
			s.bids[i].Status = domain.BidStatusWon
		} else {
			s.bids[i].Status = domain.BidStatusLost
		}
		if s.bids[i].BidderID != winnerID {
			losersSeen[s.bids[i].BidderID] = struct{}{}
		}
	}

	a.Status = domain.AuctionStatusSettled
	s.auctions[a.ID] = a

	s.appendUserNotification(winnerID, a.ID, domain.NotificationAuctionWon,
		fmt.Sprintf("You won %s!", a.Title),
		fmt.Sprintf("Congratulations! You won %s for %d cents.", a.Title, finalPrice),
		map[string]any{"final_price_cents": finalPrice},
		"won:"+a.ID.String()+":"+winnerID.String(), traceID, now,
	)
	for loserID := range losersSeen {
		s.appendUserNotification(loserID, a.ID, domain.NotificationAuctionLost,
			fmt.Sprintf("Auction ended: %s", a.Title),
			fmt.Sprintf("%s closed at %d cents.", a.Title, finalPrice),
			map[string]any{"final_price_cents": finalPrice},
			"lost:"+a.ID.String()+":"+loserID.String(), traceID, now,
		)
	}

	settledPayload, _ := json.Marshal(map[string]any{
		"auction_id": a.ID.String(), "status": a.Status, "winner_id": winnerID.String(), "winner_display_name": a.CurrentHighBidderName,
		"final_price_cents": finalPrice, "total_bids": a.BidCount, "settled_at": now.UTC().Format(time.RFC3339Nano), "version": a.Version,
	})
	s.appendOutbox("auction", a.ID, "auction_settled", "bidpulse:auction:"+a.ID.String(), settledPayload, traceID)
	s.appendAudit(nil, "system", "auction.settle", "auction", &a.ID, map[string]any{"winner_id": winnerID.String(), "final_price_cents": finalPrice}, traceID, "")

	res := domain.SettleAuctionResult{
		AuctionID:         a.ID,
		Status:            a.Status,
		WinnerID:          &winnerID,
		WinnerDisplayName: a.CurrentHighBidderName,
		FinalPriceCents:   finalPrice,
		TotalBids:         a.BidCount,
		ActiveBidderCount: int32(len(losersSeen) + 1),
		SettledAt:         now,
		Version:           a.Version,
	}
	s.saveIdempotency("settle_auction", auctionID, idempotencyKey, reqHash, res)
	return res, nil
}

func (s *Store) NotifyEndingSoonTx(_ context.Context, auctionID uuid.UUID, secondsRemaining int32, traceID string) (domain.NotifyEndingSoonResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.auctions[auctionID]
	if !ok || a.DeletedAt != nil {
		return domain.NotifyEndingSoonResult{}, domain.ErrNotFound
	}
	if a.Status != domain.AuctionStatusActive {
		return domain.NotifyEndingSoonResult{}, domain.ErrAuctionNotActive
	}
	if a.EndingSoonNotifiedAt != nil {
		return domain.NotifyEndingSoonResult{AuctionID: auctionID, AlreadyNotified: true}, nil
	}
	now := s.nowUTC()
	a.EndingSoonNotifiedAt = &now
	s.auctions[auctionID] = a

	seen := make(map[uuid.UUID]struct{})
	var count int32
	for _, b := range s.bids {
		if b.AuctionID != auctionID {
			continue
		}
		if _, dup := seen[b.BidderID]; dup {
			continue
		}
		seen[b.BidderID] = struct{}{}
		s.appendUserNotification(b.BidderID, auctionID, domain.NotificationAuctionEndingSoon,
			fmt.Sprintf("Ending soon: %s", a.Title),
			fmt.Sprintf("Only %ds left on %s (current price %d cents).", secondsRemaining, a.Title, a.CurrentPriceCents),
			map[string]any{"seconds_remaining": secondsRemaining, "new_price_cents": a.CurrentPriceCents},
			"ending_soon:"+auctionID.String()+":"+b.BidderID.String(), traceID, now,
		)
		count++
	}
	return domain.NotifyEndingSoonResult{AuctionID: auctionID, NotifiedCount: count}, nil
}

func (s *Store) CancelAuctionTx(_ context.Context, auctionID, actorID uuid.UUID, actorRole, idempotencyKey, requestID, ipAddress string) (domain.Auction, error) {
	if err := domain.ValidateIdempotencyKey(idempotencyKey); err != nil {
		return domain.Auction{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	reqHash := domain.CanonicalRequestHash("cancel", auctionID.String(), actorID.String())
	if cached, ok, err := s.checkIdempotency("cancel_auction", actorID, idempotencyKey, reqHash); err != nil {
		return domain.Auction{}, err
	} else if ok {
		var a domain.Auction
		_ = json.Unmarshal(cached, &a)
		return a, nil
	}

	a, ok := s.auctions[auctionID]
	if !ok || a.DeletedAt != nil {
		return domain.Auction{}, domain.ErrNotFound
	}
	if a.Status == domain.AuctionStatusSettled || a.Status == domain.AuctionStatusNoBids || a.Status == domain.AuctionStatusCancelled {
		return domain.Auction{}, fmt.Errorf("%w: auction already finalized", domain.ErrConflict)
	}
	if a.CurrentHighBidderID != nil {
		w := s.wallets[*a.CurrentHighBidderID]
		rel := a.CurrentPriceCents
		w.AvailableCents += rel
		w.LockedCents -= rel
		w.Version++
		w.UpdatedAt = now
		s.wallets[*a.CurrentHighBidderID] = w
		s.appendLedger(*a.CurrentHighBidderID, &a.ID, a.CurrentHighBidID, domain.LedgerEscrowRelease, rel, -rel, w.AvailableCents, w.LockedCents, "cancel_release:"+a.ID.String(), now)
	}
	a.Status = domain.AuctionStatusCancelled
	a.SettledAt = &now
	a.Version++
	a.UpdatedAt = now
	s.auctions[a.ID] = a

	payload, _ := json.Marshal(map[string]any{
		"auction_id": a.ID.String(), "status": a.Status, "winner_id": nil, "winner_display_name": nil,
		"final_price_cents": 0, "total_bids": a.BidCount, "settled_at": now.UTC().Format(time.RFC3339Nano), "version": a.Version,
	})
	s.appendOutbox("auction", a.ID, "auction_settled", "bidpulse:auction:"+a.ID.String(), payload, requestID)
	s.appendAudit(&actorID, actorRole, "auction.cancel", "auction", &a.ID, map[string]any{"previous_price_cents": a.CurrentPriceCents}, requestID, ipAddress)
	s.saveIdempotency("cancel_auction", actorID, idempotencyKey, reqHash, a)
	return a, nil
}

func (s *Store) ListByUser(_ context.Context, userID uuid.UUID, unreadOnly bool, limit int) ([]domain.Notification, int32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var unread int32
	var list []domain.Notification
	for i := len(s.notifications) - 1; i >= 0; i-- {
		n := s.notifications[i]
		if n.UserID != userID {
			continue
		}
		if n.ReadAt == nil {
			unread++
		}
		if unreadOnly && n.ReadAt != nil {
			continue
		}
		if len(list) < limit {
			list = append(list, n)
		}
	}
	return list, unread, nil
}

func (s *Store) MarkRead(_ context.Context, userID, notificationID uuid.UUID) (domain.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	for i := range s.notifications {
		if s.notifications[i].ID == notificationID && s.notifications[i].UserID == userID {
			if s.notifications[i].ReadAt == nil {
				s.notifications[i].ReadAt = &now
			}
			return s.notifications[i], nil
		}
	}
	return domain.Notification{}, domain.ErrNotFound
}

func (s *Store) MarkAllRead(_ context.Context, userID uuid.UUID) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	var updated int64
	for i := range s.notifications {
		if s.notifications[i].UserID == userID && s.notifications[i].ReadAt == nil {
			s.notifications[i].ReadAt = &now
			updated++
		}
	}
	return updated, nil
}

func (s *Store) GetPreferences(_ context.Context, userID uuid.UUID) (domain.NotificationPreferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.preferences[userID]
	if !ok {
		return domain.NotificationPreferences{}, domain.ErrNotFound
	}
	return p, nil
}

func (s *Store) UpdatePreferences(_ context.Context, userID uuid.UUID, emailEnabled *bool, webhookURL *string, clearWebhook bool, encryptedSecret []byte) (domain.NotificationPreferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.preferences[userID]
	if !ok {
		return domain.NotificationPreferences{}, domain.ErrNotFound
	}
	if emailEnabled != nil {
		p.EmailEnabled = *emailEnabled
	}
	if clearWebhook {
		p.WebhookURL = nil
		p.WebhookSecretEncrypted = nil
	} else {
		if webhookURL != nil {
			p.WebhookURL = webhookURL
		}
		if len(encryptedSecret) > 0 {
			p.WebhookSecretEncrypted = encryptedSecret
		}
	}
	p.UpdatedAt = s.nowUTC()
	s.preferences[userID] = p
	return p, nil
}

func (s *Store) ClaimPendingBatch(_ context.Context, limit int, leaseDuration time.Duration) ([]domain.OutboxEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	leaseUntil := now.Add(leaseDuration)
	var claimed []domain.OutboxEvent
	for i := range s.outbox {
		e := &s.outbox[i]
		readyPending := e.Status == domain.OutboxPending && !e.NextAttemptAt.After(now)
		expiredLease := e.Status == domain.OutboxProcessing && e.LockedUntil != nil && !e.LockedUntil.After(now)
		if readyPending || expiredLease {
			e.Status = domain.OutboxProcessing
			e.LockedUntil = &leaseUntil
			claimed = append(claimed, *e)
			if len(claimed) >= limit {
				break
			}
		}
	}
	return claimed, nil
}

func (s *Store) MarkPublished(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	for i := range s.outbox {
		if s.outbox[i].ID == id {
			s.outbox[i].Status = domain.OutboxPublished
			s.outbox[i].LockedUntil = nil
			s.outbox[i].PublishedAt = &now
			break
		}
	}
	return nil
}

func (s *Store) MarkFailed(_ context.Context, id int64, errMsg string, nextAttempt time.Time, deadLetter bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.outbox {
		if s.outbox[i].ID == id {
			s.outbox[i].AttemptCount++
			s.outbox[i].LastError = errMsg
			s.outbox[i].LockedUntil = nil
			s.outbox[i].NextAttemptAt = nextAttempt
			if deadLetter {
				s.outbox[i].Status = domain.OutboxDeadLetter
			} else {
				s.outbox[i].Status = domain.OutboxPending
			}
			break
		}
	}
	return nil
}

func (s *Store) CountPending(_ context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c int64
	for _, e := range s.outbox {
		if e.Status == domain.OutboxPending || e.Status == domain.OutboxProcessing {
			c++
		}
	}
	return c, nil
}

func (s *Store) ClaimPendingDeliveries(_ context.Context, limit int) ([]domain.NotificationDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	var out []domain.NotificationDelivery
	for i := range s.deliveries {
		d := &s.deliveries[i]
		ready := (d.Status == domain.DeliveryPending || d.Status == domain.DeliveryFailed || d.Status == domain.DeliveryProcessing) &&
			!d.NextAttemptAt.After(now)
		if (d.Channel == domain.ChannelEmail || d.Channel == domain.ChannelWebhook) && ready {
			d.Status = domain.DeliveryProcessing
			d.NextAttemptAt = now.Add(30 * time.Second)
			out = append(out, *d)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (s *Store) MarkDeliverySucceeded(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	for i := range s.deliveries {
		if s.deliveries[i].ID == id {
			s.deliveries[i].Status = domain.DeliveryDelivered
			s.deliveries[i].DeliveredAt = &now
			s.deliveries[i].LastError = ""
			break
		}
	}
	return nil
}

func (s *Store) MarkDeliveryFailed(_ context.Context, id uuid.UUID, errMsg string, nextAttempt time.Time, deadLetter bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.deliveries {
		if s.deliveries[i].ID == id {
			s.deliveries[i].AttemptCount++
			s.deliveries[i].LastError = errMsg
			s.deliveries[i].NextAttemptAt = nextAttempt
			if deadLetter {
				s.deliveries[i].Status = domain.DeliveryDeadLetter
			} else {
				s.deliveries[i].Status = domain.DeliveryFailed
			}
			break
		}
	}
	return nil
}

func (s *Store) Record(_ context.Context, entry domain.AuditLog) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry.ID = s.nextAuditID
	s.nextAuditID++
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = s.nowUTC()
	}
	s.auditLogs = append(s.auditLogs, entry)
	return nil
}

func (s *Store) ListRecent(_ context.Context, limit int) ([]domain.AuditLog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []domain.AuditLog
	for i := len(s.auditLogs) - 1; i >= 0; i-- {
		out = append(out, s.auditLogs[i])
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// SnapshotOutbox is a test helper to inspect outbox rows safely.
func (s *Store) SnapshotOutbox() []domain.OutboxEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]domain.OutboxEvent, len(s.outbox))
	copy(cp, s.outbox)
	return cp
}

func (s *Store) appendLedger(userID uuid.UUID, auctionID, bidID *uuid.UUID, entryType domain.LedgerEntryType, dAvail, dLocked, availAfter, lockedAfter int64, key string, now time.Time) {
	s.ledgerKeys[key] = struct{}{}
	s.ledger = append(s.ledger, domain.WalletLedgerEntry{
		ID:                    uuid.New(),
		UserID:                userID,
		AuctionID:             auctionID,
		BidID:                 bidID,
		EntryType:             entryType,
		DeltaAvailableCents:   dAvail,
		DeltaLockedCents:      dLocked,
		BalanceAvailableAfter: availAfter,
		BalanceLockedAfter:    lockedAfter,
		IdempotencyKey:        key,
		CreatedAt:             now,
	})
}

func (s *Store) appendOutbox(aggType string, aggID uuid.UUID, eventType, routingKey string, payload []byte, traceID string) {
	now := s.nowUTC()
	s.outbox = append(s.outbox, domain.OutboxEvent{
		ID:            s.nextOutboxID,
		EventID:       uuid.New(),
		AggregateType: aggType,
		AggregateID:   aggID,
		EventType:     eventType,
		RoutingKey:    routingKey,
		Payload:       payload,
		TraceID:       traceID,
		Status:        domain.OutboxPending,
		MaxAttempts:   10,
		NextAttemptAt: now,
		CreatedAt:     now,
	})
	s.nextOutboxID++
}

func (s *Store) appendUserNotification(userID, auctionID uuid.UUID, nType domain.NotificationType, title, body string, metadata map[string]any, dedupeKey, traceID string, now time.Time) {
	if _, dup := s.notifDedupe[dedupeKey]; dup {
		return
	}
	s.notifDedupe[dedupeKey] = struct{}{}
	metaBytes, _ := json.Marshal(metadata)
	n := domain.Notification{
		ID:        uuid.New(),
		UserID:    userID,
		AuctionID: auctionID,
		Type:      nType,
		Title:     title,
		Body:      body,
		Metadata:  metaBytes,
		DedupeKey: dedupeKey,
		CreatedAt: now,
	}
	s.notifications = append(s.notifications, n)

	var unread int32
	for _, existing := range s.notifications {
		if existing.UserID == userID && existing.ReadAt == nil {
			unread++
		}
	}

	s.deliveries = append(s.deliveries, domain.NotificationDelivery{
		ID:             uuid.New(),
		NotificationID: n.ID,
		Channel:        domain.ChannelInApp,
		Destination:    userID.String(),
		Status:         domain.DeliveryDelivered,
		DeliveredAt:    &now,
		CreatedAt:      now,
	})

	u := s.usersByID[userID]
	p := s.preferences[userID]
	if p.EmailEnabled && u.Email != "" {
		s.deliveries = append(s.deliveries, domain.NotificationDelivery{
			ID:               uuid.New(),
			NotificationID:   n.ID,
			Channel:          domain.ChannelEmail,
			Destination:      u.Email,
			Status:           domain.DeliveryPending,
			MaxAttempts:      8,
			NextAttemptAt:    now,
			CreatedAt:        now,
			NotificationType: nType,
			Title:            title,
			Body:             body,
			Metadata:         metaBytes,
		})
	}
	if p.WebhookURL != nil && *p.WebhookURL != "" {
		s.deliveries = append(s.deliveries, domain.NotificationDelivery{
			ID:               uuid.New(),
			NotificationID:   n.ID,
			Channel:          domain.ChannelWebhook,
			Destination:      *p.WebhookURL,
			Status:           domain.DeliveryPending,
			MaxAttempts:      8,
			NextAttemptAt:    now,
			CreatedAt:        now,
			NotificationType: nType,
			Title:            title,
			Body:             body,
			Metadata:         metaBytes,
			WebhookSecret:    p.WebhookSecretEncrypted,
		})
	}

	wsPayload, _ := json.Marshal(map[string]any{
		"notification_id": n.ID.String(),
		"type":            nType,
		"auction_id":      auctionID.String(),
		"title":           title,
		"body":            body,
		"metadata":        metadata,
		"unread_count":    unread,
		"read_at":         nil,
		"created_at":      now.UTC().Format(time.RFC3339Nano),
	})
	s.appendOutbox("notification", n.ID, "user_notification", "bidpulse:user:"+userID.String(), wsPayload, traceID)
}

func (s *Store) checkIdempotency(scope string, actorID uuid.UUID, key string, reqHash []byte) ([]byte, bool, error) {
	k := scope + ":" + actorID.String() + ":" + key
	rec, ok := s.idempotency[k]
	if !ok {
		return nil, false, nil
	}
	if !bytes.Equal(rec.requestHash, reqHash) {
		return nil, false, domain.ErrIdempotencyConflict
	}
	if rec.status == "COMPLETED" {
		return rec.payload, true, nil
	}
	return nil, false, domain.ErrConflict
}

func (s *Store) saveIdempotency(scope string, actorID uuid.UUID, key string, reqHash []byte, val any) {
	raw, _ := json.Marshal(val)
	k := scope + ":" + actorID.String() + ":" + key
	s.idempotency[k] = idempotencyRecord{
		requestHash: reqHash,
		status:      "COMPLETED",
		payload:     raw,
	}
}

func (s *Store) appendAudit(actorID *uuid.UUID, actorRole, action, resourceType string, resourceID *uuid.UUID, metadata map[string]any, requestID, ipAddress string) {
	metaBytes, _ := json.Marshal(metadata)
	if len(metaBytes) == 0 {
		metaBytes = []byte(`{}`)
	}
	s.auditLogs = append(s.auditLogs, domain.AuditLog{
		ID:           s.nextAuditID,
		ActorID:      actorID,
		ActorRole:    actorRole,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Metadata:     metaBytes,
		RequestID:    requestID,
		IPAddress:    ipAddress,
		CreatedAt:    s.nowUTC(),
	})
	s.nextAuditID++
}

func (s *Store) PurgeExpiredAuctionsTx(_ context.Context, olderThan time.Duration, limit int) ([]domain.PurgedAuction, error) {
	if olderThan <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowUTC()
	cutoff := now.Add(-olderThan)

	var expired []*domain.Auction
	for _, a := range s.auctions {
		if a.DeletedAt != nil || a.CreatedAt.After(cutoff) {
			continue
		}
		copyA := a
		expired = append(expired, &copyA)
	}
	sort.Slice(expired, func(i, j int) bool {
		return expired[i].CreatedAt.Before(expired[j].CreatedAt)
	})
	if len(expired) > limit {
		expired = expired[:limit]
	}

	purged := make([]domain.PurgedAuction, 0, len(expired))
	for _, a := range expired {
		var released int64
		prevStatus := a.Status
		terminal := prevStatus == domain.AuctionStatusSettled ||
			prevStatus == domain.AuctionStatusNoBids ||
			prevStatus == domain.AuctionStatusCancelled
		if !terminal && a.CurrentHighBidderID != nil && a.CurrentPriceCents > 0 {
			w := s.wallets[*a.CurrentHighBidderID]
			availAfter, err := domain.CheckedAddInt64(w.AvailableCents, a.CurrentPriceCents)
			if err != nil {
				return nil, err
			}
			w.AvailableCents = availAfter
			w.LockedCents -= a.CurrentPriceCents
			w.Version++
			w.UpdatedAt = now
			s.wallets[*a.CurrentHighBidderID] = w
			s.appendLedger(*a.CurrentHighBidderID, &a.ID, a.CurrentHighBidID, domain.LedgerEscrowRelease, a.CurrentPriceCents, -a.CurrentPriceCents, w.AvailableCents, w.LockedCents, "purge_release:"+a.ID.String(), now)
			released = a.CurrentPriceCents

			for i := range s.bids {
				if s.bids[i].AuctionID == a.ID && s.bids[i].Status == domain.BidStatusAccepted {
					s.bids[i].Status = domain.BidStatusLost
				}
			}
		}

		if !terminal {
			a.Status = domain.AuctionStatusCancelled
		}
		a.Title = "[Removed]"
		a.Description = ""
		deletedAt := now
		a.DeletedAt = &deletedAt
		a.Version++
		a.UpdatedAt = now
		s.auctions[a.ID] = *a

		for i := range s.notifications {
			if s.notifications[i].AuctionID == a.ID {
				s.notifications[i].Title = "Auction removed"
				s.notifications[i].Body = "This auction was removed after the retention window."
			}
		}

		payload, _ := json.Marshal(map[string]any{
			"auction_id": a.ID.String(),
			"status":     a.Status,
			"reason":     "retention_expired",
			"version":    a.Version,
		})
		s.appendOutbox("auction", a.ID, "auction_deleted", "bidpulse:auction:"+a.ID.String(), payload, "")
		s.appendOutbox("auction", a.ID, "auction_deleted", "bidpulse:lobby", payload, "")
		s.appendAudit(nil, "system", "auction.auto_purge", "auction", &a.ID, map[string]any{
			"previous_status":       prevStatus,
			"released_escrow_cents": released,
		}, "", "")

		purged = append(purged, domain.PurgedAuction{
			ID:                  a.ID,
			Version:             a.Version,
			PreviousStatus:      prevStatus,
			ReleasedEscrowCents: released,
		})
	}
	return purged, nil
}
