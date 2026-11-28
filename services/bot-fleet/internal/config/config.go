package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/url"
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
	} else if appEnv == "production" && len(token) < 32 {
		return Config{}, fmt.Errorf("BOT_FLEET_TOKEN must be at least 32 characters in production")
	}

	adminEmail := strings.TrimSpace(os.Getenv("DEMO_ADMIN_EMAIL"))
	adminPw := os.Getenv("DEMO_ADMIN_PASSWORD")
	if appEnv == "production" && (adminEmail == "" || adminPw == "") {
		return Config{}, fmt.Errorf("DEMO_ADMIN_EMAIL and DEMO_ADMIN_PASSWORD are required in production")
	}

	coreAPIURL := strings.TrimRight(getEnv("CORE_API_URL", "http://127.0.0.1:8080"), "/")
	if err := validateEndpointURL(coreAPIURL, appEnv, []string{"http", "https"}, []string{"https"}, "CORE_API_URL"); err != nil {
		return Config{}, err
	}

	realtimeWSURL := getEnv("REALTIME_WS_URL", "ws://127.0.0.1:4000/socket/websocket")
	if err := validateEndpointURL(realtimeWSURL, appEnv, []string{"ws", "wss"}, []string{"wss"}, "REALTIME_WS_URL"); err != nil {
		return Config{}, err
	}

	shutdownTimeout, err := time.ParseDuration(getEnv("SHUTDOWN_TIMEOUT", "10s"))
	if err != nil || shutdownTimeout <= 0 {
		return Config{}, fmt.Errorf("invalid SHUTDOWN_TIMEOUT")
	}

	return Config{
		AppEnv:            appEnv,
		LogLevel:          logLevel,
		LogFormat:         logFormat,
		CoreAPIURL:        coreAPIURL,
		RealtimeWSURL:     realtimeWSURL,
		ControlAddr:       getEnv("CONTROL_ADDR", "127.0.0.1:8090"),
		MetricsAddr:       getEnv("METRICS_ADDR", "127.0.0.1:9102"),
		BotFleetToken:     token,
		DemoAdminEmail:    adminEmail,
		DemoAdminPassword: adminPw,
		ShutdownTimeout:   shutdownTimeout,
	}, nil
}

func validateEndpointURL(raw, appEnv string, nonProdSchemes, prodSchemes []string, name string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("invalid %s URL", name)
	}
	allowed := nonProdSchemes
	if appEnv == "production" {
		allowed = prodSchemes
	}
	for _, s := range allowed {
		if strings.EqualFold(parsed.Scheme, s) {
			return nil
		}
	}
	return fmt.Errorf("%s must use %s in %s", name, strings.Join(allowed, "/"), appEnv)
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
