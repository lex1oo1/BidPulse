package orchestrator

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/client"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/config"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/observability"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/strategy"
	"github.com/google/uuid"
)

type StartConfig struct {
	AuctionCount int           `json:"auction_count"`
	BotCount     int           `json:"bot_count"`
	Pace         strategy.Pace `json:"pace"`
}

type Status struct {
	Running        bool  `json:"running"`
	ActiveBots     int32 `json:"active_bots"`
	ActiveAuctions int   `json:"active_auctions"`
	BidsSubmitted  int64 `json:"bids_submitted"`
	BidsAccepted   int64 `json:"bids_accepted"`
	BidsRejected   int64 `json:"bids_rejected"`
}

type Orchestrator struct {
	cfg     config.Config
	logger  *slog.Logger
	metrics *observability.Metrics

	mu             sync.Mutex
	running        bool
	runID          uint64
	cancelRun      context.CancelFunc
	runWG          *sync.WaitGroup
	activeBots     atomic.Int32
	activeAuctions int
	bidsSubmitted  atomic.Int64
	bidsAccepted   atomic.Int64
	bidsRejected   atomic.Int64
	botSecret      string
	botTag         string
}

var catalogTitles = []string{
	"Hasselblad 500C/M Medium Format Camera",
	"Rolex Submariner Date 16610",
	"Custom Keycult No. 2/65 Mechanical Keyboard",
	"Neumann U87 Ai Condenser Microphone",
	"First-Edition Hardcover Dune",
	"Roland Juno-106 Polyphonic Synthesizer",
	"Colnago C68 Carbon Road Frameset",
	"La Marzocco Linea Mini Espresso Machine",
	"Sony Walkman TPS-L2 Cassette Player",
	"Cartier Tank Must Watch",
	"IBM Model M Space Saving Keyboard",
	"Genelec 8030C Studio Monitor Pair",
	"Signed First-Edition Neuromancer",
	"Moog Minimoog Model D Synthesizer",
	"Specialized S-Works Tarmac SL8 Frameset",
	"Olympia Cremina Lever Espresso Machine",
	"Contax G2 Titanium Rangefinder Camera",
	"Grand Seiko Snowflake SBGA211",
	"HHKB Professional Hybrid Type-S Keyboard",
	"Technics SL-1200G Direct Drive Turntable",
	"First-Printing Hobbit Hardcover",
	"Sequential Prophet-5 Rev4 Synthesizer",
	"Bianchi Specialissima RC Frameset",
	"Rocket Appartamento Espresso Machine",
	"Nikon F3HP 35mm SLR Camera",
	"Tudor Black Bay Fifty-Eight Watch",
	"Kinesis Advantage360 Pro Split Keyboard",
	"Yamaha NS-10M Studio Monitor Pair",
	"Signed First-Edition Foundation",
	"Korg MS-20 Semi-Modular Synthesizer",
	"Cervélo R5 Disc Carbon Frameset",
	"Flair 58 Plus Manual Lever Espresso Maker",
	"Mamiya 7II Medium Format Rangefinder",
	"Zenith El Primero Chronomaster Watch",
	"Dactyl Manuform Custom Ergonomic Keyboard",
	"Focal Solo6 Be Studio Monitor Pair",
	"Rare First-Edition Hyperion Hardcover",
	"Oberheim OB-X8 Analog Synthesizer",
	"Pinarello Dogma F Carbon Frameset",
	"ECM Synchronika Dual Boiler Espresso Machine",
	"Rolleiflex 2.8F Twin-Lens Camera",
	"Jaeger-LeCoultre Reverso Classic Watch",
	"Realforce R2 PFU Limited Edition Keyboard",
	"McIntosh MC275 Vacuum Tube Amplifier",
	"Signed First-Edition Snow Crash",
	"ARP Odyssey Rev3 Analog Synthesizer",
	"Santa Cruz Stigmata Carbon Gravel Frameset",
	"Profitec Pro 800 Lever Espresso Machine",
	"Fujifilm X100VI Limited Edition Camera",
	"IWC Portugieser Chronograph Watch",
}

var catalogConditions = []string{
	"Excellent",
	"Mint/ Like new",
	"Good",
	"Fair",
	"For Parts / Not Working",
}

func New(cfg config.Config, logger *slog.Logger, metrics *observability.Metrics) *Orchestrator {
	var raw [20]byte
	if cfg.BotFleetToken != "" {
		mac := hmac.New(sha256.New, []byte(cfg.BotFleetToken))
		_, _ = mac.Write([]byte("bidpulse-demo-bot-secret-v1"))
		copy(raw[:], mac.Sum(nil))
	} else if _, err := rand.Read(raw[:]); err != nil {
		panic(fmt.Sprintf("crypto rand failure: %v", err))
	}
	return &Orchestrator{
		cfg:       cfg,
		logger:    logger,
		metrics:   metrics,
		botSecret: "BotPass-" + hex.EncodeToString(raw[:16]) + "!",
		botTag:    hex.EncodeToString(raw[16:20]),
	}
}

