defmodule RealtimeElixirWeb.Router do
  use Phoenix.Router
  import Plug.Conn

  pipeline :api do
    plug(:accepts, ["json"])
    plug(:put_security_headers)
  end

  scope "/", RealtimeElixirWeb do
    pipe_through(:api)

    get("/healthz", HealthController, :healthz)
    get("/readyz", HealthController, :readyz)
    get("/metrics", HealthController, :metrics)
  end

  defp put_security_headers(conn, _opts) do
    conn
    |> put_resp_header("x-content-type-options", "nosniff")
    |> put_resp_header("x-frame-options", "DENY")
    |> put_resp_header("content-security-policy", "default-src 'none'; frame-ancestors 'none'")
    |> put_resp_header("referrer-policy", "no-referrer")
    |> put_resp_header("cache-control", "no-store")
    |> maybe_put_hsts()
  end

  defp maybe_put_hsts(conn) do
    if Application.get_env(:realtime_elixir, :enable_hsts, false) do
      put_resp_header(conn, "strict-transport-security", "max-age=63072000; includeSubDomains")
    else
      conn
    end
  end
end
