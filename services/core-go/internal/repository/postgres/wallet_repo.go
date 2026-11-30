package postgres

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) GetByUserID(ctx context.Context, userID uuid.UUID) (domain.Wallet, error) {
	const query = `
		SELECT user_id, currency, available_cents, locked_cents, version, created_at, updated_at
		FROM wallets
		WHERE user_id = $1`
	var w domain.Wallet
	err := s.Pool.QueryRow(ctx, query, userID).Scan(
		&w.UserID, &w.Currency, &w.AvailableCents, &w.LockedCents, &w.Version, &w.CreatedAt, &w.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Wallet{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Wallet{}, fmt.Errorf("get wallet: %w", err)
	}
	return w, nil
}

func (s *Store) ListLedger(ctx context.Context, userID uuid.UUID, limit int) ([]domain.WalletLedgerEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	const query = `
		SELECT id, user_id, auction_id, bid_id, entry_type, delta_available_cents, delta_locked_cents,
		       balance_available_after, balance_locked_after, idempotency_key, created_at
		FROM wallet_ledger
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2`
	rows, err := s.Pool.Query(ctx, query, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("list wallet ledger: %w", err)
	}
	defer rows.Close()

	entries := make([]domain.WalletLedgerEntry, 0)
	for rows.Next() {
		var e domain.WalletLedgerEntry
		if err := rows.Scan(
			&e.ID, &e.UserID, &e.AuctionID, &e.BidID, &e.EntryType,
			&e.DeltaAvailableCents, &e.DeltaLockedCents,
			&e.BalanceAvailableAfter, &e.BalanceLockedAfter,
			&e.IdempotencyKey, &e.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan wallet ledger: %w", err)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (s *Store) Deposit(ctx context.Context, userID uuid.UUID, amountCents int64, idempotencyKey string) (domain.Wallet, error) {
	if err := domain.ValidateAmountCents(amountCents); err != nil {
		return domain.Wallet{}, fmt.Errorf("%w: deposit amount invalid", err)
	}
	if err := domain.ValidateIdempotencyKey(idempotencyKey); err != nil {
		return domain.Wallet{}, err
	}

	reqHash := domain.CanonicalRequestHash(userID.String(), fmt.Sprintf("%d", amountCents))
	var updated domain.Wallet
	err := withTx(ctx, s.Pool, func(tx pgx.Tx) error {
		replayed, found, err := claimIdempotency[domain.Wallet](ctx, tx, "wallet_deposit", userID, idempotencyKey, reqHash)
		if err != nil {
			return err
		}
		if found {
			updated = replayed
			return nil
		}

		const lockWalletSQL = `
			SELECT user_id, currency, available_cents, locked_cents, version, created_at, updated_at
			FROM wallets
			WHERE user_id = $1
			FOR UPDATE`
		err = tx.QueryRow(ctx, lockWalletSQL, userID).Scan(
			&updated.UserID, &updated.Currency, &updated.AvailableCents, &updated.LockedCents, &updated.Version, &updated.CreatedAt, &updated.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock wallet deposit: %w", err)
		}

		newAvailable, err := domain.CheckedAddInt64(updated.AvailableCents, amountCents)
		if err != nil {
			return fmt.Errorf("%w: wallet balance overflow", err)
		}

		const updateWalletSQL = `
			UPDATE wallets
			SET available_cents = $2,
			    version = version + 1
			WHERE user_id = $1
			RETURNING user_id, currency, available_cents, locked_cents, version, created_at, updated_at`
		err = tx.QueryRow(ctx, updateWalletSQL, userID, newAvailable).Scan(
			&updated.UserID, &updated.Currency, &updated.AvailableCents, &updated.LockedCents, &updated.Version, &updated.CreatedAt, &updated.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("update wallet deposit: %w", err)
		}

		ledgerKey := "deposit:" + hex.EncodeToString(domain.CanonicalRequestHash(userID.String(), idempotencyKey))
		const insertLedgerSQL = `
			INSERT INTO wallet_ledger (id, user_id, entry_type, delta_available_cents, delta_locked_cents, balance_available_after, balance_locked_after, idempotency_key)
			VALUES ($1, $2, 'DEPOSIT', $3, 0, $4, $5, $6)`
		if _, err := tx.Exec(ctx, insertLedgerSQL,
			uuid.New(), userID, amountCents, updated.AvailableCents, updated.LockedCents, ledgerKey,
		); err != nil {
			return fmt.Errorf("insert deposit ledger: %w", err)
		}
		return completeIdempotency(ctx, tx, "wallet_deposit", userID, idempotencyKey, 200, updated)
	})
	if err != nil {
		return domain.Wallet{}, err
	}
	return updated, nil
}
