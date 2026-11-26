import Config

config :realtime_elixir, RealtimeElixirWeb.Endpoint,
  adapter: Bandit.PhoenixAdapter,
  url: [host: "127.0.0.1"],
  render_errors: [formats: [json: RealtimeElixirWeb.ErrorJSON], layout: false],
  pubsub_server: RealtimeElixir.PubSub

config :phoenix, :json_library, Jason

config :logger, :default_handler,
  formatter: {RealtimeElixir.Observability.JsonFormatter, []}

config :logger, level: :info

import_config "#{config_env()}.exs"
