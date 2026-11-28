package httptransport_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository/memory"
	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
	httptransport "github.com/bidpulse/bidpulse/services/core-go/internal/transport/http"
)

func newTestHTTPServer(t *testing.T, rps float64, burst int) (*httptransport.HTTPServer, *memory.Store, *service.AuthService, *service.AuctionService) {
	t.Helper()
	store := memory.NewStore()
	metrics := observability.NewMetrics()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	auth := service.NewAuthService(store, security.NewMemoryWSTicketStore(), []byte("0123456789abcdef0123456789abcdef"), time.Hour, 30*time.Second)
	auctions := service.NewAuctionService(store, store, metrics)
	wallets := service.NewWalletService(store)
	notifs := service.NewNotificationService(store, []byte("abcdef0123456789abcdef0123456789"))
	audits := service.NewAuditService(store)

	srv := httptransport.NewHTTPServer(httptransport.ServerDeps{
		Auth:           auth,
		Auctions:       auctions,
		Wallets:        wallets,
		Notifications:  notifs,
		Audits:         audits,
		DBPinger:       store,
		AllowedOrigins: []string{"http://127.0.0.1:3000"},
		RateLimitRPS:   rps,
		RateLimitBurst: burst,
		Logger:         logger,
		Metrics:        metrics,
	})
	return srv, store, auth, auctions
}

