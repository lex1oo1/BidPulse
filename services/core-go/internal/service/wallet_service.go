package service

import (
	"context"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
	"github.com/google/uuid"
)

type WalletService struct {
	wallets repository.WalletRepository
}

func NewWalletService(wallets repository.WalletRepository) *WalletService {
	return &WalletService{wallets: wallets}
}

func (s *WalletService) GetWallet(ctx context.Context, userID uuid.UUID) (domain.Wallet, error) {
	return s.wallets.GetByUserID(ctx, userID)
}

func (s *WalletService) ListLedger(ctx context.Context, userID uuid.UUID, limit int) ([]domain.WalletLedgerEntry, error) {
	return s.wallets.ListLedger(ctx, userID, limit)
}

func (s *WalletService) Deposit(ctx context.Context, userID uuid.UUID, amountCents int64, idempotencyKey string) (domain.Wallet, error) {
	if err := domain.ValidateAmountCents(amountCents); err != nil {
		return domain.Wallet{}, err
	}
	return s.wallets.Deposit(ctx, userID, amountCents, idempotencyKey)
}
