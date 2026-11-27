package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppEnv                     string
	LogLevel                   string
	LogFormat                  string
	HTTPAddr                   string
	GRPCAddr                   string
	MetricsAddr                string
	DatabaseURL                string
	RedisAddr                  string
	RedisPassword              string
	SMTPHost                   string
	SMTPPort                   int
	SMTPFrom                   string
	BotFleetURL                string
	BotFleetToken              string
	AllowedOrigins             []string
	SessionHashPepper          []byte
	WebhookEncryptionKey       []byte
	SessionTTL                 time.Duration
	WSTicketTTL                time.Duration
	ShutdownTimeout            time.Duration
	CookieSecure               bool
	InitialVirtualBalanceCents int64
}

func Load(logger *slog.Logger) (Config, error) {
	appEnv := strings.ToLower(getEnvOrDefault("APP_ENV", "development"))
	if appEnv != "development" && appEnv != "test" && appEnv != "production" {
		return Config{}, fmt.Errorf("invalid APP_ENV %q: must be development, test, or production", appEnv)
	}

	logLevel := strings.ToLower(getEnvOrDefault("LOG_LEVEL", "info"))
	switch logLevel {
	case "debug", "info", "warn", "warning", "error":
	default:
		return Config{}, fmt.Errorf("invalid LOG_LEVEL %q: must be debug, info, warn, or error", logLevel)
	}

	defaultFormat := "text"
	if appEnv == "production" {
		defaultFormat = "json"
	}
	logFormat := strings.ToLower(getEnvOrDefault("LOG_FORMAT", defaultFormat))
	if logFormat != "json" && logFormat != "text" {
		return Config{}, fmt.Errorf("invalid LOG_FORMAT %q: must be json or text", logFormat)
	}

	smtpPort, err := parsePositiveInt(getEnvOrDefault("SMTP_PORT", "1025"), "SMTP_PORT")
	if err != nil {
		return Config{}, err
	}
	sessionTTL, err := parseDuration(getEnvOrDefault("SESSION_TTL", "24h"), "SESSION_TTL")
	if err != nil {
		return Config{}, err
	}
	wsTicketTTL, err := parseDuration(getEnvOrDefault("WS_TICKET_TTL", "30s"), "WS_TICKET_TTL")
	if err != nil {
		return Config{}, err
	}
	shutdownTimeout, err := parseDuration(getEnvOrDefault("SHUTDOWN_TIMEOUT", "15s"), "SHUTDOWN_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cookieSecure := appEnv == "production"
	if rawCookieSecure := strings.TrimSpace(os.Getenv("COOKIE_SECURE")); rawCookieSecure != "" {
		parsed, parseErr := strconv.ParseBool(rawCookieSecure)
		if parseErr != nil {
			return Config{}, fmt.Errorf("invalid COOKIE_SECURE %q: %w", rawCookieSecure, parseErr)
		}
		cookieSecure = parsed
	}

	var initialBalanceCents int64
	if appEnv != "production" {
		initialBalanceCents = 1_000_000
	}
	if rawInitBal := strings.TrimSpace(os.Getenv("INITIAL_VIRTUAL_BALANCE_CENTS")); rawInitBal != "" {
		parsedBal, parseErr := strconv.ParseInt(rawInitBal, 10, 64)
		if parseErr != nil || parsedBal < 0 {
			return Config{}, fmt.Errorf("invalid INITIAL_VIRTUAL_BALANCE_CENTS %q", rawInitBal)
		}
		initialBalanceCents = parsedBal
	}

	pepper, err := resolveSecretBytes(
		os.Getenv("SESSION_HASH_PEPPER"),
		"SESSION_HASH_PEPPER",
		appEnv,
		32,
		logger,
	)
	if err != nil {
		return Config{}, err
	}

	webhookKey, err := resolveSecretBytes(
		os.Getenv("WEBHOOK_ENCRYPTION_KEY"),
		"WEBHOOK_ENCRYPTION_KEY",
		appEnv,
		32,
		logger,
	)
	if err != nil {
		return Config{}, err
	}
	if len(webhookKey) != 32 {
		return Config{}, errors.New("WEBHOOK_ENCRYPTION_KEY must resolve to exactly 32 bytes")
	}

	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if appEnv == "production" && dbURL == "" {
		return Config{}, errors.New("DATABASE_URL is required in production")
	}

	originsRaw := getEnvOrDefault("ALLOWED_ORIGINS", "http://127.0.0.1:3000,http://localhost:3000")
	var allowedOrigins []string
	for _, item := range strings.Split(originsRaw, ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" {
			allowedOrigins = append(allowedOrigins, trimmed)
		}
	}

	return Config{
		AppEnv:                     appEnv,
		LogLevel:                   logLevel,
		LogFormat:                  logFormat,
		HTTPAddr:                   getEnvOrDefault("HTTP_ADDR", "127.0.0.1:8080"),
		GRPCAddr:                   getEnvOrDefault("GRPC_ADDR", "127.0.0.1:9090"),
		MetricsAddr:                getEnvOrDefault("METRICS_ADDR", "127.0.0.1:9100"),
		DatabaseURL:                dbURL,
		RedisAddr:                  strings.TrimSpace(os.Getenv("REDIS_ADDR")),
		RedisPassword:              os.Getenv("REDIS_PASSWORD"),
		SMTPHost:                   getEnvOrDefault("SMTP_HOST", "127.0.0.1"),
		SMTPPort:                   smtpPort,
		SMTPFrom:                   getEnvOrDefault("SMTP_FROM", "noreply@bidpulse.local"),
		BotFleetURL:                strings.TrimSpace(os.Getenv("BOT_FLEET_URL")),
		BotFleetToken:              strings.TrimSpace(os.Getenv("BOT_FLEET_TOKEN")),
		AllowedOrigins:             allowedOrigins,
		SessionHashPepper:          pepper,
		WebhookEncryptionKey:       webhookKey,
		SessionTTL:                 sessionTTL,
		WSTicketTTL:                wsTicketTTL,
		ShutdownTimeout:            shutdownTimeout,
		CookieSecure:               cookieSecure,
		InitialVirtualBalanceCents: initialBalanceCents,
	}, nil
}

func resolveSecretBytes(raw, envName, appEnv string, expectedLen int, logger *slog.Logger) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if appEnv == "production" {
			return nil, fmt.Errorf("%s is required in production", envName)
		}
		buf := make([]byte, expectedLen)
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate ephemeral %s: %w", envName, err)
		}
		if logger != nil {
			logger.Warn("generating ephemeral secret; instances will not share key material",
				slog.String("secret_name", envName),
				slog.String("app_env", appEnv),
			)
		}
		return buf, nil
	}

	if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) >= expectedLen {
		return decoded[:expectedLen], nil
	}
	rawBytes := []byte(trimmed)
	if len(rawBytes) < expectedLen {
		return nil, fmt.Errorf("%s must be at least %d bytes (or %d hex chars)", envName, expectedLen, expectedLen*2)
	}
	return rawBytes[:expectedLen], nil
}

func getEnvOrDefault(key, fallback string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	return fallback
}

func parsePositiveInt(raw, name string) (int, error) {
	val, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || val <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return val, nil
}

func parseDuration(raw, name string) (time.Duration, error) {
	val, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || val <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return val, nil
}
