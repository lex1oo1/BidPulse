package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/config"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/observability"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/orchestrator"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/server"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/strategy"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	healthcheckURL := flag.String("healthcheck", "", "run HTTP GET health probe against a loopback URL and exit")
	autoStart := flag.Bool("auto-start", false, "automatically start Demo Mode on startup")
	auctionCount := flag.Int("auctions", 3, "number of auctions to seed on auto-start")
	botCount := flag.Int("bots", 6, "number of bot workers on auto-start")
	paceFlag := flag.String("pace", "normal", "demo pace: slow, normal, or intense")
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
		logger.Error("failed to load bot-fleet config", slog.String("error", err.Error()))
		os.Exit(1)
	}
	logger = observability.NewLoggerWithOptions(os.Stdout, observability.LoggerOptions{
		Level:  observability.ParseLevel(cfg.LogLevel),
		Format: cfg.LogFormat,
	})
	slog.SetDefault(logger)

	metrics := observability.NewMetrics()
	orch := orchestrator.New(cfg, logger, metrics)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ctrlSrv := server.NewControlServer(orch, cfg.BotFleetToken, metrics)
	apiServer := &http.Server{
		Addr:              cfg.ControlAddr,
		Handler:           ctrlSrv.Handler(),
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

	errCh := make(chan error, 2)
	go func() {
		logger.InfoContext(ctx, "starting bot-fleet control API", slog.String("addr", cfg.ControlAddr))
		if err := apiServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	go func() {
		logger.InfoContext(ctx, "starting bot-fleet metrics server", slog.String("addr", cfg.MetricsAddr))
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	if *autoStart {
		go func() {
			if _, err := orch.Start(ctx, orchestrator.StartConfig{
				AuctionCount: *auctionCount,
				BotCount:     *botCount,
				Pace:         strategy.Pace(*paceFlag),
			}); err != nil {
				logger.ErrorContext(ctx, "auto-start demo failed", slog.String("error", err.Error()))
			}
		}()
	}

	select {
	case <-ctx.Done():
		logger.InfoContext(ctx, "shutdown signal received")
	case srvErr := <-errCh:
		logger.ErrorContext(ctx, "server error", slog.String("error", srvErr.Error()))
		stop()
	}

	orch.Stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	_ = apiServer.Shutdown(shutdownCtx)
	_ = metricsServer.Shutdown(shutdownCtx)
	logger.Info("bot-fleet shutdown complete")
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
