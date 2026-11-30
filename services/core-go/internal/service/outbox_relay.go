package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type PubSubPublisher interface {
	Publish(ctx context.Context, channel string, payload []byte) error
}

type EmailSender interface {
	Send(ctx context.Context, to, subject, body string) error
}

type RedisPublisher struct {
	client *redis.Client
}

func NewRedisPublisher(client *redis.Client) *RedisPublisher {
	return &RedisPublisher{client: client}
}

func (p *RedisPublisher) Publish(ctx context.Context, channel string, payload []byte) error {
	return p.client.Publish(ctx, channel, payload).Err()
}

type SMTPEmailSender struct {
	Addr string
	From string
}

func (s *SMTPEmailSender) Send(ctx context.Context, to, subject, body string) error {
	cleanTo := strings.ReplaceAll(strings.ReplaceAll(to, "\r", ""), "\n", "")
	cleanSubject := strings.ReplaceAll(strings.ReplaceAll(subject, "\r", ""), "\n", "")
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		s.From, cleanTo, cleanSubject, body)

	host, _, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return fmt.Errorf("parse smtp addr: %w", err)
	}
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(dialCtx, "tcp", s.Addr)
	if err != nil {
		return fmt.Errorf("dial smtp: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("init smtp client: %w", err)
	}
	defer func() { _ = client.Close() }()

	if err := client.Hello("localhost"); err != nil {
		return fmt.Errorf("smtp hello: %w", err)
	}
	if err := client.Mail(s.From); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(cleanTo); err != nil {
		return fmt.Errorf("smtp rcpt to: %w", err)
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := wc.Write([]byte(msg)); err != nil {
		_ = wc.Close()
		return fmt.Errorf("smtp write body: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("smtp close data: %w", err)
	}
	return client.Quit()
}

type OutboxRelay struct {
	repo          repository.OutboxRepository
	pool          *pgxpool.Pool
	publisher     PubSubPublisher
	emailSender   EmailSender
	httpClient    *http.Client
	encryptionKey []byte
	allowLocal    bool
	logger        *slog.Logger
	metrics       *observability.Metrics
	pollInterval  time.Duration
	leaseDuration time.Duration
	baseBackoff   time.Duration
}

func NewOutboxRelay(
	repo repository.OutboxRepository,
	pool *pgxpool.Pool,
	publisher PubSubPublisher,
	emailSender EmailSender,
	encryptionKey []byte,
	allowLocalWebhooks bool,
	logger *slog.Logger,
	metrics *observability.Metrics,
) *OutboxRelay {
	return &OutboxRelay{
		repo:          repo,
		pool:          pool,
		publisher:     publisher,
		emailSender:   emailSender,
		httpClient:    NewSafeWebhookHTTPClient(allowLocalWebhooks),
		encryptionKey: encryptionKey,
		allowLocal:    allowLocalWebhooks,
		logger:        logger,
		metrics:       metrics,
		pollInterval:  250 * time.Millisecond,
		leaseDuration: 30 * time.Second,
		baseBackoff:   500 * time.Millisecond,
	}
}

func (r *OutboxRelay) SetHTTPClient(client *http.Client) {
	if client != nil {
		r.httpClient = client
	}
}

func (r *OutboxRelay) Run(ctx context.Context) {
	wakeupCh := make(chan struct{}, 1)
	if r.pool != nil {
		go r.listenLoop(ctx, wakeupCh)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.runExternalDeliveryLoop(ctx)
	}()

	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()

	for {
		if r.metrics != nil {
			if pending, err := r.repo.CountPending(ctx); err == nil {
				r.metrics.OutboxPending.Set(float64(pending))
			}
		}
		if err := r.processOutboxEvents(ctx); err != nil && !errors.Is(err, context.Canceled) {
			r.logger.ErrorContext(ctx, "outbox relay pubsub sweep error", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-wakeupCh:
		case <-ticker.C:
		}
	}
}

func (r *OutboxRelay) runExternalDeliveryLoop(ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		if err := r.processExternalDeliveries(ctx); err != nil && !errors.Is(err, context.Canceled) {
			r.logger.ErrorContext(ctx, "outbox relay external delivery error", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *OutboxRelay) listenLoop(ctx context.Context, wakeupCh chan<- struct{}) {
	for ctx.Err() == nil {
		conn, err := r.pool.Acquire(ctx)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}

		if _, err := conn.Exec(ctx, "LISTEN outbox_wakeup"); err != nil {
			conn.Release()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}

		for ctx.Err() == nil {
			if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
				break
			}
			select {
			case wakeupCh <- struct{}{}:
			default:
			}
		}
		conn.Release()
	}
}

func (r *OutboxRelay) ProcessOnce(ctx context.Context) error {
	if r.metrics != nil {
		if pending, err := r.repo.CountPending(ctx); err == nil {
			r.metrics.OutboxPending.Set(float64(pending))
		}
	}

	if err := r.processOutboxEvents(ctx); err != nil {
		return err
	}
	return r.processExternalDeliveries(ctx)
}

func (r *OutboxRelay) processOutboxEvents(ctx context.Context) error {
	events, err := r.repo.ClaimPendingBatch(ctx, 100, r.leaseDuration)
	if err != nil {
		return err
	}
	for _, ev := range events {
		envelope, err := json.Marshal(map[string]any{
			"schema_version": "1.0.0",
			"event_id":       ev.EventID.String(),
			"event_type":     ev.EventType,
			"timestamp":      ev.CreatedAt.UTC().Format(time.RFC3339Nano),
			"trace_id":       ev.TraceID,
			"payload":        json.RawMessage(ev.Payload),
		})
		if err != nil {
			_ = r.repo.MarkFailed(ctx, ev.ID, err.Error(), time.Now().UTC(), true)
			continue
		}

		if r.publisher == nil {
			_ = r.repo.MarkPublished(ctx, ev.ID)
			continue
		}

		if pubErr := r.publisher.Publish(ctx, ev.RoutingKey, envelope); pubErr != nil {
			attempt := ev.AttemptCount + 1
			dead := attempt >= ev.MaxAttempts
			nextAt := time.Now().UTC().Add(backoffWithJitter(r.baseBackoff, attempt))
			_ = r.repo.MarkFailed(ctx, ev.ID, pubErr.Error(), nextAt, dead)
			if r.metrics != nil {
				r.metrics.OutboxDeliveryAttempts.WithLabelValues("pubsub", "failed").Inc()
			}
			continue
		}
		_ = r.repo.MarkPublished(ctx, ev.ID)
		if r.metrics != nil {
			r.metrics.OutboxDeliveryAttempts.WithLabelValues("pubsub", "delivered").Inc()
		}
	}
	return nil
}

func (r *OutboxRelay) processExternalDeliveries(ctx context.Context) error {
	deliveries, err := r.repo.ClaimPendingDeliveries(ctx, 50)
	if err != nil {
		return err
	}
	if len(deliveries) == 0 {
		return nil
	}

	const maxWorkers = 4
	sem := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup

	for _, delivery := range deliveries {
		d := delivery
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() {
				<-sem
				wg.Done()
			}()

			var sendErr error
			switch d.Channel {
			case domain.ChannelEmail:
				if r.emailSender == nil {
					return
				}
				sendErr = r.emailSender.Send(ctx, d.Destination, d.Title, d.Body)
			case domain.ChannelWebhook:
				sendErr = r.sendWebhook(ctx, d)
			default:
				return
			}

			if sendErr != nil {
				attempt := d.AttemptCount + 1
				dead := attempt >= d.MaxAttempts
				nextAt := time.Now().UTC().Add(backoffWithJitter(r.baseBackoff, attempt))
				_ = r.repo.MarkDeliveryFailed(ctx, d.ID, sanitizeDeliveryError(sendErr), nextAt, dead)
				if r.metrics != nil {
					r.metrics.OutboxDeliveryAttempts.WithLabelValues(string(d.Channel), "failed").Inc()
				}
				return
			}
			_ = r.repo.MarkDeliverySucceeded(ctx, d.ID)
			if r.metrics != nil {
				r.metrics.OutboxDeliveryAttempts.WithLabelValues(string(d.Channel), "delivered").Inc()
			}
		}()
	}
	wg.Wait()
	return nil
}

func sanitizeDeliveryError(err error) string {
	if err == nil {
		return ""
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if parsed, parseErr := url.Parse(urlErr.URL); parseErr == nil {
			parsed.User = nil
			parsed.RawQuery = ""
			parsed.Fragment = ""
			urlErr.URL = parsed.String()
		} else {
			urlErr.URL = "[REDACTED]"
		}
	}
	msg := err.Error()
	if len(msg) > 512 {
		return msg[:512]
	}
	return msg
}

func (r *OutboxRelay) sendWebhook(ctx context.Context, d domain.NotificationDelivery) error {
	if _, err := ValidateWebhookURL(d.Destination, r.allowLocal); err != nil {
		return err
	}

	body, err := json.Marshal(map[string]any{
		"notification_id": d.NotificationID.String(),
		"type":            d.NotificationType,
		"title":           d.Title,
		"body":            d.Body,
		"metadata":        json.RawMessage(d.Metadata),
		"timestamp":       time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Destination, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if len(d.WebhookSecret) > 0 && len(r.encryptionKey) == 32 {
		secret, err := security.DecryptSecret(d.WebhookSecret, r.encryptionKey)
		if err != nil {
			return fmt.Errorf("decrypt webhook secret: %w", err)
		}
		req.Header.Set("X-BidPulse-Signature-256", security.SignWebhookPayload(secret, body))
	}

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	return nil
}

func backoffWithJitter(base time.Duration, attempt int32) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 6 {
		shift = 6
	}
	d := base * time.Duration(1<<shift)
	if d > 60*time.Second {
		d = 60 * time.Second
	}
	n, err := rand.Int(rand.Reader, big.NewInt(250))
	if err != nil {
		return d
	}
	return d + time.Duration(n.Int64())*time.Millisecond
}
