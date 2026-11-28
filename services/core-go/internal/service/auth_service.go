package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/google/uuid"
)

// precomputed valid Argon2id hash used to equalize timing when login email does not exist.
var dummyPasswordHash string

func init() {
	h, err := security.HashPassword("dummy-timing-equalizer-secret-value")
	if err == nil {
		dummyPasswordHash = h
	}
}

type AuthService struct {
	users          repository.UserRepository
	wsTickets      security.WSTicketStore
	sessionRevoker PubSubPublisher
	pepper         []byte
	sessionTTL     time.Duration
	wsTicketTTL    time.Duration
}

type AuthSessionResult struct {
	User         domain.User
	SessionToken string
	CSRFToken    string
	ExpiresAt    time.Time
}

type WSTicketResult struct {
	Ticket    string
	ExpiresAt time.Time
}

func NewAuthService(
	users repository.UserRepository,
	wsTickets security.WSTicketStore,
	pepper []byte,
	sessionTTL time.Duration,
	wsTicketTTL time.Duration,
) *AuthService {
	return &AuthService{
		users:       users,
		wsTickets:   wsTickets,
		pepper:      pepper,
		sessionTTL:  sessionTTL,
		wsTicketTTL: wsTicketTTL,
	}
}

// SetSessionRevoker configures an optional PubSub publisher to disconnect active WebSockets on logout.
func (s *AuthService) SetSessionRevoker(pub PubSubPublisher) {
	s.sessionRevoker = pub
}

func (s *AuthService) Register(ctx context.Context, email, displayName, password string, role domain.UserRole, initialBalanceCents int64, ip net.IP, userAgent string) (AuthSessionResult, error) {
	parsedEmail, err := mail.ParseAddress(strings.TrimSpace(email))
	if err != nil || parsedEmail.Address == "" || len(parsedEmail.Address) > 254 {
		return AuthSessionResult{}, fmt.Errorf("%w: invalid email address", domain.ErrInvalidInput)
	}
	cleanName := strings.TrimSpace(displayName)
	nameRunes := utf8.RuneCountInString(cleanName)
	if nameRunes < 2 || nameRunes > 80 {
		return AuthSessionResult{}, fmt.Errorf("%w: display_name must be 2-80 characters", domain.ErrInvalidInput)
	}
	if err := domain.ValidatePasswordStrength(password); err != nil {
		return AuthSessionResult{}, err
	}
	if role != domain.RoleBidder && role != domain.RoleAdmin && role != domain.RoleBot {
		return AuthSessionResult{}, fmt.Errorf("%w: invalid role", domain.ErrInvalidInput)
	}

	hashCtx, cancelHash := context.WithTimeout(ctx, 2*time.Second)
	pwHash, err := security.HashPasswordContext(hashCtx, password)
	cancelHash()
	if err != nil {
		if errors.Is(err, security.ErrPasswordHasherBusy) {
			return AuthSessionResult{}, domain.ErrRateLimited
		}
		return AuthSessionResult{}, fmt.Errorf("hash password: %w", err)
	}

	user, err := s.users.CreateWithWallet(ctx, domain.User{
		ID:           uuid.New(),
		Email:        strings.ToLower(parsedEmail.Address),
		DisplayName:  cleanName,
		PasswordHash: pwHash,
		Role:         role,
		IsActive:     true,
	}, "USD", initialBalanceCents)
	if err != nil {
		return AuthSessionResult{}, err
	}

	return s.issueSession(ctx, user, ip, userAgent)
}

func (s *AuthService) Login(ctx context.Context, email, password string, ip net.IP, userAgent string) (AuthSessionResult, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	if cleanEmail == "" || password == "" {
		return AuthSessionResult{}, domain.ErrUnauthorized
	}

	user, err := s.users.GetByEmail(ctx, cleanEmail)
	if err != nil {
		if dummyPasswordHash != "" {
			verifyCtx, cancelVerify := context.WithTimeout(ctx, 2*time.Second)
			_, _ = security.VerifyPasswordContext(verifyCtx, password, dummyPasswordHash)
			cancelVerify()
		}
		return AuthSessionResult{}, domain.ErrUnauthorized
	}

	verifyCtx, cancelVerify := context.WithTimeout(ctx, 2*time.Second)
	ok, err := security.VerifyPasswordContext(verifyCtx, password, user.PasswordHash)
	cancelVerify()
	if err != nil {
		if errors.Is(err, security.ErrPasswordHasherBusy) {
			return AuthSessionResult{}, domain.ErrRateLimited
		}
		return AuthSessionResult{}, domain.ErrUnauthorized
	}
	if !ok || !user.IsActive || user.DeletedAt != nil {
		return AuthSessionResult{}, domain.ErrUnauthorized
	}

	return s.issueSession(ctx, user, ip, userAgent)
}

