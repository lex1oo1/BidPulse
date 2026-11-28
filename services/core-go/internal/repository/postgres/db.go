package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ValidateProductionTLS verifies that the PostgreSQL connection string requires
// certificate verification and mTLS client credentials in production.
func ValidateProductionTLS(databaseURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(databaseURL))
	if err != nil {
		return fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	q := parsed.Query()
	sslMode := strings.ToLower(strings.TrimSpace(q.Get("sslmode")))
	if sslMode == "" {
		sslMode = strings.ToLower(strings.TrimSpace(os.Getenv("PGSSLMODE")))
	}
	if sslMode != "verify-full" && sslMode != "verify-ca" {
		return errors.New("DATABASE_URL must enforce sslmode=verify-full (or verify-ca) in production")
	}

	sslCert := strings.TrimSpace(q.Get("sslcert"))
	if sslCert == "" {
		sslCert = strings.TrimSpace(os.Getenv("PGSSLCERT"))
	}
	sslKey := strings.TrimSpace(q.Get("sslkey"))
	if sslKey == "" {
		sslKey = strings.TrimSpace(os.Getenv("PGSSLKEY"))
	}
	if sslCert == "" || sslKey == "" {
		return errors.New("DATABASE_URL must provide mTLS client certificate and key (sslcert/sslkey or PGSSLCERT/PGSSLKEY) in production")
	}
	return nil
}

type Store struct {
	Pool *pgxpool.Pool
}

func NewPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = 30
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return pool, nil
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{Pool: pool}
}

func (s *Store) Ping(ctx context.Context) error {
	return s.Pool.Ping(ctx)
}

func withTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.ReadCommitted,
	})
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return fmt.Errorf("set lock_timeout: %w", err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '5s'"); err != nil {
		return fmt.Errorf("set statement_timeout: %w", err)
	}

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
