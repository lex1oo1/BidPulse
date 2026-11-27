import Config

config :logger, :default_handler, formatter: {RealtimeElixir.Observability.JsonFormatter, []}

config :logger, :default_handler,
  formatter: {RealtimeElixir.Observability.JsonFormatter, []}

config :logger, level: :info