func (s *AuthService) AuthenticateSession(ctx context.Context, rawSessionToken string) (domain.UserSession, domain.User, error) {
	if strings.TrimSpace(rawSessionToken) == "" {
		return domain.UserSession{}, domain.User{}, domain.ErrUnauthorized
	}
	tokenHash := security.HashToken(rawSessionToken, s.pepper)
	return s.users.GetSessionByTokenHash(ctx, tokenHash)
}

func (s *AuthService) ValidateCSRF(session domain.UserSession, rawCSRFToken string) bool {
	if strings.TrimSpace(rawCSRFToken) == "" {
		return false
	}
	providedHash := security.HashToken(rawCSRFToken, s.pepper)
	return security.ConstantTimeEqual(session.CSRFTokenHash, providedHash)
}

func (s *AuthService) Logout(ctx context.Context, userID uuid.UUID) error {
	if err := s.users.RevokeAllUserSessions(ctx, userID); err != nil {
		return err
	}
	if s.sessionRevoker != nil {
		envelope, err := json.Marshal(map[string]any{
			"schema_version": "1.0.0",
			"event_type":     "session_revoked",
			"payload": map[string]any{
				"user_id":    userID.String(),
				"revoked_at": time.Now().UTC().Format(time.RFC3339Nano),
			},
		})
		if err == nil {
			_ = s.sessionRevoker.Publish(ctx, "bidpulse:user:"+userID.String(), envelope)
		}
	}
	return nil
}

func (s *AuthService) IssueWSTicket(ctx context.Context, user domain.User) (WSTicketResult, error) {
	ticket, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return WSTicketResult{}, err
	}
	expiresAt := time.Now().UTC().Add(s.wsTicketTTL)
	claims := security.WSTicketClaims{
		UserID:      user.ID,
		Role:        string(user.Role),
		DisplayName: user.DisplayName,
		ExpiresAt:   expiresAt,
	}
	if err := s.wsTickets.Issue(ctx, ticket, claims, s.wsTicketTTL); err != nil {
		return WSTicketResult{}, err
	}
	return WSTicketResult{
		Ticket:    ticket,
		ExpiresAt: expiresAt,
	}, nil
}

func (s *AuthService) VerifyWSTicket(ctx context.Context, ticket string) (security.WSTicketClaims, bool, error) {
	return s.wsTickets.Consume(ctx, ticket)
}

func (s *AuthService) DeriveSessionCSRF(sessionID uuid.UUID) string {
	mac := security.HashToken("csrf:"+sessionID.String(), s.pepper)
	return base64.RawURLEncoding.EncodeToString(mac)
}

func (s *AuthService) issueSession(ctx context.Context, user domain.User, ip net.IP, userAgent string) (AuthSessionResult, error) {
	rawSession, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return AuthSessionResult{}, err
	}

	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}
	sessID := uuid.New()
	rawCSRF := s.DeriveSessionCSRF(sessID)
	expiresAt := time.Now().UTC().Add(s.sessionTTL)
	sess := domain.UserSession{
		ID:            sessID,
		UserID:        user.ID,
		TokenHash:     security.HashToken(rawSession, s.pepper),
		CSRFTokenHash: security.HashToken(rawCSRF, s.pepper),
		IPAddress:     ip,
		UserAgent:     userAgent,
		ExpiresAt:     expiresAt,
	}
	if err := s.users.CreateSession(ctx, sess); err != nil {
		return AuthSessionResult{}, err
	}

	return AuthSessionResult{
		User:         user,
		SessionToken: rawSession,
		CSRFToken:    rawCSRF,
		ExpiresAt:    expiresAt,
	}, nil
}
