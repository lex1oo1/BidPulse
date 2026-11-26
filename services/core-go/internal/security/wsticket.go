package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type WSTicketClaims struct {
	UserID      uuid.UUID `json:"user_id"`
	Role        string    `json:"role"`
	DisplayName string    `json:"display_name"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type WSTicketStore interface {
	Issue(ctx context.Context, ticket string, claims WSTicketClaims, ttl time.Duration) error
	Consume(ctx context.Context, ticket string) (WSTicketClaims, bool, error)
}

type RedisWSTicketStore struct {
	client *redis.Client
	prefix string
}

func NewRedisWSTicketStore(client *redis.Client) *RedisWSTicketStore {
	return &RedisWSTicketStore{
		client: client,
		prefix: "bidpulse:ws_ticket:",
	}
}

func (s *RedisWSTicketStore) Issue(ctx context.Context, ticket string, claims WSTicketClaims, ttl time.Duration) error {
	payload, err := json.Marshal(claims)
	if err != nil {
		return fmt.Errorf("marshal ws ticket claims: %w", err)
	}
	return s.client.Set(ctx, s.prefix+ticket, payload, ttl).Err()
}

func (s *RedisWSTicketStore) Consume(ctx context.Context, ticket string) (WSTicketClaims, bool, error) {
	if ticket == "" {
		return WSTicketClaims{}, false, nil
	}
	raw, err := s.client.GetDel(ctx, s.prefix+ticket).Bytes()
	if errors.Is(err, redis.Nil) {
		return WSTicketClaims{}, false, nil
	}
	if err != nil {
		return WSTicketClaims{}, false, fmt.Errorf("consume ws ticket from redis: %w", err)
	}
	var claims WSTicketClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return WSTicketClaims{}, false, fmt.Errorf("unmarshal ws ticket claims: %w", err)
	}
	if time.Now().UTC().After(claims.ExpiresAt) {
		return WSTicketClaims{}, false, nil
	}
	return claims, true, nil
}

type MemoryWSTicketStore struct {
	mu      sync.Mutex
	tickets map[string]WSTicketClaims
}

func NewMemoryWSTicketStore() *MemoryWSTicketStore {
	return &MemoryWSTicketStore{
		tickets: make(map[string]WSTicketClaims),
	}
}

func (s *MemoryWSTicketStore) Issue(_ context.Context, ticket string, claims WSTicketClaims, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if claims.ExpiresAt.IsZero() {
		claims.ExpiresAt = time.Now().UTC().Add(ttl)
	}
	s.tickets[ticket] = claims
	return nil
}

func (s *MemoryWSTicketStore) Consume(_ context.Context, ticket string) (WSTicketClaims, bool, error) {
	if ticket == "" {
		return WSTicketClaims{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	claims, ok := s.tickets[ticket]
	if !ok {
		return WSTicketClaims{}, false, nil
	}
	delete(s.tickets, ticket)
	if time.Now().UTC().After(claims.ExpiresAt) {
		return WSTicketClaims{}, false, nil
	}
	return claims, true, nil
}
