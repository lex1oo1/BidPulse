package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) CreateWithWallet(ctx context.Context, user domain.User, currency string, initialAvailableCents int64) (domain.User, error) {
	if user.ID == uuid.Nil {
		user.ID = uuid.New()
	}
	var created domain.User
	err := withTx(ctx, s.Pool, func(tx pgx.Tx) error {
		const insertUserSQL = `
			INSERT INTO users (id, email, display_name, password_hash, role, is_active)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id, email::text, display_name, password_hash, role, is_active, created_at, updated_at, deleted_at`
		if err := tx.QueryRow(ctx, insertUserSQL,
			user.ID, user.Email, user.DisplayName, user.PasswordHash, string(user.Role), user.IsActive,
		).Scan(
			&created.ID, &created.Email, &created.DisplayName, &created.PasswordHash,
			&created.Role, &created.IsActive, &created.CreatedAt, &created.UpdatedAt, &created.DeletedAt,
		); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: email already registered", domain.ErrConflict)
			}
			return fmt.Errorf("insert user: %w", err)
		}

		const insertWalletSQL = `
			INSERT INTO wallets (user_id, currency, available_cents, locked_cents, version)
			VALUES ($1, $2, $3, 0, 1)`
		if _, err := tx.Exec(ctx, insertWalletSQL, created.ID, currency, initialAvailableCents); err != nil {
			return fmt.Errorf("insert wallet: %w", err)
		}

		if initialAvailableCents > 0 {
			const insertLedgerSQL = `
				INSERT INTO wallet_ledger (id, user_id, entry_type, delta_available_cents, delta_locked_cents, balance_available_after, balance_locked_after, idempotency_key)
				VALUES ($1, $2, 'DEPOSIT', $3, 0, $3, 0, $4)`
			if _, err := tx.Exec(ctx, insertLedgerSQL, uuid.New(), created.ID, initialAvailableCents, "init_deposit:"+created.ID.String()); err != nil {
				return fmt.Errorf("insert initial wallet ledger: %w", err)
			}
		}

		const insertPrefsSQL = `
			INSERT INTO user_notification_preferences (user_id, email_enabled)
			VALUES ($1, TRUE)`
		if _, err := tx.Exec(ctx, insertPrefsSQL, created.ID); err != nil {
			return fmt.Errorf("insert notification preferences: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.User{}, err
	}
	return created, nil
}

func (s *Store) GetByEmail(ctx context.Context, email string) (domain.User, error) {
	const query = `
		SELECT id, email::text, display_name, password_hash, role, is_active, created_at, updated_at, deleted_at
		FROM users
		WHERE email = $1 AND deleted_at IS NULL`
	var u domain.User
	err := s.Pool.QueryRow(ctx, query, email).Scan(
		&u.ID, &u.Email, &u.DisplayName, &u.PasswordHash,
		&u.Role, &u.IsActive, &u.CreatedAt, &u.UpdatedAt, &u.DeletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("get user by email: %w", err)
	}
	return u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id uuid.UUID) (domain.User, error) {
	const query = `
		SELECT id, email::text, display_name, password_hash, role, is_active, created_at, updated_at, deleted_at
		FROM users
		WHERE id = $1 AND deleted_at IS NULL`
	var u domain.User
	err := s.Pool.QueryRow(ctx, query, id).Scan(
		&u.ID, &u.Email, &u.DisplayName, &u.PasswordHash,
		&u.Role, &u.IsActive, &u.CreatedAt, &u.UpdatedAt, &u.DeletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("get user by id: %w", err)
	}
	return u, nil
}

func (s *Store) CreateSession(ctx context.Context, session domain.UserSession) error {
	if session.ID == uuid.Nil {
		session.ID = uuid.New()
	}
	var ipParam any
	if session.IPAddress != nil {
		ipParam = session.IPAddress.String()
	}
	const query = `
		INSERT INTO user_sessions (id, user_id, token_hash, csrf_token_hash, ip_address, user_agent, expires_at)
		VALUES ($1, $2, $3, $4, $5::inet, $6, $7)`
	_, err := s.Pool.Exec(ctx, query,
		session.ID, session.UserID, session.TokenHash, session.CSRFTokenHash, ipParam, session.UserAgent, session.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash []byte) (domain.UserSession, domain.User, error) {
	const query = `
		SELECT s.id, s.user_id, s.token_hash, s.csrf_token_hash, COALESCE(host(s.ip_address), ''), COALESCE(s.user_agent, ''),
		       s.expires_at, s.revoked_at, s.created_at,
		       u.id, u.email::text, u.display_name, u.password_hash, u.role, u.is_active, u.created_at, u.updated_at, u.deleted_at
		FROM user_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > NOW()
		  AND u.is_active = TRUE
		  AND u.deleted_at IS NULL`
	var sess domain.UserSession
	var user domain.User
	var ipStr string
	err := s.Pool.QueryRow(ctx, query, tokenHash).Scan(
		&sess.ID, &sess.UserID, &sess.TokenHash, &sess.CSRFTokenHash, &ipStr, &sess.UserAgent,
		&sess.ExpiresAt, &sess.RevokedAt, &sess.CreatedAt,
		&user.ID, &user.Email, &user.DisplayName, &user.PasswordHash, &user.Role, &user.IsActive,
		&user.CreatedAt, &user.UpdatedAt, &user.DeletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.UserSession{}, domain.User{}, domain.ErrUnauthorized
	}
	if err != nil {
		return domain.UserSession{}, domain.User{}, fmt.Errorf("lookup session: %w", err)
	}
	if ipStr != "" {
		sess.IPAddress = net.ParseIP(ipStr)
	}
	return sess, user, nil
}

func (s *Store) RevokeAllUserSessions(ctx context.Context, userID uuid.UUID) error {
	const query = `
		UPDATE user_sessions
		SET revoked_at = $2
		WHERE user_id = $1 AND revoked_at IS NULL`
	_, err := s.Pool.Exec(ctx, query, userID, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	return nil
}
