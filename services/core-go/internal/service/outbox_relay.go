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

func (s *SMTPEmailSender) Send(_ context.Context, to, subject, body string) error {
	cleanTo := strings.ReplaceAll(strings.ReplaceAll(to, "\r", ""), "\n", "")
	cleanSubject := strings.ReplaceAll(strings.ReplaceAll(subject, "\r", ""), "\n", "")
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		s.From, cleanTo, cleanSubject, body)
	return smtp.SendMail(s.Addr, nil, s.From, []string{cleanTo}, []byte(msg))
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
		repo:        repo,
		pool:        pool,
		publisher:   publisher,
		emailSender: emailSender,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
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

	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()

	for {
		if err := r.ProcessOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
			r.logger.ErrorContext(ctx, "outbox relay sweep error", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-wakeupCh:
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
	for _, d := range deliveries {
		var sendErr error
		switch d.Channel {
		case domain.ChannelEmail:
			if r.emailSender == nil {
				continue
			}
			sendErr = r.emailSender.Send(ctx, d.Destination, d.Title, d.Body)
		case domain.ChannelWebhook:
			sendErr = r.sendWebhook(ctx, d)
		default:
			continue
		}

		if sendErr != nil {
			attempt := d.AttemptCount + 1
			dead := attempt >= d.MaxAttempts
			nextAt := time.Now().UTC().Add(backoffWithJitter(r.baseBackoff, attempt))
			_ = r.repo.MarkDeliveryFailed(ctx, d.ID, sendErr.Error(), nextAt, dead)
			if r.metrics != nil {
				r.metrics.OutboxDeliveryAttempts.WithLabelValues(string(d.Channel), "failed").Inc()
			}
			continue
		}
		_ = r.repo.MarkDeliverySucceeded(ctx, d.ID)
		if r.metrics != nil {
			r.metrics.OutboxDeliveryAttempts.WithLabelValues(string(d.Channel), "delivered").Inc()
		}
	}
	return nil
}

func (r *OutboxRelay) sendWebhook(ctx context.Context, d domain.NotificationDelivery) error {
	parsed, err := url.Parse(d.Destination)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return errors.New("invalid webhook destination URL")
	}
	if !r.allowLocal {
		if err := validatePublicWebhookHost(ctx, parsed.Hostname()); err != nil {
			return err
		}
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

func validatePublicWebhookHost(ctx context.Context, host string) error {
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("resolve webhook host: %w", err)
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return errors.New("webhook host resolves to disallowed private/loopback IP")
		}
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
