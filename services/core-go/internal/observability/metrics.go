package observability

import (
	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	Registry               *prometheus.Registry
	BidsTotal              *prometheus.CounterVec
	BidLatencySeconds      prometheus.Histogram
	OutboxPending          prometheus.Gauge
	OutboxDeliveryAttempts *prometheus.CounterVec
	GRPCRequestDuration    *prometheus.HistogramVec
	HTTPRequestsTotal      *prometheus.CounterVec
	AuctionsPurgedTotal    prometheus.Counter
}

func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()

	m := &Metrics{
		Registry: reg,
		BidsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bidpulse_bids_total",
			Help: "Total bid placement attempts partitioned by outcome.",
		}, []string{"outcome"}),
		BidLatencySeconds: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "bidpulse_bid_latency_seconds",
			Help:    "End-to-end bid transaction processing latency in seconds.",
			Buckets: []float64{0.002, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5},
		}),
		OutboxPending: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "bidpulse_outbox_pending",
			Help: "Number of pending or processing outbox events awaiting publication.",
		}),
		OutboxDeliveryAttempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bidpulse_outbox_delivery_attempts_total",
			Help: "Total outbox and external notification delivery attempts.",
		}, []string{"channel", "status"}),
		GRPCRequestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "bidpulse_grpc_request_duration_seconds",
			Help:    "Duration of AuctionService gRPC calls in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "code"}),
		HTTPRequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bidpulse_http_requests_total",
			Help: "Total HTTP API requests by method, route, and status code.",
		}, []string{"method", "path", "status"}),
		AuctionsPurgedTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "bidpulse_auctions_purged_total",
			Help: "Total expired auctions purged by retention cleanup.",
		}),
	}

	reg.MustRegister(
		m.BidsTotal,
		m.BidLatencySeconds,
		m.OutboxPending,
		m.OutboxDeliveryAttempts,
		m.GRPCRequestDuration,
		m.HTTPRequestsTotal,
		m.AuctionsPurgedTotal,
	)

	return m
}
