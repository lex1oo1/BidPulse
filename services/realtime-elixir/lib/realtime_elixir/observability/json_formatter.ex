defmodule RealtimeElixir.Observability.JsonFormatter do
  @moduledoc """
  Erlang :logger formatter emitting single-line structured JSON with secret scrubbing.
  """

  @scrubbed_keys ~w(password token ws_ticket secret secret_key_base authorization cookie)a

  @spec format(:logger.log_event(), :logger.formatter_config()) :: iodata()
  def format(%{level: level, msg: msg, meta: meta}, _config) do
    timestamp =
      case Map.get(meta, :time) do
        us when is_integer(us) ->
          us |> DateTime.from_unix!(:microsecond) |> DateTime.to_iso8601()

        _ ->
          DateTime.utc_now() |> DateTime.to_iso8601()
      end

    entry = %{
      timestamp: timestamp,
      level: to_string(level),
      service: "realtime-elixir",
      msg: format_msg(msg)
    }

    enriched =
      meta
      |> Map.take([:trace_id, :request_id, :auction_id, :user_id, :pid, :reason])
      |> Enum.reduce(entry, fn {k, v}, acc ->
        if k in @scrubbed_keys do
          Map.put(acc, k, "[REDACTED]")
        else
          Map.put(acc, k, safe_value(v))
        end
      end)

    case Jason.encode(enriched) do
      {:ok, json} ->
        [json, "\n"]

      {:error, _} ->
        ["{\"service\":\"realtime-elixir\",\"level\":\"error\",\"msg\":\"log_encode_error\"}\n"]
    end
  end

  defp format_msg({:string, chardata}), do: IO.chardata_to_string(chardata)
  defp format_msg({:report, report}), do: inspect(report)

  defp format_msg({fmt, args}) when is_list(args) do
    fmt |> :io_lib.format(args) |> IO.chardata_to_string()
  end

  defp format_msg(other), do: inspect(other)

  defp safe_value(v) when is_binary(v) or is_number(v) or is_boolean(v), do: v
  defp safe_value(v) when is_atom(v), do: Atom.to_string(v)
  defp safe_value(v), do: inspect(v)
end
