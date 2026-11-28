package grpctransport

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"
	"time"

	bidpulsev1 "github.com/bidpulse/bidpulse/contracts/gen/go/bidpulse/v1"
	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Server struct {
	bidpulsev1.UnimplementedAuctionServiceServer
	auctions  *service.AuctionService
	auth      *service.AuthService
	authToken string
	logger    *slog.Logger
	metrics   *observability.Metrics
}

// ServerOptions configures transport TLS and service-to-service auth for gRPC.
type ServerOptions struct {
	AuthToken string
	TLSConfig *tls.Config
}

func NewServer(
	auctions *service.AuctionService,
	auth *service.AuthService,
	logger *slog.Logger,
	metrics *observability.Metrics,
) *Server {
	return &Server{
		auctions: auctions,
		auth:     auth,
		logger:   logger,
		metrics:  metrics,
	}
}

func NewGRPCServer(srv *Server) *grpc.Server {
	return NewGRPCServerWithOptions(srv, ServerOptions{})
}

func NewGRPCServerWithOptions(srv *Server, opts ServerOptions) *grpc.Server {
	srv.authToken = strings.TrimSpace(opts.AuthToken)
	serverOpts := []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(
			srv.recoveryInterceptor,
			srv.observabilityInterceptor,
			srv.authInterceptor,
		),
	}
	if opts.TLSConfig != nil {
		serverOpts = append(serverOpts, grpc.Creds(credentials.NewTLS(opts.TLSConfig)))
	}
	gs := grpc.NewServer(serverOpts...)
	bidpulsev1.RegisterAuctionServiceServer(gs, srv)
	return gs
}

// LoadServerTLSConfig loads server cert/key and CA bundle for strict mTLS verification.
func LoadServerTLSConfig(certFile, keyFile, caFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load grpc server keypair: %w", err)
	}
	caPEM, err := os.ReadFile(caFile) // #nosec G304 -- operator-configured CA path
	if err != nil {
		return nil, fmt.Errorf("read grpc CA bundle: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("parse grpc CA bundle: no certificates found")
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
	}, nil
}

func (s *Server) authInterceptor(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if s.authToken != "" {
		md, ok := metadata.FromIncomingContext(ctx)
		if !ok {
			return nil, status.Error(codes.Unauthenticated, "missing authentication metadata")
		}
		vals := md.Get("authorization")
		if len(vals) == 0 {
			return nil, status.Error(codes.Unauthenticated, "missing authorization token")
		}
		raw := strings.TrimSpace(vals[0])
		if !strings.HasPrefix(raw, "Bearer ") {
			return nil, status.Error(codes.Unauthenticated, "invalid authorization scheme")
		}
		token := strings.TrimSpace(strings.TrimPrefix(raw, "Bearer "))
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.authToken)) != 1 {
			return nil, status.Error(codes.Unauthenticated, "invalid authorization token")
		}
	}
	return handler(ctx, req)
}

func (s *Server) recoveryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.ErrorContext(ctx, "grpc panic recovered",
				slog.String("method", info.FullMethod),
				slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())),
			)
			err = status.Error(codes.Internal, "internal server error")
		}
	}()
	return handler(ctx, req)
}

func (s *Server) observabilityInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	start := time.Now()
	traceID := ""
	reqID := ""
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if vals := md.Get("x-trace-id"); len(vals) > 0 {
			traceID = vals[0]
		}
		if vals := md.Get("x-request-id"); len(vals) > 0 {
			reqID = vals[0]
		}
	}
	if traceID == "" {
		traceID = uuid.NewString()
	}
	if reqID == "" {
		reqID = uuid.NewString()
	}
	ctx = observability.WithTraceContext(ctx, traceID, reqID)

	resp, err := handler(ctx, req)
	code := status.Code(err)
	if s.metrics != nil {
		s.metrics.GRPCRequestDuration.WithLabelValues(info.FullMethod, code.String()).Observe(time.Since(start).Seconds())
	}
	s.logger.InfoContext(ctx, "grpc request",
		slog.String("method", info.FullMethod),
		slog.String("code", code.String()),
		slog.Duration("duration", time.Since(start)),
	)
	return resp, err
}

