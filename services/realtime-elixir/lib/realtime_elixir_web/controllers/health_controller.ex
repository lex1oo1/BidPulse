defmodule RealtimeElixirWeb.HealthController do
  use Phoenix.Controller, formats: [:json]
  import Plug.Conn

  alias RealtimeElixir.CoreClient
  alias RealtimeElixir.Observability.Telemetry
  alias RealtimeElixir.PubSub.RedisSubscriber

  def healthz(conn, _params) do
    json(conn, %{
      status: "ok",
      checks: %{process: "ok"}
    })
  end

  def readyz(conn, _params) do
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

    conn
    |> put_status(status_code)
    |> json(%{
      status: status_label,
      checks: %{
        core_go_grpc: core_status,
        redis_pubsub: redis_status
      }
    })
  end

  def metrics(conn, _params) do
    conn
    |> put_resp_content_type("text/plain; version=0.0.4")
    |> send_resp(200, Telemetry.scrape())
  end
end
