package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) ListByUser(ctx context.Context, userID uuid.UUID, unreadOnly bool, limit int) ([]domain.Notification, int32, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	const countSQL = `SELECT COUNT(*)::int FROM notifications WHERE user_id = $1 AND read_at IS NULL`
	var unreadCount int32
	if err := s.Pool.QueryRow(ctx, countSQL, userID).Scan(&unreadCount); err != nil {
		return nil, 0, fmt.Errorf("count unread notifications: %w", err)
	}

	const listSQL = `
		SELECT id, user_id, auction_id, type, title, body, metadata, COALESCE(dedupe_key, ''), read_at, created_at
		FROM notifications
		WHERE user_id = $1 AND ($2 = FALSE OR read_at IS NULL)
		ORDER BY created_at DESC
		LIMIT $3`
	rows, err := s.Pool.Query(ctx, listSQL, userID, unreadOnly, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	items := make([]domain.Notification, 0)
	for rows.Next() {
		var n domain.Notification
		if err := rows.Scan(
			&n.ID, &n.UserID, &n.AuctionID, &n.Type, &n.Title, &n.Body, &n.Metadata, &n.DedupeKey, &n.ReadAt, &n.CreatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan notification: %w", err)
		}
		items = append(items, n)
	}
	return items, unreadCount, rows.Err()
}

func (s *Store) MarkRead(ctx context.Context, userID, notificationID uuid.UUID) (domain.Notification, error) {
	const query = `
		UPDATE notifications
		SET read_at = COALESCE(read_at, $3)
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, auction_id, type, title, body, metadata, COALESCE(dedupe_key, ''), read_at, created_at`
	var n domain.Notification
	err := s.Pool.QueryRow(ctx, query, notificationID, userID, time.Now().UTC()).Scan(
		&n.ID, &n.UserID, &n.AuctionID, &n.Type, &n.Title, &n.Body, &n.Metadata, &n.DedupeKey, &n.ReadAt, &n.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Notification{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Notification{}, fmt.Errorf("mark notification read: %w", err)
	}
	return n, nil
}

func (s *Store) MarkAllRead(ctx context.Context, userID uuid.UUID) (int64, error) {
	const query = `
		UPDATE notifications
		SET read_at = $2
		WHERE user_id = $1 AND read_at IS NULL`
	tag, err := s.Pool.Exec(ctx, query, userID, time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("mark all notifications read: %w", err)
	}
	return tag.RowsAffected(), nil
}

func (s *Store) GetPreferences(ctx context.Context, userID uuid.UUID) (domain.NotificationPreferences, error) {
	const query = `
		SELECT user_id, email_enabled, webhook_url, webhook_secret_encrypted, updated_at
		FROM user_notification_preferences
		WHERE user_id = $1`
	var prefs domain.NotificationPreferences
	err := s.Pool.QueryRow(ctx, query, userID).Scan(
		&prefs.UserID, &prefs.EmailEnabled, &prefs.WebhookURL, &prefs.WebhookSecretEncrypted, &prefs.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.NotificationPreferences{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.NotificationPreferences{}, fmt.Errorf("get notification preferences: %w", err)
	}
	return prefs, nil
}

func (s *Store) UpdatePreferences(
	ctx context.Context,
	userID uuid.UUID,
	emailEnabled *bool,
	webhookURL *string,
	clearWebhook bool,
	encryptedSecret []byte,
) (domain.NotificationPreferences, error) {
	const query = `
		UPDATE user_notification_preferences
		SET email_enabled = COALESCE($2, email_enabled),
		    webhook_url = CASE WHEN $3 THEN NULL ELSE COALESCE($4, webhook_url) END,
		    webhook_secret_encrypted = CASE WHEN $3 THEN NULL ELSE COALESCE($5, webhook_secret_encrypted) END
		WHERE user_id = $1
		RETURNING user_id, email_enabled, webhook_url, webhook_secret_encrypted, updated_at`
	var prefs domain.NotificationPreferences
	err := s.Pool.QueryRow(ctx, query, userID, emailEnabled, clearWebhook, webhookURL, encryptedSecret).Scan(
		&prefs.UserID, &prefs.EmailEnabled, &prefs.WebhookURL, &prefs.WebhookSecretEncrypted, &prefs.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.NotificationPreferences{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.NotificationPreferences{}, fmt.Errorf("update notification preferences: %w", err)
	}
	return prefs, nil
}
