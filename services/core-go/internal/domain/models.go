package domain

import (
	"encoding/json"
	"net"
	"time"

	bidpulsev1 "github.com/bidpulse/bidpulse/contracts/gen/go/bidpulse/v1"
	"github.com/google/uuid"
)

type UserRole string

const (
	RoleBidder UserRole = "bidder"
	RoleAdmin  UserRole = "admin"
	RoleBot    UserRole = "bot"
)

type AuctionCondition string

const (
	ConditionForParts  AuctionCondition = "For Parts / Not Working"
	ConditionFair      AuctionCondition = "Fair"
	ConditionGood      AuctionCondition = "Good"
	ConditionExcellent AuctionCondition = "Excellent"
	ConditionMint      AuctionCondition = "Mint/ Like new"

	DefaultAuctionDescription = "No description provided"
	MaxAuctionDescriptionLen  = 200
)

type AuctionStatus string

const (
	AuctionStatusDraft     AuctionStatus = "DRAFT"
	AuctionStatusScheduled AuctionStatus = "SCHEDULED"
	AuctionStatusActive    AuctionStatus = "ACTIVE"
	AuctionStatusSettling  AuctionStatus = "SETTLING"
	AuctionStatusSettled   AuctionStatus = "SETTLED"
	AuctionStatusNoBids    AuctionStatus = "NO_BIDS"
	AuctionStatusCancelled AuctionStatus = "CANCELLED"
)

type BidStatus string

const (
	BidStatusAccepted BidStatus = "ACCEPTED"
	BidStatusOutbid   BidStatus = "OUTBID"
	BidStatusWon      BidStatus = "WON"
	BidStatusLost     BidStatus = "LOST"
)

type LedgerEntryType string

const (
	LedgerDeposit       LedgerEntryType = "DEPOSIT"
	LedgerEscrowLock    LedgerEntryType = "ESCROW_LOCK"
	LedgerEscrowRelease LedgerEntryType = "ESCROW_RELEASE"
	LedgerEscrowCapture LedgerEntryType = "ESCROW_CAPTURE"
	LedgerRefund        LedgerEntryType = "REFUND"
	LedgerAdminAdjust   LedgerEntryType = "ADMIN_ADJUST"
)

type NotificationType string

const (
	NotificationOutbid            NotificationType = "OUTBID"
	NotificationAuctionWon        NotificationType = "AUCTION_WON"
	NotificationAuctionLost       NotificationType = "AUCTION_LOST"
	NotificationAuctionEndingSoon NotificationType = "AUCTION_ENDING_SOON"
)

type DeliveryChannel string

const (
	ChannelInApp   DeliveryChannel = "IN_APP"
	ChannelEmail   DeliveryChannel = "EMAIL"
	ChannelWebhook DeliveryChannel = "WEBHOOK"
)

type DeliveryStatus string

const (
	DeliveryPending    DeliveryStatus = "PENDING"
	DeliveryProcessing DeliveryStatus = "PROCESSING"
	DeliveryDelivered  DeliveryStatus = "DELIVERED"
	DeliveryFailed     DeliveryStatus = "FAILED"
	DeliveryDeadLetter DeliveryStatus = "DEAD_LETTER"
)

type OutboxStatus string

const (
	OutboxPending    OutboxStatus = "PENDING"
	OutboxProcessing OutboxStatus = "PROCESSING"
	OutboxPublished  OutboxStatus = "PUBLISHED"
	OutboxDeadLetter OutboxStatus = "DEAD_LETTER"
)

type User struct {
	ID           uuid.UUID
	Email        string
	DisplayName  string
	PasswordHash string
	Role         UserRole
	IsActive     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DeletedAt    *time.Time
}

type UserSession struct {
	ID            uuid.UUID
	UserID        uuid.UUID
	TokenHash     []byte
	CSRFTokenHash []byte
	IPAddress     net.IP
	UserAgent     string
	ExpiresAt     time.Time
	RevokedAt     *time.Time
	CreatedAt     time.Time
}

