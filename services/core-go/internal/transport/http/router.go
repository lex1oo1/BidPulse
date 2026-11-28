package httptransport

import (
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
)

type HTTPServer struct {
	auth                *service.AuthService
	auctions            *service.AuctionService
	wallets             *service.WalletService
	notifications       *service.NotificationService
	audits              *service.AuditService
	dbPinger            repository.Pinger
	redisPinger         repository.Pinger
	botFleetURL         string
	botFleetToken       string
	botHTTPClient       *http.Client
	allowedOrigins      []string
	trustedProxies      []*net.IPNet
	initialBalanceCents int64
	limiter             *RateLimiter
	authIPLimiter       *RateLimiter
	authAccountLimiter  *RateLimiter
	logger              *slog.Logger
	metrics             *observability.Metrics
	handler             http.Handler
}

type ServerDeps struct {
	Auth                      *service.AuthService
	Auctions                  *service.AuctionService
	Wallets                   *service.WalletService
	Notifications             *service.NotificationService
	Audits                    *service.AuditService
	DBPinger                  repository.Pinger
	RedisPinger               repository.Pinger
	BotFleetURL               string
	BotFleetToken             string
	AllowedOrigins            []string
	TrustedProxyCIDRs         []*net.IPNet
	InitialBalanceCents       int64
	RateLimitRPS              float64
	RateLimitBurst            int
	AuthRateLimitRPS          float64
	AuthRateLimitBurst        int
	AuthAccountRateLimitRPS   float64
	AuthAccountRateLimitBurst int
	Logger                    *slog.Logger
	Metrics                   *observability.Metrics
}

func NewHTTPServer(deps ServerDeps) *HTTPServer {
	rps := deps.RateLimitRPS
	if rps <= 0 {
		rps = 50
	}
	burst := deps.RateLimitBurst
	if burst <= 0 {
		burst = 100
	}
	authIPRPS := deps.AuthRateLimitRPS
	if authIPRPS <= 0 {
		authIPRPS = 10.0 / 60.0
	}
	authIPBurst := deps.AuthRateLimitBurst
	if authIPBurst <= 0 {
		authIPBurst = 10
	}
	authAcctRPS := deps.AuthAccountRateLimitRPS
	if authAcctRPS <= 0 {
		authAcctRPS = 5.0 / 60.0
	}
	authAcctBurst := deps.AuthAccountRateLimitBurst
	if authAcctBurst <= 0 {
		authAcctBurst = 5
	}

	s := &HTTPServer{
		auth:          deps.Auth,
		auctions:      deps.Auctions,
		wallets:       deps.Wallets,
		notifications: deps.Notifications,
		audits:        deps.Audits,
		dbPinger:      deps.DBPinger,
		redisPinger:   deps.RedisPinger,
		botFleetURL:   deps.BotFleetURL,
		botFleetToken: deps.BotFleetToken,
		botHTTPClient: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		allowedOrigins:      deps.AllowedOrigins,
		trustedProxies:      deps.TrustedProxyCIDRs,
		initialBalanceCents: deps.InitialBalanceCents,
		limiter:             NewRateLimiter(rps, burst),
		authIPLimiter:       NewRateLimiter(authIPRPS, authIPBurst),
		authAccountLimiter:  NewRateLimiter(authAcctRPS, authAcctBurst),
		logger:              deps.Logger,
		metrics:             deps.Metrics,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	// Auth routes
	mux.HandleFunc("POST /api/v1/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.requireAuth(true, s.handleLogout))
	mux.HandleFunc("GET /api/v1/auth/me", s.requireAuth(false, s.handleMe))
	mux.HandleFunc("POST /api/v1/auth/ws-ticket", s.requireAuth(true, s.handleIssueWSTicket))

	// Public Auction read routes
	mux.HandleFunc("GET /api/v1/auctions", s.handleListAuctions)
	mux.HandleFunc("GET /api/v1/auctions/{auctionId}", s.handleGetAuction)
	mux.HandleFunc("GET /api/v1/auctions/{auctionId}/bids", s.handleListBids)

	// Authenticated Wallet routes
	mux.HandleFunc("GET /api/v1/wallet", s.requireAuth(false, s.handleGetWallet))
	mux.HandleFunc("GET /api/v1/wallet/ledger", s.requireAuth(false, s.handleListWalletLedger))

	// Authenticated Notification routes
	mux.HandleFunc("GET /api/v1/notifications", s.requireAuth(false, s.handleListNotifications))
	mux.HandleFunc("POST /api/v1/notifications/{notificationId}/read", s.requireAuth(true, s.handleMarkNotificationRead))
	mux.HandleFunc("POST /api/v1/notifications/read-all", s.requireAuth(true, s.handleMarkAllNotificationsRead))
	mux.HandleFunc("GET /api/v1/notifications/preferences", s.requireAuth(false, s.handleGetNotificationPreferences))
	mux.HandleFunc("PATCH /api/v1/notifications/preferences", s.requireAuth(true, s.handleUpdateNotificationPreferences))

	// Admin RBAC routes
	mux.HandleFunc("POST /api/v1/admin/auctions", s.requireAdmin(s.handleAdminCreateAuction))
	mux.HandleFunc("POST /api/v1/admin/auctions/{auctionId}/cancel", s.requireAdmin(s.handleAdminCancelAuction))
	mux.HandleFunc("POST /api/v1/admin/wallets/{userId}/deposit", s.requireAdmin(s.handleAdminWalletDeposit))
	mux.HandleFunc("POST /api/v1/admin/demo/start", s.requireAdmin(s.handleAdminDemoProxy))
	mux.HandleFunc("POST /api/v1/admin/demo/stop", s.requireAdmin(s.handleAdminDemoProxy))
	mux.HandleFunc("GET /api/v1/admin/demo/status", s.requireAdmin(s.handleAdminDemoProxy))
	mux.HandleFunc("GET /api/v1/admin/audit-logs", s.requireAdmin(s.handleAdminAuditLogs))

	s.handler = s.withCommonMiddleware(mux)
	return s
}

func (s *HTTPServer) Handler() http.Handler {
	return s.handler
}
