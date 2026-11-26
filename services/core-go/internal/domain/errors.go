package domain

import (
	"errors"
	"net/http"

	bidpulsev1 "github.com/bidpulse/bidpulse/contracts/gen/go/bidpulse/v1"
)

var (
	ErrNotFound             = errors.New("resource not found")
	ErrConflict             = errors.New("resource conflict")
	ErrUnauthorized         = errors.New("unauthorized")
	ErrForbidden            = errors.New("forbidden")
	ErrInvalidInput         = errors.New("invalid input")
	ErrIdempotencyConflict  = errors.New("idempotency key conflict")
	ErrInsufficientFunds    = errors.New("insufficient available funds")
	ErrBidTooLow            = errors.New("bid below minimum next bid")
	ErrAuctionNotActive     = errors.New("auction is not active")
	ErrAuctionEnded         = errors.New("auction has already ended")
	ErrSellerCannotBid      = errors.New("seller cannot bid on own auction")
	ErrAlreadyHighestBidder = errors.New("already the highest bidder")
	ErrRateLimited          = errors.New("rate limit exceeded")
)

func RejectionReasonFromError(err error) bidpulsev1.BidRejectionReason {
	switch {
	case errors.Is(err, ErrNotFound):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_NOT_FOUND
	case errors.Is(err, ErrAuctionNotActive):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_NOT_ACTIVE
	case errors.Is(err, ErrAuctionEnded):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_ENDED
	case errors.Is(err, ErrBidTooLow):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_BID_TOO_LOW
	case errors.Is(err, ErrInsufficientFunds):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_INSUFFICIENT_FUNDS
	case errors.Is(err, ErrSellerCannotBid):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_SELLER_CANNOT_BID
	case errors.Is(err, ErrAlreadyHighestBidder):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_ALREADY_HIGHEST_BIDDER
	case errors.Is(err, ErrIdempotencyConflict):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_IDEMPOTENCY_CONFLICT
	case errors.Is(err, ErrRateLimited):
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_RATE_LIMITED
	default:
		return bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_UNSPECIFIED
	}
}

func HTTPStatusFromError(err error) (int, string, string) {
	switch {
	case errors.Is(err, ErrInvalidInput):
		return http.StatusBadRequest, "INVALID_INPUT", err.Error()
	case errors.Is(err, ErrUnauthorized):
		return http.StatusUnauthorized, "UNAUTHORIZED", "authentication required"
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden, "FORBIDDEN", "access denied"
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound, "NOT_FOUND", "resource not found"
	case errors.Is(err, ErrIdempotencyConflict):
		return http.StatusConflict, "IDEMPOTENCY_CONFLICT", "idempotency key reused with different payload"
	case errors.Is(err, ErrConflict), errors.Is(err, ErrAuctionNotActive), errors.Is(err, ErrAuctionEnded), errors.Is(err, ErrInsufficientFunds), errors.Is(err, ErrBidTooLow), errors.Is(err, ErrSellerCannotBid), errors.Is(err, ErrAlreadyHighestBidder):
		return http.StatusConflict, "CONFLICT", err.Error()
	case errors.Is(err, ErrRateLimited):
		return http.StatusTooManyRequests, "RATE_LIMITED", "too many requests"
	default:
		return http.StatusInternalServerError, "INTERNAL_ERROR", "an unexpected error occurred"
	}
}