type Wallet struct {
	UserID         uuid.UUID
	Currency       string
	AvailableCents int64
	LockedCents    int64
	Version        int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type WalletLedgerEntry struct {
	ID                    uuid.UUID
	UserID                uuid.UUID
	AuctionID             *uuid.UUID
	BidID                 *uuid.UUID
	EntryType             LedgerEntryType
	DeltaAvailableCents   int64
	DeltaLockedCents      int64
	BalanceAvailableAfter int64
	BalanceLockedAfter    int64
	IdempotencyKey        string
	CreatedAt             time.Time
}

type Auction struct {
	ID                     uuid.UUID
	SellerID               uuid.UUID
	Title                  string
	Description            string
	Condition              AuctionCondition
	Currency               string
	StartingPriceCents     int64
	MinIncrementCents      int64
	ReservePriceCents      *int64
	CurrentPriceCents      int64
	CurrentHighBidID       *uuid.UUID
	CurrentHighBidderID    *uuid.UUID
	CurrentHighBidderName  string
	BidCount               int32
	Status                 AuctionStatus
	StartsAt               time.Time
	OriginalEndsAt         time.Time
	EndsAt                 time.Time
	AntiSnipeWindowSeconds int32
	AntiSnipeExtendSeconds int32
	MaxExtensions          int32
	ExtensionCount         int32
	EndingSoonNotifiedAt   *time.Time
	SettledAt              *time.Time
	Version                int64
	CreatedAt              time.Time
	UpdatedAt              time.Time
	DeletedAt              *time.Time
}

type PurgedAuction struct {
	ID                  uuid.UUID
	Version             int64
	PreviousStatus      AuctionStatus
	ReleasedEscrowCents int64
}

type Bid struct {
	ID                 uuid.UUID
	AuctionID          uuid.UUID
	BidderID           uuid.UUID
	BidderDisplayName  string
	AmountCents        int64
	IdempotencyKey     string
	Status             BidStatus
	TriggeredExtension bool
	CreatedAt          time.Time
}

type Notification struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	AuctionID uuid.UUID
	Type      NotificationType
	Title     string
	Body      string
	Metadata  json.RawMessage
	DedupeKey string
	ReadAt    *time.Time
	CreatedAt time.Time
}

type NotificationPreferences struct {
	UserID                 uuid.UUID
	EmailEnabled           bool
	WebhookURL             *string
	WebhookSecretEncrypted []byte
	UpdatedAt              time.Time
}

type NotificationDelivery struct {
	ID             uuid.UUID
	NotificationID uuid.UUID
	Channel        DeliveryChannel
	Destination    string
	Status         DeliveryStatus
	AttemptCount   int32
	MaxAttempts    int32
	NextAttemptAt  time.Time
	LastError      string
	DeliveredAt    *time.Time
	CreatedAt      time.Time
	// Hydrated fields for external dispatchers:
	NotificationType NotificationType
	Title            string
	Body             string
	Metadata         json.RawMessage
	WebhookSecret    []byte
}

type OutboxEvent struct {
	ID            int64
	EventID       uuid.UUID
	AggregateType string
	AggregateID   uuid.UUID
	EventType     string
	RoutingKey    string
	Payload       json.RawMessage
	TraceID       string
	Status        OutboxStatus
	AttemptCount  int32
	MaxAttempts   int32
	NextAttemptAt time.Time
	LockedUntil   *time.Time
	LastError     string
	CreatedAt     time.Time
	PublishedAt   *time.Time
}

type AuditLog struct {
	ID           int64
	ActorID      *uuid.UUID
	ActorRole    string
	Action       string
	ResourceType string
	ResourceID   *uuid.UUID
	Metadata     json.RawMessage
	RequestID    string
	IPAddress    string
	CreatedAt    time.Time
}

type PlaceBidInput struct {
	AuctionID      uuid.UUID
	BidderID       uuid.UUID
	AmountCents    int64
	IdempotencyKey string
	TraceID        string
}

type PlaceBidResult struct {
	Accepted             bool
	RejectionReason      bidpulsev1.BidRejectionReason
	Message              string
	BidID                uuid.UUID
	AuctionID            uuid.UUID
	AmountCents          int64
	CurrentPriceCents    int64
	MinNextBidCents      int64
	BidCount             int32
	EndsAt               time.Time
	Extended             bool
	ExtensionCount       int32
	PreviousHighBidderID *uuid.UUID
	ReleasedEscrowCents  int64
	Version              int64
	ServerTime           time.Time
}

type SettleAuctionResult struct {
	AuctionID         uuid.UUID
	Status            AuctionStatus
	WinnerID          *uuid.UUID
	WinnerDisplayName string
	FinalPriceCents   int64
	TotalBids         int32
	ActiveBidderCount int32
	SettledAt         time.Time
	Version           int64
}

type NotifyEndingSoonResult struct {
	AuctionID       uuid.UUID
	AlreadyNotified bool
	NotifiedCount   int32
}

type CreateAuctionInput struct {
	SellerID               uuid.UUID
	Title                  string
	Description            string
	Condition              AuctionCondition
	Currency               string
	StartingPriceCents     int64
	MinIncrementCents      int64
	ReservePriceCents      *int64
	StartsAt               time.Time
	EndsAt                 time.Time
	AntiSnipeWindowSeconds int32
	AntiSnipeExtendSeconds int32
	MaxExtensions          int32
	IdempotencyKey         string
	RequestID              string
	IPAddress              string
}