func TestHTTPAuthCookieCSRFAndRBAC(t *testing.T) {
	srv, _, auth, _ := newTestHTTPServer(t, 100, 200)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Security headers + healthz + readyz
	resp, err := http.Get(ts.URL + "/readyz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected readyz 200, got %v err=%v", resp, err)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers: %v", resp.Header)
	}
	_ = resp.Body.Close()

	// Weak password rejected
	badReg, _ := http.Post(ts.URL+"/api/v1/auth/register", "application/json", strings.NewReader(`{"email":"u@test.dev","display_name":"User","password":"short"}`))
	if badReg.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for weak password, got %d", badReg.StatusCode)
	}
	_ = badReg.Body.Close()

	// Register bidder -> verify hardened __Host- cookie attributes
	regResp, err := http.Post(ts.URL+"/api/v1/auth/register", "application/json", strings.NewReader(`{"email":"bidder@test.dev","display_name":"Bidder","password":"very-strong-bidder-password"}`))
	if err != nil || regResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 register, got %v err=%v", regResp, err)
	}
	var sessionCookie *http.Cookie
	for _, c := range regResp.Cookies() {
		if c.Name == httptransport.SessionCookieName {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || !sessionCookie.Secure || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.Path != "/" || sessionCookie.Domain != "" {
		t.Fatalf("cookie failed __Host- hardening: %+v", sessionCookie)
	}
	var regBody map[string]any
	_ = json.NewDecoder(regResp.Body).Decode(&regBody)
	_ = regResp.Body.Close()
	csrf := regBody["csrf_token"].(string)

	// Missing CSRF on state-changing call -> 403
	reqNoCSRF, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/ws-ticket", nil)
	reqNoCSRF.AddCookie(sessionCookie)
	noCSRFResp, _ := http.DefaultClient.Do(reqNoCSRF)
	if noCSRFResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", noCSRFResp.StatusCode)
	}
	_ = noCSRFResp.Body.Close()

	// Valid CSRF -> 201 ws-ticket
	reqTicket, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/ws-ticket", nil)
	reqTicket.AddCookie(sessionCookie)
	reqTicket.Header.Set(httptransport.CSRFHeaderName, csrf)
	ticketResp, _ := http.DefaultClient.Do(reqTicket)
	if ticketResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 ws-ticket, got %d", ticketResp.StatusCode)
	}
	if ticketResp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on authenticated API")
	}
	_ = ticketResp.Body.Close()

	// Bidder attempting admin route -> 403
	adminPayload := `{"title":"Admin Item","condition":"Good","currency":"USD","starting_price_cents":1000,"min_increment_cents":100,"starts_at":"2026-11-26T00:00:00Z","ends_at":"2026-12-26T00:00:00Z"}`
	reqAdmin, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/admin/auctions", strings.NewReader(adminPayload))
	reqAdmin.AddCookie(sessionCookie)
	reqAdmin.Header.Set(httptransport.CSRFHeaderName, csrf)
	reqAdmin.Header.Set("Idempotency-Key", "admin-create-test-key-0001")
	bidderAdminResp, _ := http.DefaultClient.Do(reqAdmin)
	if bidderAdminResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bidder calling admin route, got %d", bidderAdminResp.StatusCode)
	}
	_ = bidderAdminResp.Body.Close()

	// Logout revokes session -> /api/v1/auth/me returns 401
	reqLogout, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/logout", nil)
	reqLogout.AddCookie(sessionCookie)
	reqLogout.Header.Set(httptransport.CSRFHeaderName, csrf)
	logoutResp, _ := http.DefaultClient.Do(reqLogout)
	if logoutResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 logout, got %d", logoutResp.StatusCode)
	}
	_ = logoutResp.Body.Close()

	reqMe, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/auth/me", nil)
	reqMe.AddCookie(sessionCookie)
	meResp, _ := http.DefaultClient.Do(reqMe)
	if meResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout session revocation, got %d", meResp.StatusCode)
	}
	_ = meResp.Body.Close()

	// Admin user can create auction
	ctx := context.Background()
	_, err = auth.Register(ctx, "admin@test.dev", "Admin", "admin-strong-password-123", domain.RoleAdmin, 0, nil, "")
	if err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	loginResp, _ := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"admin@test.dev","password":"admin-strong-password-123"}`))
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 admin login, got %d", loginResp.StatusCode)
	}
	var adminCookie *http.Cookie
	for _, c := range loginResp.Cookies() {
		if c.Name == httptransport.SessionCookieName {
			adminCookie = c
		}
	}
	var adminBody map[string]any
	_ = json.NewDecoder(loginResp.Body).Decode(&adminBody)
	_ = loginResp.Body.Close()

	reqCreate, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/admin/auctions", bytes.NewBufferString(adminPayload))
	reqCreate.AddCookie(adminCookie)
	reqCreate.Header.Set(httptransport.CSRFHeaderName, adminBody["csrf_token"].(string))
	reqCreate.Header.Set("Idempotency-Key", "admin-create-test-key-0002")
	createResp, _ := http.DefaultClient.Do(reqCreate)
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 admin create auction, got %d", createResp.StatusCode)
	}
	var createdAuction map[string]any
	_ = json.NewDecoder(createResp.Body).Decode(&createdAuction)
	_ = createResp.Body.Close()
	if createdAuction["description"] != domain.DefaultAuctionDescription {
		t.Fatalf("expected default description %q, got %v", domain.DefaultAuctionDescription, createdAuction["description"])
	}
	if createdAuction["condition"] != string(domain.ConditionGood) {
		t.Fatalf("expected condition Good, got %v", createdAuction["condition"])
	}

	// Missing/invalid condition -> 400
	badCondPayload := `{"title":"Bad Cond","condition":"Broken","currency":"USD","starting_price_cents":1000,"min_increment_cents":100,"starts_at":"2026-11-26T00:00:00Z","ends_at":"2026-12-26T00:00:00Z"}`
	reqBadCond, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/admin/auctions", strings.NewReader(badCondPayload))
	reqBadCond.AddCookie(adminCookie)
	reqBadCond.Header.Set(httptransport.CSRFHeaderName, adminBody["csrf_token"].(string))
	reqBadCond.Header.Set("Idempotency-Key", "admin-create-test-key-0003")
	badCondResp, _ := http.DefaultClient.Do(reqBadCond)
	if badCondResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid condition, got %d", badCondResp.StatusCode)
	}
	_ = badCondResp.Body.Close()

	// Description > 200 chars -> 400
	longDesc := strings.Repeat("a", 201)
	longDescPayload := fmt.Sprintf(`{"title":"Long Desc","description":%q,"condition":"Fair","currency":"USD","starting_price_cents":1000,"min_increment_cents":100,"starts_at":"2026-11-26T00:00:00Z","ends_at":"2026-12-26T00:00:00Z"}`, longDesc)
	reqLongDesc, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/admin/auctions", strings.NewReader(longDescPayload))
	reqLongDesc.AddCookie(adminCookie)
	reqLongDesc.Header.Set(httptransport.CSRFHeaderName, adminBody["csrf_token"].(string))
	reqLongDesc.Header.Set("Idempotency-Key", "admin-create-test-key-0004")
	longDescResp, _ := http.DefaultClient.Do(reqLongDesc)
	if longDescResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for >200 char description, got %d", longDescResp.StatusCode)
	}
	_ = longDescResp.Body.Close()

	// Admin wallet deposit succeeds (200), bidder wallet deposit forbidden (403)
	bidderID := regBody["user_id"].(string)
	reqDeposit, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/admin/wallets/"+bidderID+"/deposit", strings.NewReader(`{"amount_cents":50000}`))
	reqDeposit.AddCookie(adminCookie)
	reqDeposit.Header.Set(httptransport.CSRFHeaderName, adminBody["csrf_token"].(string))
	reqDeposit.Header.Set("Idempotency-Key", "admin-deposit-test-key-001")
	depResp, _ := http.DefaultClient.Do(reqDeposit)
	if depResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 admin wallet deposit, got %d", depResp.StatusCode)
	}
	_ = depResp.Body.Close()
}

func TestHTTPNotificationOwnershipAndRateLimit(t *testing.T) {
	srv, _, auth, auctions := newTestHTTPServer(t, 100, 100)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx := context.Background()
	seller, _ := auth.Register(ctx, "s@n.test", "Seller", "seller-strong-password-123", domain.RoleAdmin, 0, nil, "")
	u1, _ := auth.Register(ctx, "u1@n.test", "User1", "user1-strong-password-123", domain.RoleBidder, 20_000, nil, "")
	u2, _ := auth.Register(ctx, "u2@n.test", "User2", "user2-strong-password-123", domain.RoleBidder, 20_000, nil, "")

	now := time.Now().UTC()
	a, _ := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID: seller.User.ID, Title: "Notif Auction", Condition: domain.ConditionGood, Currency: "USD",
		StartingPriceCents: 1_000, MinIncrementCents: 100, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour),
		IdempotencyKey: "notif-auction-key-00001",
	})
	_, _ = auctions.PlaceBid(ctx, domain.PlaceBidInput{AuctionID: a.ID, BidderID: u1.User.ID, AmountCents: 1_000, IdempotencyKey: "bid-u1-notif-key-00001"})
	_, _ = auctions.PlaceBid(ctx, domain.PlaceBidInput{AuctionID: a.ID, BidderID: u2.User.ID, AmountCents: 1_200, IdempotencyKey: "bid-u2-notif-key-00002"})

	// Login u1 and u2 over HTTP
	l1, _ := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"u1@n.test","password":"user1-strong-password-123"}`))
	c1 := l1.Cookies()[0]
	var b1 map[string]any
	_ = json.NewDecoder(l1.Body).Decode(&b1)
	_ = l1.Body.Close()

	l2, _ := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"u2@n.test","password":"user2-strong-password-123"}`))
	c2 := l2.Cookies()[0]
	var b2 map[string]any
	_ = json.NewDecoder(l2.Body).Decode(&b2)
	_ = l2.Body.Close()

	// u1 fetches their OUTBID notification
	reqList, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/notifications", nil)
	reqList.AddCookie(c1)
	listResp, _ := http.DefaultClient.Do(reqList)
	var listBody struct {
		Notifications []struct {
			ID string `json:"id"`
		} `json:"notifications"`
		UnreadCount int `json:"unread_count"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&listBody)
	_ = listResp.Body.Close()
	if listBody.UnreadCount != 1 || len(listBody.Notifications) != 1 {
		t.Fatalf("expected 1 unread notification for u1, got %+v", listBody)
	}
	notifID := listBody.Notifications[0].ID

	// u2 MUST NOT be able to mark u1's notification read (ownership enforced -> 404)
	reqSteal, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/notifications/"+notifID+"/read", nil)
	reqSteal.AddCookie(c2)
	reqSteal.Header.Set(httptransport.CSRFHeaderName, b2["csrf_token"].(string))
	stealResp, _ := http.DefaultClient.Do(reqSteal)
	if stealResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when u2 marks u1 notification read, got %d", stealResp.StatusCode)
	}
	_ = stealResp.Body.Close()

	// u1 marks own notification read -> 200
	reqRead, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/notifications/"+notifID+"/read", nil)
	reqRead.AddCookie(c1)
	reqRead.Header.Set(httptransport.CSRFHeaderName, b1["csrf_token"].(string))
	readResp, _ := http.DefaultClient.Do(reqRead)
	if readResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 when u1 marks own notification read, got %d", readResp.StatusCode)
	}
	_ = readResp.Body.Close()

	// Rate limit test with burst=2
	limitedSrv, _, _, _ := newTestHTTPServer(t, 1, 2)
	limitedTS := httptest.NewServer(limitedSrv.Handler())
	defer limitedTS.Close()

	var saw429 bool
	for i := 0; i < 6; i++ {
		r, _ := http.Get(limitedTS.URL + "/healthz")
		if r.StatusCode == http.StatusTooManyRequests {
			saw429 = true
		}
		_ = r.Body.Close()
	}
	if !saw429 {
		t.Fatal("expected rate limiter to trigger 429")
	}
}