func (s *Server) GetAuctionState(ctx context.Context, req *bidpulsev1.GetAuctionStateRequest) (*bidpulsev1.GetAuctionStateResponse, error) {
	auctionID, err := uuid.Parse(req.GetAuctionId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid auction_id")
	}
	ctx = enrichContext(ctx, req.GetContext())

	auction, err := s.auctions.GetAuctionState(ctx, auctionID)
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return &bidpulsev1.GetAuctionStateResponse{
		Auction: auctionToProto(auction),
	}, nil
}

func (s *Server) ListActiveAuctions(ctx context.Context, req *bidpulsev1.ListActiveAuctionsRequest) (*bidpulsev1.ListActiveAuctionsResponse, error) {
	ctx = enrichContext(ctx, req.GetContext())
	limit := int(req.GetPageSize())
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	items, err := s.auctions.ListActiveAuctions(ctx, limit)
	if err != nil {
		return nil, mapGRPCError(err)
	}
	out := make([]*bidpulsev1.AuctionSnapshot, 0, len(items))
	for _, item := range items {
		out = append(out, auctionToProto(item))
	}
	return &bidpulsev1.ListActiveAuctionsResponse{
		Auctions:   out,
		ServerTime: timestamppb.New(time.Now().UTC()),
	}, nil
}

