defmodule RealtimeElixirWeb.HealthEndpointTest do
  use ExUnit.Case, async: false
  import Plug.Test
  import Plug.Conn

  alias RealtimeElixir.FakeCoreClient

  setup do
    FakeCoreClient.reset!()
    :ok
  end

  test "GET /healthz, /readyz, and /metrics with strict security headers" do
    conn =
      conn(:get, "/healthz")
      |> RealtimeElixirWeb.Endpoint.call([])

    assert conn.status == 200
    assert get_resp_header(conn, "x-content-type-options") == ["nosniff"]
    assert get_resp_header(conn, "x-frame-options") == ["DENY"]
    assert get_resp_header(conn, "cache-control") == ["no-store"]
    assert Jason.decode!(conn.resp_body)["status"] == "ok"

    ready_conn =
      conn(:get, "/readyz")
      |> RealtimeElixirWeb.Endpoint.call([])

    assert ready_conn.status == 200
    assert Jason.decode!(ready_conn.resp_body)["status"] == "ok"

    FakeCoreClient.set_healthy(false)

    degraded_conn =
      conn(:get, "/readyz")
      |> RealtimeElixirWeb.Endpoint.call([])

    assert degraded_conn.status == 503
    assert Jason.decode!(degraded_conn.resp_body)["status"] == "degraded"

    metrics_conn =
      conn(:get, "/metrics")
      |> RealtimeElixirWeb.Endpoint.call([])

    assert metrics_conn.status == 200
    assert metrics_conn.resp_body =~ "bidpulse_"
  end
end
