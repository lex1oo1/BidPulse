import Config

config :realtime_elixir, RealtimeElixirWeb.Endpoint,
  adapter: Bandit.PhoenixAdapter,
  url: [host: "127.0.0.1"],
  render_errors: [formats: [json: RealtimeElixirWeb.ErrorJSON], layout: false],
  pubsub_server: RealtimeElixir.PubSub

config :phoenix, :json_library, Jason

config :phoenix, :filter_parameters, [
  "password",
  "token",
  "ws_ticket",
  "secret",
  "csrf_token",
  "authorization",
  "cookie"
]

config :logger, :default_formatter,
  metadata: [:request_id, :trace_id, :auction_id, :user_id, :channel, :reason, :mfa]

config :logger, :default_handler, formatter: {RealtimeElixir.Observability.JsonFormatter, []}

config :logger, level: :info

import_config "#{config_env()}.exs"
