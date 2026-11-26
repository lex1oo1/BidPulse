package service

import (
	"context"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
)

type AuditService struct {
	repo repository.AuditRepository
}

func NewAuditService(repo repository.AuditRepository) *AuditService {
	return &AuditService{repo: repo}
}

func (s *AuditService) Record(ctx context.Context, entry domain.AuditLog) error {
	return s.repo.Record(ctx, entry)
}

func (s *AuditService) ListRecent(ctx context.Context, limit int) ([]domain.AuditLog, error) {
	return s.repo.ListRecent(ctx, limit)
}
