package repository

import (
	"context"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
)

type UserRepository interface {
	CreateWithWallet(ctx context.Context, user domain.User, currency string, initialAvailableCents int64) (domain.User, error)
	GetByEmail(ctx context.Context, email string) (domain.User, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (domain.User, error)
	CreateSession(ctx context.Context, session domain.UserSession) error
	GetSessionByTokenHash(ctx context.Context, tokenHash []byte) (domain.UserSession, domain.User, error)
	RevokeAllUserSessions(ctx context.Context, userID uuid.UUID) error
}

type WalletRepository interface {
	GetByUserID(ctx context.Context, userID uuid.UUID) (domain.Wallet, error)
	ListLedger(ctx context.Context, userID uuid.UUID, limit int) ([]domain.WalletLedgerEntry, error)
	Deposit(ctx context.Context, userID uuid.UUID, amountCents int64, idempotencyKey string) (domain.Wallet, error)
}

type AuctionRepository interface {
	Create(ctx context.Context, input domain.CreateAuctionInput) (domain.Auction, error)
	GetAuctionByID(ctx context.Context, auctionID uuid.UUID) (domain.Auction, error)
	List(ctx context.Context, statusFilter *domain.AuctionStatus, limit int) ([]domain.Auction, error)
	ListActive(ctx context.Context, limit int) ([]domain.Auction, error)
	ListBids(ctx context.Context, auctionID uuid.UUID, limit int) ([]domain.Bid, error)
}

type BiddingEngine interface {
	PlaceBidTx(ctx context.Context, input domain.PlaceBidInput) (domain.PlaceBidResult, error)
	SettleAuctionTx(ctx context.Context, auctionID uuid.UUID, idempotencyKey, traceID string) (domain.SettleAuctionResult, error)
	NotifyEndingSoonTx(ctx context.Context, auctionID uuid.UUID, secondsRemaining int32, traceID string) (domain.NotifyEndingSoonResult, error)
	CancelAuctionTx(ctx context.Context, auctionID, actorID uuid.UUID, actorRole, idempotencyKey, requestID, ipAddress string) (domain.Auction, error)
	PurgeExpiredAuctionsTx(ctx context.Context, olderThan time.Duration, limit int) ([]domain.PurgedAuction, error)
}

type NotificationRepository interface {
	ListByUser(ctx context.Context, userID uuid.UUID, unreadOnly bool, limit int) ([]domain.Notification, int32, error)
	MarkRead(ctx context.Context, userID, notificationID uuid.UUID) (domain.Notification, error)
	MarkAllRead(ctx context.Context, userID uuid.UUID) (int64, error)
	GetPreferences(ctx context.Context, userID uuid.UUID) (domain.NotificationPreferences, error)
	UpdatePreferences(ctx context.Context, userID uuid.UUID, emailEnabled *bool, webhookURL *string, clearWebhook bool, encryptedSecret []byte) (domain.NotificationPreferences, error)
}

type OutboxRepository interface {
	ClaimPendingBatch(ctx context.Context, limit int, leaseDuration time.Duration) ([]domain.OutboxEvent, error)
	MarkPublished(ctx context.Context, id int64) error
	MarkFailed(ctx context.Context, id int64, errMsg string, nextAttempt time.Time, deadLetter bool) error
	CountPending(ctx context.Context) (int64, error)
	ClaimPendingDeliveries(ctx context.Context, limit int) ([]domain.NotificationDelivery, error)
	MarkDeliverySucceeded(ctx context.Context, id uuid.UUID) error
	MarkDeliveryFailed(ctx context.Context, id uuid.UUID, errMsg string, nextAttempt time.Time, deadLetter bool) error
}

type AuditRepository interface {
	Record(ctx context.Context, entry domain.AuditLog) error
	ListRecent(ctx context.Context, limit int) ([]domain.AuditLog, error)
}

type Pinger interface {
	Ping(ctx context.Context) error
}
