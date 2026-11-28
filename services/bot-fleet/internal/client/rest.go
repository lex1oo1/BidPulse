package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type AuthResponse struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	CSRFToken   string `json:"csrf_token"`
}

type Auction struct {
	ID                  string `json:"id"`
	Title               string `json:"title"`
	Description         string `json:"description"`
	Condition           string `json:"condition"`
	Currency            string `json:"currency"`
	StartingPriceCents  int64  `json:"starting_price_cents"`
	MinIncrementCents   int64  `json:"min_increment_cents"`
	CurrentPriceCents   int64  `json:"current_price_cents"`
	MinNextBidCents     int64  `json:"min_next_bid_cents"`
	BidCount            int32  `json:"bid_count"`
	CurrentHighBidderID string `json:"current_high_bidder_id"`
	Status              string `json:"status"`
	EndsAt              string `json:"ends_at"`
	Version             int64  `json:"version"`
}

type CreateAuctionRequest struct {
	Title                  string `json:"title"`
	Description            string `json:"description"`
	Condition              string `json:"condition"`
	Currency               string `json:"currency"`
	StartingPriceCents     int64  `json:"starting_price_cents"`
	MinIncrementCents      int64  `json:"min_increment_cents"`
	StartsAt               string `json:"starts_at"`
	EndsAt                 string `json:"ends_at"`
	AntiSnipeWindowSeconds int32  `json:"anti_snipe_window_seconds"`
	AntiSnipeExtendSeconds int32  `json:"anti_snipe_extend_seconds"`
	MaxExtensions          int32  `json:"max_extensions"`
}

type RESTClient struct {
	baseURL    string
	httpClient *http.Client

	mu            sync.Mutex
	sessionCookie *http.Cookie
	csrfToken     string
}

func NewRESTClient(baseURL string) *RESTClient {
	return &RESTClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *RESTClient) Register(ctx context.Context, email, displayName, password string) (AuthResponse, error) {
	var out AuthResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/register", map[string]string{
		"email":        email,
		"display_name": displayName,
		"password":     password,
	}, "", &out)
	if err == nil && out.CSRFToken != "" {
		c.mu.Lock()
		c.csrfToken = out.CSRFToken
		c.mu.Unlock()
	}
	return out, err
}

func (c *RESTClient) Login(ctx context.Context, email, password string) (AuthResponse, error) {
	var out AuthResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email":    email,
		"password": password,
	}, "", &out)
	if err == nil && out.CSRFToken != "" {
		c.mu.Lock()
		c.csrfToken = out.CSRFToken
		c.mu.Unlock()
	}
	return out, err
}

func (c *RESTClient) IssueWSTicket(ctx context.Context) (string, error) {
	var out struct {
		Ticket string `json:"ticket"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/ws-ticket", nil, "", &out); err != nil {
		return "", err
	}
	if out.Ticket == "" {
		return "", fmt.Errorf("empty ws ticket received")
	}
	return out.Ticket, nil
}

func (c *RESTClient) ListActiveAuctions(ctx context.Context) ([]Auction, error) {
	var out struct {
		Auctions []Auction `json:"auctions"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auctions?status=ACTIVE&limit=50", nil, "", &out)
	return out.Auctions, err
}

func (c *RESTClient) CreateAuction(ctx context.Context, req CreateAuctionRequest, idempotencyKey string) (Auction, error) {
	var out Auction
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/admin/auctions", req, idempotencyKey, &out)
	return out, err
}

func (c *RESTClient) FundWalletAdmin(ctx context.Context, userID string, amountCents int64, idempotencyKey string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/admin/wallets/"+url.PathEscape(userID)+"/deposit", map[string]int64{
		"amount_cents": amountCents,
	}, idempotencyKey, nil)
}

func (c *RESTClient) doJSON(ctx context.Context, method, path string, body any, idempotencyKey string, dst any) (retErr error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}

	c.mu.Lock()
	if c.sessionCookie != nil {
		req.AddCookie(c.sessionCookie)
	}
	if method != http.MethodGet && c.csrfToken != "" {
		req.Header.Set("X-CSRF-Token", c.csrfToken)
	}
	c.mu.Unlock()

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil && retErr == nil {
			retErr = closeErr
		}
	}()

	for _, cookie := range resp.Cookies() {
		if cookie.Name == "__Host-bidpulse_session" && cookie.Value != "" {
			c.mu.Lock()
			c.sessionCookie = cookie
			c.mu.Unlock()
		}
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("http %d on %s %s: %s", resp.StatusCode, method, path, string(respBytes))
	}
	if dst != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, dst); err != nil {
			return fmt.Errorf("decode response on %s: %w", path, err)
		}
	}
	return nil
}
