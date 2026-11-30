import Config

config :realtime_elixir, RealtimeElixirWeb.Endpoint,
  http: [ip: {127, 0, 0, 1}, port: 4002],
  server: false,
  check_origin: false,
  secret_key_base: Base.encode64(:crypto.strong_rand_bytes(48))

config :realtime_elixir,
  core_client: RealtimeElixir.FakeCoreClient,
  start_grpc_client: false,
  start_redis_subscriber: false,
  start_boot_loader: false,
  readyz_cache_ttl_ms: 0

config :logger, level: :warning
