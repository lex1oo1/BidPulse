defmodule RealtimeElixirWeb.HealthController do
  use Phoenix.Controller, formats: [:json]
  import Plug.Conn

  alias RealtimeElixir.CoreClient
  alias RealtimeElixir.Observability.Telemetry
  alias RealtimeElixir.PubSub.RedisSubscriber

  @readyz_cache_table :bidpulse_readyz_cache

  def healthz(conn, _params) do
    json(conn, %{
      status: "ok",
      checks: %{process: "ok"}
    })
  end

  def readyz(conn, _params) do
    {status_code, body} = get_or_compute_readyz()

    conn
    |> put_status(status_code)
    |> json(body)
  end

  def metrics(conn, _params) do
    if metrics_authorized?(conn) do
      conn
      |> put_resp_content_type("text/plain; version=0.0.4")
      |> send_resp(200, Telemetry.scrape())
    else
      conn
      |> put_status(401)
      |> json(%{error: "unauthorized"})
    end
  end

  defp get_or_compute_readyz do
    ttl_ms = Application.get_env(:realtime_elixir, :readyz_cache_ttl_ms, 2_000)

    if is_integer(ttl_ms) and ttl_ms > 0 do
      ensure_readyz_table()
      now_ms = System.monotonic_time(:millisecond)

      case :ets.lookup(@readyz_cache_table, :readyz) do
        [{:readyz, expires_at, status_code, body}] when expires_at > now_ms ->
          {status_code, body}

        _ ->
          {status_code, body} = compute_readyz()
          :ets.insert(@readyz_cache_table, {:readyz, now_ms + ttl_ms, status_code, body})
          {status_code, body}
      end
    else
      compute_readyz()
    end
  rescue
    ArgumentError -> compute_readyz()
  end

  defp ensure_readyz_table do
    if :ets.whereis(@readyz_cache_table) == :undefined do
      :ets.new(@readyz_cache_table, [:named_table, :public, :set, read_concurrency: true])
    end
  end

  defp compute_readyz do
    core_status =
      case CoreClient.health_check() do
        :ok -> "ok"
        {:error, _} -> "down"
      end

    redis_required? = Application.get_env(:realtime_elixir, :start_redis_subscriber, true)

    redis_status =
      cond do
        not redis_required? -> "disabled"
        RedisSubscriber.ready?() -> "ok"
        true -> "down"
      end

    healthy? = core_status == "ok" and redis_status != "down"
    status_code = if healthy?, do: 200, else: 503
    status_label = if healthy?, do: "ok", else: "degraded"

    body = %{
      status: status_label,
      checks: %{
        core_go_grpc: core_status,
        redis_pubsub: redis_status
      }
    }

    {status_code, body}
  end

  defp metrics_authorized?(conn) do
    case Application.get_env(:realtime_elixir, :metrics_auth_token) do
      expected when is_binary(expected) and expected != "" ->
        case get_req_header(conn, "authorization") do
          ["Bearer " <> provided] ->
            byte_size(provided) == byte_size(expected) and
              Plug.Crypto.secure_compare(provided, expected)

          _ ->
            false
        end

      _ ->
        true
    end
  end
end