// BotPasswordFor derives a deterministic per-bot credential scoped to the bot's email.
func (o *Orchestrator) BotPasswordFor(email string) string {
	mac := hmac.New(sha256.New, []byte(o.botSecret))
	_, _ = mac.Write([]byte("bot-account-v1:" + email))
	return "BotPass-" + hex.EncodeToString(mac.Sum(nil)[:16]) + "!"
}

func (o *Orchestrator) Start(parentCtx context.Context, req StartConfig) (Status, error) {
	if req.AuctionCount < 1 || req.AuctionCount > 20 {
		return Status{}, fmt.Errorf("auction_count must be between 1 and 20")
	}
	if req.BotCount < 1 || req.BotCount > 100 {
		return Status{}, fmt.Errorf("bot_count must be between 1 and 100")
	}
	if req.Pace == "" {
		req.Pace = strategy.PaceNormal
	}
	if req.Pace != strategy.PaceSlow && req.Pace != strategy.PaceNormal && req.Pace != strategy.PaceIntense {
		return Status{}, fmt.Errorf("pace must be slow, normal, or intense")
	}

	o.mu.Lock()
	if o.running {
		o.mu.Unlock()
		return Status{}, errors.New("demo mode is already running")
	}
	runCtx, cancel := context.WithCancel(parentCtx)
	o.runID++
	myRunID := o.runID
	runWG := &sync.WaitGroup{}
	o.running = true
	o.cancelRun = cancel
	o.runWG = runWG
	o.activeAuctions = 0
	o.bidsSubmitted.Store(0)
	o.bidsAccepted.Store(0)
	o.bidsRejected.Store(0)
	o.mu.Unlock()

	adminRest := client.NewRESTClient(o.cfg.CoreAPIURL)
	if o.cfg.DemoAdminEmail != "" && o.cfg.DemoAdminPassword != "" {
		if _, err := adminRest.Login(runCtx, o.cfg.DemoAdminEmail, o.cfg.DemoAdminPassword); err != nil {
			o.rollbackStart()
			return Status{}, fmt.Errorf("demo admin login: %w", err)
		}
	}

	auctions, err := o.seedAuctions(runCtx, adminRest, req.AuctionCount)
	if err != nil || len(auctions) == 0 {
		o.rollbackStart()
		return Status{}, fmt.Errorf("seed demo auctions: %w", err)
	}

	o.mu.Lock()
	o.activeAuctions = len(auctions)
	o.mu.Unlock()

	kinds := []strategy.Kind{strategy.Aggressive, strategy.Sniper, strategy.Conservative}

	for i := 0; i < req.BotCount; i++ {
		botIdx := i + 1
		targetAuction := auctions[i%len(auctions)]
		kind := kinds[i%len(kinds)]
		botRest := client.NewRESTClient(o.cfg.CoreAPIURL)

		displayName := fmt.Sprintf("Bot-%02d (%s)", botIdx, kind)
		authResp, err := o.ensureBotAccount(runCtx, botRest, botIdx, displayName)
		if err != nil {
			o.logger.WarnContext(runCtx, "skipping bot account initialization", slog.Int("bot", botIdx), slog.String("error", err.Error()))
			continue
		}

		if o.cfg.DemoAdminEmail != "" {
			_ = adminRest.FundWalletAdmin(runCtx, authResp.UserID, 500_000, "demo-fund-"+uuid.NewString())
		}

		maxBudget := targetAuction.StartingPriceCents + targetAuction.MinIncrementCents*int64(8+cryptoRandInt(18))
		profile := strategy.Profile{
			BotID:          authResp.UserID,
			Kind:           kind,
			MaxBudgetCents: maxBudget,
			Pace:           req.Pace,
		}

		runWG.Add(1)
		o.activeBots.Add(1)
		if o.metrics != nil {
			o.metrics.BotsActive.Set(float64(o.activeBots.Load()))
		}

		go o.runBotWorker(runCtx, runWG, botRest, profile, targetAuction)
	}

	if o.activeBots.Load() == 0 {
		o.rollbackStart()
		return Status{}, errors.New("failed to start any bot workers")
	}

	go func(id uint64, wg *sync.WaitGroup) {
		wg.Wait()
		o.finishRun(id)
	}(myRunID, runWG)

	return o.Status(), nil
}