func (s *Server) PlaceBid(ctx context.Context, req *bidpulsev1.PlaceBidRequest) (*bidpulsev1.PlaceBidResponse, error) {
	auctionID, err := uuid.Parse(req.GetAuctionId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid auction_id")
	}
	bidderID, err := uuid.Parse(req.GetBidderId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid bidder_id")
	}
	ctx = enrichContext(ctx, req.GetContext())

	res, err := s.auctions.PlaceBid(ctx, domain.PlaceBidInput{
		AuctionID:      auctionID,
		BidderID:       bidderID,
		AmountCents:    req.GetAmountCents(),
		IdempotencyKey: req.GetIdempotencyKey(),
		TraceID:        observability.TraceIDFromContext(ctx),
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}

	prevBidder := ""
	if res.PreviousHighBidderID != nil {
		prevBidder = res.PreviousHighBidderID.String()
	}
	bidID := ""
	if res.BidID != uuid.Nil {
		bidID = res.BidID.String()
	}

	return &bidpulsev1.PlaceBidResponse{
		Accepted:             res.Accepted,
		RejectionReason:      res.RejectionReason,
		Message:              res.Message,
		BidId:                bidID,
		AuctionId:            res.AuctionID.String(),
		AmountCents:          res.AmountCents,
		CurrentPriceCents:    res.CurrentPriceCents,
		MinNextBidCents:      res.MinNextBidCents,
		BidCount:             res.BidCount,
		EndsAt:               timestamppb.New(res.EndsAt),
		Extended:             res.Extended,
		ExtensionCount:       res.ExtensionCount,
		PreviousHighBidderId: prevBidder,
		ReleasedEscrowCents:  res.ReleasedEscrowCents,
		Version:              res.Version,
		ServerTime:           timestamppb.New(res.ServerTime),
	}, nil
}

func (s *Server) SettleAuction(ctx context.Context, req *bidpulsev1.SettleAuctionRequest) (*bidpulsev1.SettleAuctionResponse, error) {
	auctionID, err := uuid.Parse(req.GetAuctionId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid auction_id")
	}
	ctx = enrichContext(ctx, req.GetContext())

	res, err := s.auctions.SettleAuction(ctx, auctionID, req.GetIdempotencyKey(), observability.TraceIDFromContext(ctx))
	if err != nil {
		return nil, mapGRPCError(err)
	}
	winnerID := ""
	if res.WinnerID != nil {
		winnerID = res.WinnerID.String()
	}
	return &bidpulsev1.SettleAuctionResponse{
		AuctionId:         res.AuctionID.String(),
		Status:            bidpulsev1.AuctionStatus(domain.StatusToProto(res.Status)),
		WinnerId:          winnerID,
		WinnerDisplayName: res.WinnerDisplayName,
		FinalPriceCents:   res.FinalPriceCents,
		TotalBids:         res.TotalBids,
		ActiveBidderCount: res.ActiveBidderCount,
		SettledAt:         timestamppb.New(res.SettledAt),
		Version:           res.Version,
	}, nil
}

func (s *Server) NotifyEndingSoon(ctx context.Context, req *bidpulsev1.NotifyEndingSoonRequest) (*bidpulsev1.NotifyEndingSoonResponse, error) {
	auctionID, err := uuid.Parse(req.GetAuctionId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid auction_id")
	}
	ctx = enrichContext(ctx, req.GetContext())

	res, err := s.auctions.NotifyEndingSoon(ctx, auctionID, req.GetSecondsRemaining(), observability.TraceIDFromContext(ctx))
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return &bidpulsev1.NotifyEndingSoonResponse{
		AuctionId:       res.AuctionID.String(),
		AlreadyNotified: res.AlreadyNotified,
		NotifiedCount:   res.NotifiedCount,
	}, nil
}

func (s *Server) VerifySession(ctx context.Context, req *bidpulsev1.VerifySessionRequest) (*bidpulsev1.VerifySessionResponse, error) {
	ctx = enrichContext(ctx, req.GetContext())
	claims, ok, err := s.auth.VerifyWSTicket(ctx, req.GetWsTicket())
	if err != nil {
		return nil, mapGRPCError(err)
	}
	if !ok {
		return &bidpulsev1.VerifySessionResponse{Valid: false}, nil
	}
	return &bidpulsev1.VerifySessionResponse{
		Valid:       true,
		UserId:      claims.UserID.String(),
		Role:        claims.Role,
		DisplayName: claims.DisplayName,
		ExpiresAt:   timestamppb.New(claims.ExpiresAt),
	}, nil
}

func enrichContext(ctx context.Context, reqCtx *bidpulsev1.RequestContext) context.Context {
	if reqCtx == nil {
		return ctx
	}
	return observability.WithTraceContext(ctx, reqCtx.GetTraceId(), reqCtx.GetRequestId())
}

func auctionToProto(a domain.Auction) *bidpulsev1.AuctionSnapshot {
	highBidID := ""
	if a.CurrentHighBidID != nil {
		highBidID = a.CurrentHighBidID.String()
	}
	highBidderID := ""
	if a.CurrentHighBidderID != nil {
		highBidderID = a.CurrentHighBidderID.String()
	}
	return &bidpulsev1.AuctionSnapshot{
		AuctionId:                    a.ID.String(),
		SellerId:                     a.SellerID.String(),
		Title:                        a.Title,
		Currency:                     a.Currency,
		Status:                       bidpulsev1.AuctionStatus(domain.StatusToProto(a.Status)),
		StartingPriceCents:           a.StartingPriceCents,
		MinIncrementCents:            a.MinIncrementCents,
		CurrentPriceCents:            a.CurrentPriceCents,
		MinNextBidCents:              domain.MinNextBidCents(a),
		BidCount:                     a.BidCount,
		CurrentHighBidId:             highBidID,
		CurrentHighBidderId:          highBidderID,
		CurrentHighBidderDisplayName: a.CurrentHighBidderName,
		StartsAt:                     timestamppb.New(a.StartsAt),
		OriginalEndsAt:               timestamppb.New(a.OriginalEndsAt),
		EndsAt:                       timestamppb.New(a.EndsAt),
		AntiSnipe: &bidpulsev1.AntiSnipeConfig{
			WindowSeconds:  a.AntiSnipeWindowSeconds,
			ExtendSeconds:  a.AntiSnipeExtendSeconds,
			MaxExtensions:  a.MaxExtensions,
			ExtensionCount: a.ExtensionCount,
		},
		Version:    a.Version,
		ServerTime: timestamppb.New(time.Now().UTC()),
	}
}

func mapGRPCError(err error) error {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, domain.ErrNotFound):
		return status.Error(codes.NotFound, "resource not found")
	case errors.Is(err, domain.ErrUnauthorized):
		return status.Error(codes.Unauthenticated, "unauthorized")
	case errors.Is(err, domain.ErrForbidden):
		return status.Error(codes.PermissionDenied, "forbidden")
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrAuctionNotActive), errors.Is(err, domain.ErrIdempotencyConflict):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "deadline exceeded")
	default:
		return status.Error(codes.Internal, "internal server error")
	}
}
