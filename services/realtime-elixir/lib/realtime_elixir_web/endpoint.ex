defmodule RealtimeElixirWeb.Endpoint do
  use Phoenix.Endpoint, otp_app: :realtime_elixir

  plug(RealtimeElixirWeb.AuthWebSocketPlug)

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
      |> Keyword.get(:check_origin, [])

    case configured do
      false ->
        true

      :allow_all ->
        true

      origins when is_list(origins) ->
        case normalize_origin(uri) do
          nil -> false
          origin -> Enum.any?(origins, &(normalize_origin(&1) == origin))
        end

      _ ->
        false
    end
  end

  defp normalize_origin(raw) when is_binary(raw) do
    raw |> String.trim() |> URI.parse() |> normalize_origin()
  end

  defp normalize_origin(%URI{scheme: scheme, host: host, port: port})
       when is_binary(scheme) and scheme != "" and is_binary(host) and host != "" do
    s = String.downcase(scheme)
    h = String.downcase(host)

    default_port? =
      is_nil(port) or (s in ["http", "ws"] and port == 80) or
        (s in ["https", "wss"] and port == 443)

    if default_port?, do: "#{s}://#{h}", else: "#{s}://#{h}:#{port}"
  end

  defp normalize_origin(_), do: nil
end
