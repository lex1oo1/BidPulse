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

  test "enforces /metrics Bearer auth when configured and supports HSTS" do
    on_exit(fn ->
      Application.delete_env(:realtime_elixir, :metrics_auth_token)
      Application.delete_env(:realtime_elixir, :enable_hsts)
    end)

    Application.put_env(:realtime_elixir, :metrics_auth_token, "metrics-secret-token")
    Application.put_env(:realtime_elixir, :enable_hsts, true)

    unauth_conn = conn(:get, "/metrics") |> RealtimeElixirWeb.Endpoint.call([])
    assert unauth_conn.status == 401

    bad_conn =
      conn(:get, "/metrics")
      |> put_req_header("authorization", "Bearer wrong-token")
      |> RealtimeElixirWeb.Endpoint.call([])

    assert bad_conn.status == 401

    ok_conn =
      conn(:get, "/metrics")
      |> put_req_header("authorization", "Bearer metrics-secret-token")
      |> RealtimeElixirWeb.Endpoint.call([])

    assert ok_conn.status == 200

    assert get_resp_header(ok_conn, "strict-transport-security") == [
             "max-age=63072000; includeSubDomains"
           ]
  end

  test "Endpoint.check_origin? normalizes case and default ports and fails closed by default" do
    orig = Application.get_env(:realtime_elixir, RealtimeElixirWeb.Endpoint, [])

    on_exit(fn ->
      Application.put_env(:realtime_elixir, RealtimeElixirWeb.Endpoint, orig)
    end)

    Application.put_env(
      :realtime_elixir,
      RealtimeElixirWeb.Endpoint,
      Keyword.delete(orig, :check_origin)
    )

    refute RealtimeElixirWeb.Endpoint.check_origin?(URI.parse("https://app.example.com"))

    Application.put_env(
      :realtime_elixir,
      RealtimeElixirWeb.Endpoint,
      Keyword.put(orig, :check_origin, ["https://app.example.com"])
    )

    assert RealtimeElixirWeb.Endpoint.check_origin?(URI.parse("HTTPS://APP.EXAMPLE.COM:443"))
    refute RealtimeElixirWeb.Endpoint.check_origin?(URI.parse("https://evil.example.com"))
  end
end
