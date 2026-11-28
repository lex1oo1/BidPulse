package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

type PhoenixEvent struct {
	Topic   string
	Event   string
	Payload json.RawMessage
}

type PhoenixClient struct {
	wsURL string
	rest  *RESTClient

	connMu  sync.Mutex
	writeMu sync.Mutex
	conn    *websocket.Conn

	refSeq    atomic.Int64
	joinMu    sync.Mutex
	joinRefs  map[string]string
	pendingMu sync.Mutex
	pending   map[string]chan json.RawMessage
	eventsCh  chan PhoenixEvent
	doneCh    chan struct{}
	closeOnce sync.Once
}

func NewPhoenixClient(wsURL string, rest *RESTClient) *PhoenixClient {
	return &PhoenixClient{
		wsURL:    wsURL,
		rest:     rest,
		joinRefs: make(map[string]string),
		pending:  make(map[string]chan json.RawMessage),
		eventsCh: make(chan PhoenixEvent, 64),
		doneCh:   make(chan struct{}),
	}
}

func (p *PhoenixClient) Events() <-chan PhoenixEvent {
	return p.eventsCh
}

func (p *PhoenixClient) Connect(ctx context.Context) error {
	ticket, err := p.rest.IssueWSTicket(ctx)
	if err != nil {
		return fmt.Errorf("issue ws ticket: %w", err)
	}

	u, err := url.Parse(p.wsURL)
	if err != nil {
		return fmt.Errorf("parse ws url: %w", err)
	}
	q := u.Query()
	q.Set("vsn", "2.0.0")
	u.RawQuery = q.Encode()

	dialer := websocket.Dialer{
		HandshakeTimeout: 8 * time.Second,
		Subprotocols:     []string{"bidpulse.v1", "bidpulse-ticket." + ticket},
	}
	conn, _, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			if parsedErrURL, parseErr := url.Parse(urlErr.URL); parseErr == nil {
				parsedErrURL.RawQuery = ""
				urlErr.URL = parsedErrURL.String()
			} else {
				urlErr.URL = "[REDACTED]"
			}
		}
		return fmt.Errorf("dial websocket: %w", err)
	}

	conn.SetReadLimit(1 << 20)
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	})

	p.connMu.Lock()
	p.conn = conn
	p.connMu.Unlock()

	go p.readLoop(ctx, conn)
	go p.heartbeatLoop(ctx)
	return nil
}

func (p *PhoenixClient) Join(ctx context.Context, topic string) (json.RawMessage, error) {
	ref := p.nextRef()
	resp, err := p.call(ctx, ref, ref, topic, "phx_join", map[string]any{})
	if err == nil {
		p.joinMu.Lock()
		p.joinRefs[topic] = ref
		p.joinMu.Unlock()
	}
	return resp, err
}

func (p *PhoenixClient) PlaceBid(ctx context.Context, auctionID string, amountCents int64, idempotencyKey string) (json.RawMessage, error) {
	ref := p.nextRef()
	topic := "auction:" + auctionID
	p.joinMu.Lock()
	joinRef := p.joinRefs[topic]
	p.joinMu.Unlock()
	return p.call(ctx, joinRef, ref, topic, "place_bid", map[string]any{
		"amount_cents":    amountCents,
		"idempotency_key": idempotencyKey,
	})
}

func (p *PhoenixClient) Close() {
	p.closeOnce.Do(func() {
		close(p.doneCh)
		p.connMu.Lock()
		conn := p.conn
		p.conn = nil
		p.connMu.Unlock()
		if conn != nil {
			p.writeMu.Lock()
			_ = conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bot_shutdown"),
				time.Now().Add(time.Second),
			)
			p.writeMu.Unlock()
			_ = conn.Close()
		}
	})
}

func (p *PhoenixClient) call(ctx context.Context, joinRef, ref, topic, event string, payload any) (json.RawMessage, error) {
	ch := make(chan json.RawMessage, 1)
	p.pendingMu.Lock()
	p.pending[ref] = ch
	p.pendingMu.Unlock()

	defer func() {
		p.pendingMu.Lock()
		delete(p.pending, ref)
		p.pendingMu.Unlock()
	}()

	var joinVal any
	if joinRef != "" {
		joinVal = joinRef
	}
	frame := []any{joinVal, ref, topic, event, payload}
	if err := p.sendJSON(frame); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.doneCh:
		return nil, errors.New("websocket closed")
	case raw := <-ch:
		var reply struct {
			Status   string          `json:"status"`
			Response json.RawMessage `json:"response"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			return nil, fmt.Errorf("decode phx_reply: %w", err)
		}
		if reply.Status != "ok" {
			return reply.Response, fmt.Errorf("channel %s:%s returned %s: %s", topic, event, reply.Status, string(reply.Response))
		}
		return reply.Response, nil
	case <-time.After(6 * time.Second):
		return nil, fmt.Errorf("timeout waiting for %s:%s reply", topic, event)
	}
}

func (p *PhoenixClient) sendJSON(frame any) error {
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	p.connMu.Lock()
	conn := p.conn
	p.connMu.Unlock()
	if conn == nil {
		return errors.New("not connected")
	}

	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteMessage(websocket.TextMessage, raw)
}

func (p *PhoenixClient) readLoop(ctx context.Context, conn *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.doneCh:
			return
		default:
		}

		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))

		var frame []json.RawMessage
		if err := json.Unmarshal(msg, &frame); err != nil || len(frame) < 5 {
			continue
		}

		var ref, topic, event string
		_ = json.Unmarshal(frame[1], &ref)
		_ = json.Unmarshal(frame[2], &topic)
		_ = json.Unmarshal(frame[3], &event)

		if event == "phx_reply" && ref != "" {
			p.pendingMu.Lock()
			ch, ok := p.pending[ref]
			p.pendingMu.Unlock()
			if ok {
				select {
				case ch <- frame[4]:
				default:
				}
			}
			continue
		}

		select {
		case p.eventsCh <- PhoenixEvent{Topic: topic, Event: event, Payload: frame[4]}:
		default:
		}
	}
}

func (p *PhoenixClient) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.doneCh:
			return
		case <-ticker.C:
			_ = p.sendJSON([]any{nil, p.nextRef(), "phoenix", "heartbeat", map[string]any{}})
		}
	}
}

func (p *PhoenixClient) nextRef() string {
	return fmt.Sprintf("%d", p.refSeq.Add(1))
}