func (o *Orchestrator) ensureBotAccount(ctx context.Context, rest *client.RESTClient, botIdx int, displayName string) (client.AuthResponse, error) {
	candidates := []string{
		fmt.Sprintf("demo-bot-%d@bidpulse.local", botIdx),
		fmt.Sprintf("demo-bot-%d-%s@bidpulse.local", botIdx, o.botTag),
	}
	var lastErr error
	for _, email := range candidates {
		pw := o.BotPasswordFor(email)
		if authResp, err := rest.Register(ctx, email, displayName, pw); err == nil {
			return authResp, nil
		}
		authResp, err := rest.Login(ctx, email, pw)
		if err == nil {
			return authResp, nil
		}
		lastErr = err
	}
	return client.AuthResponse{}, lastErr
}

func (o *Orchestrator) finishRun(id uint64) {
	o.mu.Lock()
	if o.runID != id {
		o.mu.Unlock()
		return
	}
	cancel := o.cancelRun
	o.cancelRun = nil
	o.runWG = nil
	o.running = false
	o.activeAuctions = 0
	o.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if o.metrics != nil {
		o.metrics.BotsActive.Set(float64(o.activeBots.Load()))
	}
}

func (o *Orchestrator) Stop() Status {
	o.mu.Lock()
	cancel := o.cancelRun
	wg := o.runWG
	o.cancelRun = nil
	o.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if wg != nil {
		wg.Wait()
	}

	o.mu.Lock()
	o.running = false
	o.activeAuctions = 0
	o.runWG = nil
	o.mu.Unlock()

	o.activeBots.Store(0)
	if o.metrics != nil {
		o.metrics.BotsActive.Set(0)
	}
	return o.Status()
}

func (o *Orchestrator) Status() Status {
	o.mu.Lock()
	defer o.mu.Unlock()
	return Status{
		Running:        o.running,
		ActiveBots:     o.activeBots.Load(),
		ActiveAuctions: o.activeAuctions,
		BidsSubmitted:  o.bidsSubmitted.Load(),
		BidsAccepted:   o.bidsAccepted.Load(),
		BidsRejected:   o.bidsRejected.Load(),
	}
}

func (o *Orchestrator) rollbackStart() {
	o.Stop()
}

func (o *Orchestrator) seedAuctions(ctx context.Context, adminRest *client.RESTClient, count int) ([]client.Auction, error) {
	created := make([]client.Auction, 0, count)
	now := time.Now().UTC()

	for i := 0; i < count; i++ {
		title := catalogTitles[i%len(catalogTitles)]
		if i >= len(catalogTitles) {
			title = fmt.Sprintf("%s #%d", title, i+1)
		}
		startPrice := int64(2_500 + (i%5)*2_500)
		minInc := int64(200 + (i%4)*300)
		duration := time.Duration(90+(i%4)*45) * time.Second

		a, err := adminRest.CreateAuction(ctx, client.CreateAuctionRequest{
			Title:                  title,
			Description:            "Automated Demo Mode auction with live bot competition",
			Condition:              catalogConditions[i%len(catalogConditions)],
			Currency:               "USD",
			StartingPriceCents:     startPrice,
			MinIncrementCents:      minInc,
			StartsAt:               now.Add(-5 * time.Second).Format(time.RFC3339),
			EndsAt:                 now.Add(duration).Format(time.RFC3339),
			AntiSnipeWindowSeconds: 10,
			AntiSnipeExtendSeconds: 15,
			MaxExtensions:          10,
		}, "demo-auction-"+uuid.NewString())
		if err != nil {
			// Fallback: if admin creation isn't configured, join existing active auctions.
			if existing, listErr := adminRest.ListActiveAuctions(ctx); listErr == nil && len(existing) > 0 {
				return existing, nil
			}
			return nil, err
		}
		created = append(created, a)
	}
	return created, nil
}

