package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/google/uuid"
)

type NotificationService struct {
	repo               repository.NotificationRepository
	encryptionKey      []byte
	allowLocalWebhooks bool
}

func NewNotificationService(repo repository.NotificationRepository, encryptionKey []byte) *NotificationService {
	return &NotificationService{
		repo:          repo,
		encryptionKey: encryptionKey,
	}
}

// SetAllowLocalWebhooks toggles private/loopback webhook destinations for local dev/test.
func (s *NotificationService) SetAllowLocalWebhooks(allow bool) {
	s.allowLocalWebhooks = allow
}

func (s *NotificationService) ListByUser(ctx context.Context, userID uuid.UUID, unreadOnly bool, limit int) ([]domain.Notification, int32, error) {
	return s.repo.ListByUser(ctx, userID, unreadOnly, limit)
}

func (s *NotificationService) MarkRead(ctx context.Context, userID, notificationID uuid.UUID) (domain.Notification, error) {
	if notificationID == uuid.Nil {
		return domain.Notification{}, fmt.Errorf("%w: notification_id is required", domain.ErrInvalidInput)
	}
	return s.repo.MarkRead(ctx, userID, notificationID)
}

func (s *NotificationService) MarkAllRead(ctx context.Context, userID uuid.UUID) (int64, int32, error) {
	updated, err := s.repo.MarkAllRead(ctx, userID)
	if err != nil {
		return 0, 0, err
	}
	_, unread, err := s.repo.ListByUser(ctx, userID, true, 1)
	if err != nil {
		return updated, 0, nil
	}
	return updated, unread, nil
}

func (s *NotificationService) GetPreferences(ctx context.Context, userID uuid.UUID) (domain.NotificationPreferences, error) {
	return s.repo.GetPreferences(ctx, userID)
}

func (s *NotificationService) UpdatePreferences(
	ctx context.Context,
	userID uuid.UUID,
	emailEnabled *bool,
	webhookURL *string,
	clearWebhook bool,
	rawWebhookSecret *string,
) (domain.NotificationPreferences, error) {
	if webhookURL != nil && !clearWebhook {
		trimmed := strings.TrimSpace(*webhookURL)
		if _, err := ValidateWebhookURL(trimmed, s.allowLocalWebhooks); err != nil {
			return domain.NotificationPreferences{}, fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
		}
		webhookURL = &trimmed
	}

	var encryptedSecret []byte
	if rawWebhookSecret != nil && !clearWebhook {
		trimmedSecret := strings.TrimSpace(*rawWebhookSecret)
		if len(trimmedSecret) < 16 {
			return domain.NotificationPreferences{}, fmt.Errorf("%w: webhook_secret must be at least 16 characters", domain.ErrInvalidInput)
		}
		enc, err := security.EncryptSecret(trimmedSecret, s.encryptionKey)
		if err != nil {
			return domain.NotificationPreferences{}, fmt.Errorf("encrypt webhook secret: %w", err)
		}
		encryptedSecret = enc
	}

	return s.repo.UpdatePreferences(ctx, userID, emailEnabled, webhookURL, clearWebhook, encryptedSecret)
}
