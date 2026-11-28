package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
)

func (s *Store) ClaimPendingBatch(ctx context.Context, limit int, leaseDuration time.Duration) ([]domain.OutboxEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	const query = `
		UPDATE outbox_events
		SET status = 'PROCESSING',
		    locked_until = NOW() + make_interval(secs => $2)
		WHERE id IN (
			SELECT id
			FROM outbox_events
			WHERE (status = 'PENDING' AND next_attempt_at <= NOW())
			   OR (status = 'PROCESSING' AND locked_until <= NOW())
			ORDER BY id ASC
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, event_id, aggregate_type, aggregate_id, event_type, routing_key, payload,
		          COALESCE(trace_id, ''), status, attempt_count, max_attempts, next_attempt_at,
		          locked_until, COALESCE(last_error, ''), created_at, published_at`
	rows, err := s.Pool.Query(ctx, query, limit, int(leaseDuration.Seconds()))
	if err != nil {
		return nil, fmt.Errorf("claim outbox batch: %w", err)
	}
	defer rows.Close()

	events := make([]domain.OutboxEvent, 0)
	for rows.Next() {
		var e domain.OutboxEvent
		if err := rows.Scan(
			&e.ID, &e.EventID, &e.AggregateType, &e.AggregateID, &e.EventType, &e.RoutingKey,
			&e.Payload, &e.TraceID, &e.Status, &e.AttemptCount, &e.MaxAttempts, &e.NextAttemptAt,
			&e.LockedUntil, &e.LastError, &e.CreatedAt, &e.PublishedAt,
		); err != nil {
			return nil, fmt.Errorf("scan outbox event: %w", err)
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) MarkPublished(ctx context.Context, id int64) error {
	const query = `
		UPDATE outbox_events
		SET status = 'PUBLISHED',
		    locked_until = NULL,
		    published_at = NOW()
		WHERE id = $1`
	if _, err := s.Pool.Exec(ctx, query, id); err != nil {
		return fmt.Errorf("mark outbox published: %w", err)
	}
	return nil
}

func (s *Store) MarkFailed(ctx context.Context, id int64, errMsg string, nextAttempt time.Time, deadLetter bool) error {
	nextStatus := string(domain.OutboxPending)
	if deadLetter {
		nextStatus = string(domain.OutboxDeadLetter)
	}
	const query = `
		UPDATE outbox_events
		SET status = $2,
		    attempt_count = attempt_count + 1,
		    locked_until = NULL,
		    next_attempt_at = $3,
		    last_error = $4
		WHERE id = $1`
	if _, err := s.Pool.Exec(ctx, query, id, nextStatus, nextAttempt, errMsg); err != nil {
		return fmt.Errorf("mark outbox failed: %w", err)
	}
	return nil
}

func (s *Store) CountPending(ctx context.Context) (int64, error) {
	const query = `SELECT COUNT(*) FROM outbox_events WHERE status IN ('PENDING', 'PROCESSING')`
	var count int64
	if err := s.Pool.QueryRow(ctx, query).Scan(&count); err != nil {
		return 0, fmt.Errorf("count pending outbox: %w", err)
	}
	return count, nil
}

func (s *Store) ClaimPendingDeliveries(ctx context.Context, limit int) ([]domain.NotificationDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	const query = `
		WITH claimed AS (
			SELECT id
			FROM notification_deliveries
			WHERE channel IN ('EMAIL', 'WEBHOOK')
			  AND (
			      (status IN ('PENDING', 'FAILED') AND next_attempt_at <= NOW())
			      OR (status = 'PROCESSING' AND locked_until <= NOW())
			  )
			ORDER BY next_attempt_at ASC
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		),
		locked AS (
			UPDATE notification_deliveries d
			SET status = 'PROCESSING',
			    locked_until = NOW() + INTERVAL '30 seconds'
			FROM claimed c
			WHERE d.id = c.id
			RETURNING d.id, d.notification_id, d.channel, d.destination, d.status, d.attempt_count,
			          d.max_attempts, d.next_attempt_at, COALESCE(d.last_error, '') AS last_error, d.delivered_at, d.created_at
		)
		SELECT l.id, l.notification_id, l.channel, l.destination, l.status, l.attempt_count,
		       l.max_attempts, l.next_attempt_at, l.last_error, l.delivered_at, l.created_at,
		       n.type, n.title, n.body, n.metadata, p.webhook_secret_encrypted
		FROM locked l
		JOIN notifications n ON n.id = l.notification_id
		LEFT JOIN user_notification_preferences p ON p.user_id = n.user_id`
	rows, err := s.Pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("claim notification deliveries: %w", err)
	}
	defer rows.Close()

	deliveries := make([]domain.NotificationDelivery, 0)
	for rows.Next() {
		var d domain.NotificationDelivery
		if err := rows.Scan(
			&d.ID, &d.NotificationID, &d.Channel, &d.Destination, &d.Status, &d.AttemptCount,
			&d.MaxAttempts, &d.NextAttemptAt, &d.LastError, &d.DeliveredAt, &d.CreatedAt,
			&d.NotificationType, &d.Title, &d.Body, &d.Metadata, &d.WebhookSecret,
		); err != nil {
			return nil, fmt.Errorf("scan notification delivery: %w", err)
		}
		deliveries = append(deliveries, d)
	}
	return deliveries, rows.Err()
}

func (s *Store) MarkDeliverySucceeded(ctx context.Context, id uuid.UUID) error {
	const query = `
		UPDATE notification_deliveries
		SET status = 'DELIVERED',
		    delivered_at = NOW(),
		    locked_until = NULL,
		    last_error = NULL
		WHERE id = $1`
	if _, err := s.Pool.Exec(ctx, query, id); err != nil {
		return fmt.Errorf("mark delivery succeeded: %w", err)
	}
	return nil
}

func (s *Store) MarkDeliveryFailed(ctx context.Context, id uuid.UUID, errMsg string, nextAttempt time.Time, deadLetter bool) error {
	nextStatus := string(domain.DeliveryFailed)
	if deadLetter {
		nextStatus = string(domain.DeliveryDeadLetter)
	}
	const query = `
		UPDATE notification_deliveries
		SET status = $2,
		    attempt_count = attempt_count + 1,
		    next_attempt_at = $3,
		    locked_until = NULL,
		    last_error = $4
		WHERE id = $1`
	if _, err := s.Pool.Exec(ctx, query, id, nextStatus, nextAttempt, errMsg); err != nil {
		return fmt.Errorf("mark delivery failed: %w", err)
	}
	return nil
}
