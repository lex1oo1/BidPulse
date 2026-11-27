package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"
)

type Config struct {
	AppEnv            string
	LogLevel          string
	LogFormat         string
	CoreAPIURL        string
	RealtimeWSURL     string
	ControlAddr       string
	MetricsAddr       string
	BotFleetToken     string
	DemoAdminEmail    string
	DemoAdminPassword string
	ShutdownTimeout   time.Duration
}

func Load(logger *slog.Logger) (Config, error) {
	appEnv := strings.ToLower(getEnv("APP_ENV", "development"))
	if appEnv != "development" && appEnv != "test" && appEnv != "production" {
		return Config{}, fmt.Errorf("invalid APP_ENV %q", appEnv)
	}

	logLevel := strings.ToLower(getEnv("LOG_LEVEL", "info"))
	switch logLevel {
	case "debug", "info", "warn", "warning", "error":
	default:
		return Config{}, fmt.Errorf("invalid LOG_LEVEL %q", logLevel)
	}

	defaultFormat := "text"
	if appEnv == "production" {
		defaultFormat = "json"
	}
	logFormat := strings.ToLower(getEnv("LOG_FORMAT", defaultFormat))
	if logFormat != "json" && logFormat != "text" {
		return Config{}, fmt.Errorf("invalid LOG_FORMAT %q", logFormat)
	}

	token := strings.TrimSpace(os.Getenv("BOT_FLEET_TOKEN"))
	if token == "" {
		if appEnv == "production" {
			return Config{}, fmt.Errorf("BOT_FLEET_TOKEN is required in production")
		}
		buf := make([]byte, 24)
		if _, err := rand.Read(buf); err != nil {
			return Config{}, fmt.Errorf("generate ephemeral BOT_FLEET_TOKEN: %w", err)
		}
		token = hex.EncodeToString(buf)
		if logger != nil {
			logger.Warn("BOT_FLEET_TOKEN unset; generated ephemeral control token", slog.String("app_env", appEnv))
		}
	}

	adminEmail := strings.TrimSpace(os.Getenv("DEMO_ADMIN_EMAIL"))
	adminPw := os.Getenv("DEMO_ADMIN_PASSWORD")
	if appEnv == "production" && (adminEmail == "" || adminPw == "") {
		return Config{}, fmt.Errorf("DEMO_ADMIN_EMAIL and DEMO_ADMIN_PASSWORD are required in production")
	}

	shutdownTimeout, err := time.ParseDuration(getEnv("SHUTDOWN_TIMEOUT", "10s"))
	if err != nil || shutdownTimeout <= 0 {
		return Config{}, fmt.Errorf("invalid SHUTDOWN_TIMEOUT")
	}

	return Config{
		AppEnv:            appEnv,
		LogLevel:          logLevel,
		LogFormat:         logFormat,
		CoreAPIURL:        strings.TrimRight(getEnv("CORE_API_URL", "http://127.0.0.1:8080"), "/"),
		RealtimeWSURL:     getEnv("REALTIME_WS_URL", "ws://127.0.0.1:4000/socket/websocket"),
		ControlAddr:       getEnv("CONTROL_ADDR", "127.0.0.1:8090"),
		MetricsAddr:       getEnv("METRICS_ADDR", "127.0.0.1:9102"),
		BotFleetToken:     token,
		DemoAdminEmail:    adminEmail,
		DemoAdminPassword: adminPw,
		ShutdownTimeout:   shutdownTimeout,
	}, nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
