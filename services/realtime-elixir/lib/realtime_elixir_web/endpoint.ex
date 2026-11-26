defmodule RealtimeElixirWeb.Endpoint do
  use Phoenix.Endpoint, otp_app: :realtime_elixir

  socket("/socket", RealtimeElixirWeb.UserSocket,
    websocket: [
      check_origin: {__MODULE__, :check_origin?, []},
      timeout: 45_000
    ],
    longpoll: false
  )

  plug(Plug.RequestId)
  plug(Plug.Telemetry, event_prefix: [:phoenix, :endpoint])

  plug(Plug.Parsers,
    parsers: [:json],
    pass: ["application/json"],
    json_decoder: Phoenix.json_library()
  )

  plug(RealtimeElixirWeb.Router)

  def check_origin?(%URI{} = uri) do
    configured =
      Application.get_env(:realtime_elixir, __MODULE__, [])
      |> Keyword.get(:check_origin, false)

    case configured do
      false ->
        true

      origins when is_list(origins) ->
        origin = "#{uri.scheme}://#{uri.host}#{if uri.port, do: ":#{uri.port}", else: ""}"
        origin in origins
    end
  end
end
