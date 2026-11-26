defmodule RealtimeElixir.Observability.JsonFormatter do
  @moduledoc false

  @scrubbed_keys ~w(password token ws_ticket secret secret_key_base authorization cookie)a

  @spec format(Logger.level(), Logger.message(), Logger.Formatter.date_time_ms(), keyword()) ::
          iodata()
  def format(level, message, timestamp, metadata) do
    entry = %{
      timestamp: format_timestamp(timestamp),
      level: to_string(level),
      service: "realtime-elixir",
      msg: IO.chardata_to_string(message)
    }

    enriched =
      metadata
      |> Keyword.take([:trace_id, :request_id, :auction_id, :user_id, :pid, :reason])
      |> Enum.reduce(entry, fn {k, v}, acc ->
        if k in @scrubbed_keys do
          Map.put(acc, k, "[REDACTED]")
        else
          Map.put(acc, k, safe_value(v))
        end
      end)

    case Jason.encode(enriched) do
      {:ok, json} -> [json, "\n"]
      {:error, _} -> ["{\"service\":\"realtime-elixir\",\"level\":\"error\",\"msg\":\"log_encode_error\"}\n"]
    end
  end

  defp format_timestamp({{y, m, d}, {hh, mm, ss, ms}}) do
    with {:ok, dt} <- NaiveDateTime.new(y, m, d, hh, mm, ss, {ms * 1000, 3}) do
      NaiveDateTime.to_iso8601(dt) <> "Z"
    else
      _ -> DateTime.utc_now() |> DateTime.to_iso8601()
    end
  end

  defp format_timestamp(_), do: DateTime.utc_now() |> DateTime.to_iso8601()

  defp safe_value(v) when is_binary(v) or is_number(v) or is_boolean(v), do: v
  defp safe_value(v) when is_atom(v), do: Atom.to_string(v)
  defp safe_value(v), do: inspect(v)
end
