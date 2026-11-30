import Config

config :realtime_elixir, RealtimeElixirWeb.Endpoint,
  http: [ip: {127, 0, 0, 1}, port: 4000],
  debug_errors: true,
  code_reloader: false,
  check_origin: ["http://127.0.0.1:3000", "http://localhost:3000"],
  secret_key_base:
    System.get_env("SECRET_KEY_BASE") ||
      Base.encode64(:crypto.strong_rand_bytes(48))

config :realtime_elixir,
  core_client: RealtimeElixir.CoreClient.GRPCClient,
  core_grpc_addr: System.get_env("CORE_GRPC_ADDR", "127.0.0.1:9090"),
  start_grpc_client: true,
  start_redis_subscriber: true,
  start_boot_loader: true,
  redis_host: System.get_env("REDIS_HOST", "127.0.0.1"),
  redis_port: String.to_integer(System.get_env("REDIS_PORT", "6379")),
  redis_password: System.get_env("REDIS_PASSWORD")

config :logger,
  level: :debug

config :logger, :default_handler,
  formatter:
    Logger.Formatter.new(
      format: "$time [$level] $metadata$message\n",
      metadata: [:request_id, :trace_id, :auction_id, :user_id, :channel, :mfa]
    )
