package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/config"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository/memory"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository/postgres"
	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
	grpctransport "github.com/bidpulse/bidpulse/services/core-go/internal/transport/grpc"
	httptransport "github.com/bidpulse/bidpulse/services/core-go/internal/transport/http"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
)

type redisPinger struct {
	client *redis.Client
}

func (p *redisPinger) Ping(ctx context.Context) error {
	return p.client.Ping(ctx).Err()
}

func main() {
	healthcheckURL := flag.String("healthcheck", "", "run HTTP GET health probe against a loopback URL and exit")
	flag.Parse()
	if *healthcheckURL != "" {
		os.Exit(runHealthcheck(*healthcheckURL))
	}

	logger := observability.NewLoggerWithOptions(os.Stdout, observability.LoggerOptions{
		Level:  observability.ParseLevel(os.Getenv("LOG_LEVEL")),
		Format: observability.DefaultFormatForEnv(os.Getenv("APP_ENV")),
	})
	cfg, err := config.Load(logger)
	if err != nil {
		logger.Error("failed to load configuration", slog.String("error", err.Error()))
		os.Exit(1)
	}
	logger = observability.NewLoggerWithOptions(os.Stdout, observability.LoggerOptions{
		Level:  observability.ParseLevel(cfg.LogLevel),
		Format: cfg.LogFormat,
	})
	slog.SetDefault(logger)

	metrics := observability.NewMetrics()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var (
		pool        *pgxpool.Pool
		userRepo    repository.UserRepository
		walletRepo  repository.WalletRepository
		auctionRepo repository.AuctionRepository
		biddingEng  repository.BiddingEngine
		notifRepo   repository.NotificationRepository
		outboxRepo  repository.OutboxRepository
		auditRepo   repository.AuditRepository
		dbPinger    repository.Pinger
	)

	if cfg.DatabaseURL != "" {
		pool, err = postgres.NewPool(ctx, cfg.DatabaseURL)
		if err != nil {
			logger.ErrorContext(ctx, "failed to connect to PostgreSQL", slog.String("error", err.Error()))
			os.Exit(1)
		}
		defer pool.Close()

		pgStore := postgres.NewStore(pool)
		userRepo = pgStore
		walletRepo = pgStore
		auctionRepo = pgStore
		biddingEng = pgStore
		notifRepo = pgStore
		outboxRepo = pgStore
		auditRepo = pgStore
		dbPinger = pgStore
		logger.InfoContext(ctx, "connected to PostgreSQL primary store")
	} else {
		logger.WarnContext(ctx, "DATABASE_URL not set in non-production mode; using in-memory store")
		memStore := memory.NewStore()
		userRepo = memStore
		walletRepo = memStore
		auctionRepo = memStore
		biddingEng = memStore
		notifRepo = memStore
		outboxRepo = memStore
		auditRepo = memStore
		dbPinger = memStore
	}

	var (
		redisClient *redis.Client
		wsStore     security.WSTicketStore
		publisher   service.PubSubPublisher
		redisPing   repository.Pinger
	)
	if cfg.RedisAddr != "" {
		redisOpts := &redis.Options{
			Addr:     cfg.RedisAddr,
			Password: cfg.RedisPassword,
		}
		if cfg.RedisTLSEnabled {
			tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
			if cfg.RedisTLSCAFile != "" {
				caPEM, readErr := os.ReadFile(cfg.RedisTLSCAFile)
				if readErr != nil {
					logger.ErrorContext(ctx, "failed to read REDIS_TLS_CA_FILE", slog.String("error", readErr.Error()))
					os.Exit(1)
				}
				pool := x509.NewCertPool()
				if !pool.AppendCertsFromPEM(caPEM) {
					logger.ErrorContext(ctx, "failed to parse REDIS_TLS_CA_FILE")
					os.Exit(1)
				}
				tlsCfg.RootCAs = pool
			}
			redisOpts.TLSConfig = tlsCfg
		}
		redisClient = redis.NewClient(redisOpts)
		if err := redisClient.Ping(ctx).Err(); err != nil {
			logger.ErrorContext(ctx, "failed to connect to Redis", slog.String("error", err.Error()))
			os.Exit(1)
		}
		defer func() { _ = redisClient.Close() }()
		wsStore = security.NewRedisWSTicketStore(redisClient, cfg.SessionHashPepper)
		publisher = service.NewRedisPublisher(redisClient)
		redisPing = &redisPinger{client: redisClient}
		logger.InfoContext(ctx, "connected to Redis", slog.String("addr", cfg.RedisAddr))
	} else {
		wsStore = security.NewMemoryWSTicketStore()
	}

	authSvc := service.NewAuthService(userRepo, wsStore, cfg.SessionHashPepper, cfg.SessionTTL, cfg.WSTicketTTL)
	if publisher != nil {
		authSvc.SetSessionRevoker(publisher)
	}
	auctionSvc := service.NewAuctionService(auctionRepo, biddingEng, metrics)
	walletSvc := service.NewWalletService(walletRepo)
	notifSvc := service.NewNotificationService(notifRepo, cfg.WebhookEncryptionKey)
	notifSvc.SetAllowLocalWebhooks(cfg.AppEnv != "production")
	auditSvc := service.NewAuditService(auditRepo)

	emailSender := &service.SMTPEmailSender{
		Addr: fmt.Sprintf("%s:%d", cfg.SMTPHost, cfg.SMTPPort),
		From: cfg.SMTPFrom,
	}
	relay := service.NewOutboxRelay(
		outboxRepo,
		pool,
		publisher,
		emailSender,
		cfg.WebhookEncryptionKey,
		cfg.AppEnv != "production",
		logger,
		metrics,
	)

	var grpcTLS *tls.Config
	if cfg.GRPCTLSCertFile != "" || cfg.GRPCTLSKeyFile != "" || cfg.GRPCTLSCAFile != "" {
		grpcTLS, err = grpctransport.LoadServerTLSConfig(cfg.GRPCTLSCertFile, cfg.GRPCTLSKeyFile, cfg.GRPCTLSCAFile)
		if err != nil {
			logger.ErrorContext(ctx, "failed to configure gRPC mTLS", slog.String("error", err.Error()))
			os.Exit(1)
		}
	}

	grpcHandler := grpctransport.NewServer(auctionSvc, authSvc, logger, metrics)
	grpcServer := grpctransport.NewGRPCServerWithOptions(grpcHandler, grpctransport.ServerOptions{
		AuthToken: cfg.GRPCAuthToken,
		TLSConfig: grpcTLS,
	})
	grpcListener, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		logger.ErrorContext(ctx, "failed to bind gRPC listener", slog.String("addr", cfg.GRPCAddr), slog.String("error", err.Error()))
		os.Exit(1)
	}

	httpSrv := httptransport.NewHTTPServer(httptransport.ServerDeps{
		Auth:                authSvc,
		Auctions:            auctionSvc,
		Wallets:             walletSvc,
		Notifications:       notifSvc,
		Audits:              auditSvc,
		DBPinger:            dbPinger,
		RedisPinger:         redisPing,
		BotFleetURL:         cfg.BotFleetURL,
		BotFleetToken:       cfg.BotFleetToken,
		AllowedOrigins:      cfg.AllowedOrigins,
		TrustedProxyCIDRs:   cfg.TrustedProxyCIDRs,
		InitialBalanceCents: cfg.InitialVirtualBalanceCents,
		Logger:              logger,
		Metrics:             metrics,
	})
	apiServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpSrv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	metricsMux := http.NewServeMux()
	metricsMux.Handle("GET /metrics", promhttp.HandlerFor(metrics.Registry, promhttp.HandlerOpts{}))
	metricsServer := &http.Server{
		Addr:              cfg.MetricsAddr,
		Handler:           metricsMux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 3)
	auctionCleaner := service.NewAuctionCleaner(
		biddingEng,
		cfg.AuctionRetentionTTL,
		cfg.AuctionCleanupInterval,
		logger,
		metrics,
	)
	go relay.Run(ctx)
	go auctionCleaner.Run(ctx)
	go func() {
		logger.InfoContext(ctx, "starting gRPC server", slog.String("addr", cfg.GRPCAddr))
		if err := grpcServer.Serve(grpcListener); err != nil {
			errCh <- err
		}
	}()
	go func() {
		logger.InfoContext(ctx, "starting HTTP API server", slog.String("addr", cfg.HTTPAddr))
		if err := apiServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	go func() {
		logger.InfoContext(ctx, "starting Prometheus metrics server", slog.String("addr", cfg.MetricsAddr))
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.InfoContext(ctx, "shutdown signal received")
	case srvErr := <-errCh:
		logger.ErrorContext(ctx, "server error triggering shutdown", slog.String("error", srvErr.Error()))
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	grpcDone := make(chan struct{})
	go func() {
		grpcServer.GracefulStop()
		close(grpcDone)
	}()
	select {
	case <-grpcDone:
	case <-shutdownCtx.Done():
		grpcServer.Stop()
	}

	_ = apiServer.Shutdown(shutdownCtx)
	_ = metricsServer.Shutdown(shutdownCtx)
	logger.Info("core-go shutdown complete")
}

func runHealthcheck(rawURL string) int {
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return 1
	}
	host := parsed.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return 1
	}

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 1
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return 0
	}
	return 1
}
