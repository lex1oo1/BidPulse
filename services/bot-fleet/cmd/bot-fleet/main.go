package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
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
	autoStart := flag.Bool("auto-start", false, "automatically start Demo Mode on startup")
	auctionCount := flag.Int("auctions", 3, "number of auctions to seed on auto-start")
	botCount := flag.Int("bots", 6, "number of bot workers on auto-start")
	paceFlag := flag.String("pace", "normal", "demo pace: slow, normal, or intense")
	flag.Parse()

	logger := observability.NewLogger(os.Stdout, slog.LevelInfo)
	cfg, err := config.Load(logger)
	if err != nil {
		logger.Error("failed to load bot-fleet config", slog.String("error", err.Error()))
		os.Exit(1)
	}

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
	}

	metricsMux := http.NewServeMux()
	metricsMux.Handle("GET /metrics", promhttp.HandlerFor(metrics.Registry, promhttp.HandlerOpts{}))
	metricsServer := &http.Server{
		Addr:              cfg.MetricsAddr,
		Handler:           metricsMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		logger.Info("starting bot-fleet control API", slog.String("addr", cfg.ControlAddr))
		if err := apiServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	go func() {
		logger.Info("starting bot-fleet metrics server", slog.String("addr", cfg.MetricsAddr))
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
				logger.Error("auto-start demo failed", slog.String("error", err.Error()))
			}
		}()
	}

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case srvErr := <-errCh:
		logger.Error("server error", slog.String("error", srvErr.Error()))
		stop()
	}

	orch.Stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	_ = apiServer.Shutdown(shutdownCtx)
	_ = metricsServer.Shutdown(shutdownCtx)
	logger.Info("bot-fleet shutdown complete")
}
