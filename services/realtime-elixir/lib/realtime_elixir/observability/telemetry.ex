defmodule RealtimeElixir.Observability.Telemetry do
  @moduledoc false
  use Supervisor
  import Telemetry.Metrics

  @reporter_name :bidpulse_prometheus

  def start_link(arg) do
    Supervisor.start_link(__MODULE__, arg, name: __MODULE__)
  end

  @impl true
  def init(_arg) do
    children = [
      {TelemetryMetricsPrometheus.Core, [metrics: metrics(), name: @reporter_name]}
    ]

    Supervisor.init(children, strategy: :one_for_one)
  end

  def metrics do
    [
      sum("bidpulse.ws.connections.active",
        event_name: [:bidpulse, :ws, :connections],
        measurement: :delta,
        description: "Active authenticated WebSocket connections"
      ),
      last_value("bidpulse.auction_servers.active",
        event_name: [:bidpulse, :auction_servers, :gauge],
        measurement: :count,
        description: "Active AuctionServer GenServer processes"
      ),
      distribution("bidpulse.channel.push_latency.seconds",
        event_name: [:bidpulse, :channel, :push],
        measurement: :duration,
        unit: {:native, :second},
        reporter_options: [buckets: [0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0]]
      ),
      last_value("bidpulse.presence.viewers.total",
        event_name: [:bidpulse, :presence, :viewers],
        measurement: :count,
        tags: [:auction_id],
        description: "Tracked viewers per auction room"
      )
    ]
  end

  @spec scrape() :: String.t()
  def scrape do
    TelemetryMetricsPrometheus.Core.scrape(@reporter_name)
  end
end