func (o *Orchestrator) runBotWorker(
	ctx context.Context,
	wg *sync.WaitGroup,
	rest *client.RESTClient,
	profile strategy.Profile,
	initialAuction client.Auction,
) {
	defer func() {
		rem := o.activeBots.Add(-1)
		if o.metrics != nil {
			o.metrics.BotsActive.Set(float64(rem))
		}
		wg.Done()
	}()

	endsAt, _ := time.Parse(time.RFC3339, initialAuction.EndsAt)
	view := strategy.AuctionView{
		Status:              initialAuction.Status,
		MinNextBidCents:     initialAuction.MinNextBidCents,
		MinIncrementCents:   initialAuction.MinIncrementCents,
		CurrentHighBidderID: initialAuction.CurrentHighBidderID,
		EndsAt:              endsAt,
	}

	ws := client.NewPhoenixClient(o.cfg.RealtimeWSURL, rest)
	if err := ws.Connect(ctx); err != nil {
		if ctx.Err() == nil {
			o.logger.WarnContext(ctx, "bot failed websocket connect", slog.String("bot_id", profile.BotID), slog.String("error", err.Error()))
		}
		return
	}
	defer ws.Close()

	_, _ = ws.Join(ctx, "user:"+profile.BotID)
	snapRaw, err := ws.Join(ctx, "auction:"+initialAuction.ID)
	if err == nil {
		applySnapshot(&view, snapRaw)
	}

	sniperTicker := time.NewTicker(500 * time.Millisecond)
	defer sniperTicker.Stop()

	for {
		decision := strategy.Decide(profile, view, time.Now().UTC())
		if decision.ShouldBid {
			timer := time.NewTimer(decision.Delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case ev := <-ws.Events():
				timer.Stop()
				applyEvent(&view, ev)
				continue
			case <-timer.C:
				// Re-evaluate right before sending in case state changed.
				recheck := strategy.Decide(profile, view, time.Now().UTC())
				if recheck.ShouldBid {
					accepted, nextMin := o.submitBid(ctx, ws, initialAuction.ID, recheck.AmountCents)
					if accepted {
						view.CurrentHighBidderID = profile.BotID
					} else if nextMin > view.MinNextBidCents {
						view.MinNextBidCents = nextMin
					}
				}
			}
		}

		select {
		case <-ctx.Done():
			return
		case ev := <-ws.Events():
			applyEvent(&view, ev)
			if view.Status == "SETTLED" || view.Status == "NO_BIDS" || view.Status == "CANCELLED" {
				return
			}
		case <-sniperTicker.C:
		}
	}
}

func (o *Orchestrator) submitBid(ctx context.Context, ws *client.PhoenixClient, auctionID string, amountCents int64) (bool, int64) {
	o.bidsSubmitted.Add(1)
	resp, err := ws.PlaceBid(ctx, auctionID, amountCents, uuid.NewString())
	if err != nil {
		o.bidsRejected.Add(1)
		if o.metrics != nil {
			o.metrics.BidsSent.WithLabelValues("rejected").Inc()
		}
		if ctx.Err() == nil {
			o.logger.WarnContext(ctx, "bot bid rejected",
				slog.String("auction_id", auctionID),
				slog.Int64("amount_cents", amountCents),
				slog.String("error", err.Error()),
			)
		}
		var rej struct {
			MinNextBidCents int64 `json:"min_next_bid_cents"`
		}
		if len(resp) > 0 && json.Unmarshal(resp, &rej) == nil {
			return false, rej.MinNextBidCents
		}
		return false, 0
	}
	o.bidsAccepted.Add(1)
	if o.metrics != nil {
		o.metrics.BidsSent.WithLabelValues("accepted").Inc()
	}
	return true, 0
}

func applySnapshot(view *strategy.AuctionView, raw json.RawMessage) {
	var snap struct {
		Status              string `json:"status"`
		MinNextBidCents     int64  `json:"min_next_bid_cents"`
		CurrentHighBidderID string `json:"current_high_bidder_id"`
		EndsAt              string `json:"ends_at"`
	}
	if json.Unmarshal(raw, &snap) == nil {
		if snap.Status != "" {
			view.Status = snap.Status
		}
		if snap.MinNextBidCents > 0 {
			view.MinNextBidCents = snap.MinNextBidCents
		}
		view.CurrentHighBidderID = snap.CurrentHighBidderID
		if t, err := time.Parse(time.RFC3339Nano, snap.EndsAt); err == nil {
			view.EndsAt = t
		}
	}
}

func applyEvent(view *strategy.AuctionView, ev client.PhoenixEvent) {
	switch ev.Event {
	case "bid_accepted":
		var p struct {
			BidderID        string `json:"bidder_id"`
			MinNextBidCents int64  `json:"min_next_bid_cents"`
			EndsAt          string `json:"ends_at"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil {
			view.CurrentHighBidderID = p.BidderID
			if p.MinNextBidCents > 0 {
				view.MinNextBidCents = p.MinNextBidCents
			}
			if t, err := time.Parse(time.RFC3339Nano, p.EndsAt); err == nil {
				view.EndsAt = t
			}
		}
	case "auction_extended":
		var p struct {
			NewEndsAt string `json:"new_ends_at"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil {
			if t, err := time.Parse(time.RFC3339Nano, p.NewEndsAt); err == nil {
				view.EndsAt = t
			}
		}
	case "auction_settled":
		var p struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.Status != "" {
			view.Status = p.Status
		}
	}
}

func cryptoRandInt(maxVal int64) int64 {
	if maxVal <= 0 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(maxVal))
	if err != nil {
		return 0
	}
	return n.Int64()
}