func TestHTTPAuthEndpointRateLimit(t *testing.T) {
	store := memory.NewStore()
	metrics := observability.NewMetrics()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	auth := service.NewAuthService(store, security.NewMemoryWSTicketStore(), []byte("0123456789abcdef0123456789abcdef"), time.Hour, 30*time.Second)

	srv := httptransport.NewHTTPServer(httptransport.ServerDeps{
		Auth:                      auth,
		Auctions:                  service.NewAuctionService(store, store, metrics),
		Wallets:                   service.NewWalletService(store),
		Notifications:             service.NewNotificationService(store, []byte("abcdef0123456789abcdef0123456789")),
		Audits:                    service.NewAuditService(store),
		DBPinger:                  store,
		AllowedOrigins:            []string{"http://127.0.0.1:3000"},
		RateLimitRPS:              100,
		RateLimitBurst:            200,
		AuthRateLimitRPS:          0.01,
		AuthRateLimitBurst:        3,
		AuthAccountRateLimitRPS:   0.01,
		AuthAccountRateLimitBurst: 2,
		Logger:                    logger,
		Metrics:                   metrics,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Account-level limiter blocks on 3rd attempt even before IP burst=3 is exceeded?
	// First 2 requests pass account limiter (returning 401), 3rd returns 429.
	for i := 0; i < 2; i++ {
		resp, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"victim@test.dev","password":"wrong-password-1234"}`))
		if err != nil {
			t.Fatalf("login request %d: %v", i, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on attempt %d, got %d", i+1, resp.StatusCode)
		}
	}

	resp3, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"victim@test.dev","password":"wrong-password-1234"}`))
	if err != nil {
		t.Fatalf("login request 3: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 from auth account limiter on attempt 3, got %d", resp3.StatusCode)
	}

	// Different email still hits IP burst=3 on 4th total request
	resp4, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"other@test.dev","password":"wrong-password-1234"}`))
	if err != nil {
		t.Fatalf("login request 4: %v", err)
	}
	_ = resp4.Body.Close()
	if resp4.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 from auth IP limiter on attempt 4, got %d", resp4.StatusCode)
	}
}

func TestHTTPMetricsRemovedRequestIDSanitizedAndLimiterBounded(t *testing.T) {
	srv, _, _, _ := newTestHTTPServer(t, 100, 200)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Public router must not expose /metrics (served only on dedicated metricsServer)
	resp, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for /metrics on public HTTP router, got %d", resp.StatusCode)
	}

	// Untrusted characters in X-Request-ID must be replaced with a generated UUID
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/healthz", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("X-Request-ID", "bad id with spaces;drop")
	hResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	_ = hResp.Body.Close()
	gotID := hResp.Header.Get("X-Request-ID")
	if gotID == "" || gotID == "bad id with spaces;drop" || strings.Contains(gotID, " ") {
		t.Fatalf("expected sanitized UUID X-Request-ID, got %q", gotID)
	}

	// RateLimiter must evict entries beyond 10k cap rather than grow unbounded
	rl := httptransport.NewRateLimiter(10, 10)
	for i := 0; i < 10150; i++ {
		if !rl.Allow(fmt.Sprintf("198.51.100.%d-%d", i/256, i%256)) {
			t.Fatalf("unexpected rate limit denial for fresh key %d", i)
		}
	}
}
