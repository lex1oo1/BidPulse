import Config

if config_env() == :prod do
  secret_key_base =
    System.get_env("SECRET_KEY_BASE") ||
      raise """
      environment variable SECRET_KEY_BASE is missing.
      Generate one with `mix phx.gen.secret`.
      """

  if byte_size(secret_key_base) < 64 do
    raise "SECRET_KEY_BASE must be at least 64 bytes in production"
  end

  http_port = String.to_integer(System.get_env("HTTP_PORT") || "4000")
  http_host = System.get_env("HTTP_HOST") || "127.0.0.1"

  ip_tuple =
    http_host
    |> String.to_charlist()
    |> :inet.parse_address()
    |> case do
      {:ok, addr} -> addr
      _ -> raise "Invalid HTTP_HOST #{inspect(http_host)}"
    end

  allowed_origins =
    case System.get_env("ALLOWED_ORIGINS") do
      nil -> []
      "" -> []
      raw -> raw |> String.split(",") |> Enum.map(&String.trim/1) |> Enum.reject(&(&1 == ""))
    end

  if allowed_origins == [] do
    raise "ALLOWED_ORIGINS must be set to at least one origin in production"
  end

  config :realtime_elixir, RealtimeElixirWeb.Endpoint,
    http: [ip: ip_tuple, port: http_port],
    server: true,
    check_origin: allowed_origins,
    secret_key_base: secret_key_base

  grpc_auth_token =
    System.get_env("GRPC_AUTH_TOKEN") ||
      raise "GRPC_AUTH_TOKEN is required in production"

  if byte_size(grpc_auth_token) < 32 do
    raise "GRPC_AUTH_TOKEN must be at least 32 bytes in production"
  end

  redis_password =
    System.get_env("REDIS_PASSWORD") ||
      raise "REDIS_PASSWORD is required in production"

  if String.trim(redis_password) == "" do
    raise "REDIS_PASSWORD must be non-empty in production"
  end

  core_grpc_tls =
    case String.downcase(System.get_env("CORE_GRPC_TLS") || "true") do
      "false" -> false
      _ -> true
    end

  redis_ssl =
    case String.downcase(System.get_env("REDIS_SSL") || "true") do
      "false" -> false
      _ -> true
    end

  config :realtime_elixir,
    core_client: RealtimeElixir.CoreClient.GRPCClient,
    core_grpc_addr: System.get_env("CORE_GRPC_ADDR") || "127.0.0.1:9090",
    core_grpc_auth_token: grpc_auth_token,
    core_grpc_tls: core_grpc_tls,
    core_grpc_ca_file: System.get_env("CORE_GRPC_CA_FILE"),
    core_grpc_cert_file: System.get_env("CORE_GRPC_CERT_FILE"),
    core_grpc_key_file: System.get_env("CORE_GRPC_KEY_FILE"),
    start_grpc_client: true,
    start_redis_subscriber: true,
    start_boot_loader: true,
    redis_host: System.get_env("REDIS_HOST") || "127.0.0.1",
    redis_port: String.to_integer(System.get_env("REDIS_PORT") || "6379"),
    redis_password: redis_password,
    redis_ssl: redis_ssl,
    redis_ca_file: System.get_env("REDIS_CA_FILE"),
    metrics_auth_token: System.get_env("METRICS_AUTH_TOKEN"),
    enable_hsts: true

  log_level =
    case String.downcase(System.get_env("LOG_LEVEL") || "info") do
      "debug" -> :debug
      "warn" -> :warning
      "warning" -> :warning
      "error" -> :error
      _ -> :info
    end

  config :logger, level: log_level
end
