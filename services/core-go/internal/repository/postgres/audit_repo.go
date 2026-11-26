package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) Record(ctx context.Context, entry domain.AuditLog) error {
	meta := entry.Metadata
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	var ipParam any
	if entry.IPAddress != "" {
		ipParam = entry.IPAddress
	}
	const query = `
		INSERT INTO audit_logs (actor_id, actor_role, action, resource_type, resource_id, metadata, request_id, ip_address)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::inet)`
	_, err := s.Pool.Exec(ctx, query,
		entry.ActorID, entry.ActorRole, entry.Action, entry.ResourceType, entry.ResourceID, meta, entry.RequestID, ipParam,
	)
	if err != nil {
		return fmt.Errorf("record audit log: %w", err)
	}
	return nil
}

func (s *Store) ListRecent(ctx context.Context, limit int) ([]domain.AuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	const query = `
		SELECT id, actor_id, actor_role, action, resource_type, resource_id, metadata,
		       COALESCE(request_id, ''), COALESCE(host(ip_address), ''), created_at
		FROM audit_logs
		ORDER BY created_at DESC, id DESC
		LIMIT $1`
	rows, err := s.Pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit logs: %w", err)
	}
	defer rows.Close()

	entries := make([]domain.AuditLog, 0)
	for rows.Next() {
		var e domain.AuditLog
		if err := rows.Scan(
			&e.ID, &e.ActorID, &e.ActorRole, &e.Action, &e.ResourceType, &e.ResourceID,
			&e.Metadata, &e.RequestID, &e.IPAddress, &e.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan audit log: %w", err)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func recordAuditLogTx(
	ctx context.Context,
	tx pgx.Tx,
	actorID *uuid.UUID,
	actorRole, action, resourceType string,
	resourceID *uuid.UUID,
	metadata map[string]any,
	requestID, ipAddress string,
) error {
	metaBytes, _ := json.Marshal(metadata)
	if len(metaBytes) == 0 {
		metaBytes = []byte(`{}`)
	}
	var ipParam any
	if ipAddress != "" {
		ipParam = ipAddress
	}
	const query = `
		INSERT INTO audit_logs (actor_id, actor_role, action, resource_type, resource_id, metadata, request_id, ip_address)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::inet)`
	if _, err := tx.Exec(ctx, query, actorID, actorRole, action, resourceType, resourceID, metaBytes, requestID, ipParam); err != nil {
		return fmt.Errorf("insert audit log tx: %w", err)
	}
	return nil
}
