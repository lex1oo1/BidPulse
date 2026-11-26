package observability

import (
	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	Registry     *prometheus.Registry
	BotsActive   prometheus.Gauge
	BidsSent     *prometheus.CounterVec
	WSReconnects prometheus.Counter
}

func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		Registry: reg,
		BotsActive: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "bidpulse_bots_active",
			Help: "Currently running simulated bot goroutines.",
		}),
		BidsSent: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bidpulse_bot_bids_sent_total",
			Help: "Total bids submitted by bot clients partitioned by outcome.",
		}, []string{"outcome"}),
		WSReconnects: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "bidpulse_bot_ws_reconnects_total",
			Help: "Total WebSocket reconnect attempts by bot clients.",
		}),
	}
	reg.MustRegister(m.BotsActive, m.BidsSent, m.WSReconnects)
	return m
}
