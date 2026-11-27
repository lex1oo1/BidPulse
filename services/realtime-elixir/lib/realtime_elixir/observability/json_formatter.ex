defmodule RealtimeElixir.Observability.JsonFormatter do
  @moduledoc """
  Erlang :logger formatter emitting single-line structured JSON with
  metadata enrichment, bounded value sizing, and secret scrubbing.
  """

  @scrubbed_keys ~w(
    password token ws_ticket secret secret_key_base
    authorization cookie csrf csrf_token
  )a
  @allowed_meta_keys ~w(
    trace_id request_id auction_id user_id channel pid reason module function
  )a
  @max_value_bytes 512

  @spec format(:logger.log_event(), :logger.formatter_config()) :: iodata()
  def format(%{level: level, msg: msg, meta: meta}, _config) do
    entry = %{
      timestamp: format_timestamp(meta),
      level: to_string(level),
      service: "realtime-elixir",
      msg: format_msg(msg)
    }

    enriched =
      meta
      |> extract_mfa()
      |> merge_safe_metadata(entry)

    case Jason.encode(enriched) do
      {:ok, json} ->
        [json, "\n"]

      {:error, _} ->
        ["{\"service\":\"realtime-elixir\",\"level\":\"error\",\"msg\":\"log_encode_error\"}\n"]
    end
  end

  defp format_timestamp(%{time: us}) when is_integer(us) do
    us |> DateTime.from_unix!(:microsecond) |> DateTime.to_iso8601()
  end

  defp format_timestamp(_meta), do: DateTime.utc_now() |> DateTime.to_iso8601()

  defp extract_mfa(%{mfa: {mod, fun, arity}} = meta) do
    meta
    |> Map.put_new(:module, inspect(mod))
    |> Map.put_new(:function, "#{fun}/#{arity}")
  end

  defp extract_mfa(meta), do: meta

  defp merge_safe_metadata(meta, entry) do
    allowed = Map.take(meta, @allowed_meta_keys)
    scrubbed = Map.take(meta, @scrubbed_keys)

    entry
    |> apply_metadata(allowed)
    |> apply_scrubbed(scrubbed)
  end

  defp apply_metadata(acc, allowed) do
    Enum.reduce(allowed, acc, fn {k, v}, inner ->
      if k in @scrubbed_keys do
        Map.put(inner, k, "[REDACTED]")
      else
        Map.put(inner, k, safe_value(v))
      end
    end)
  end

  defp apply_scrubbed(acc, scrubbed) do
    Enum.reduce(scrubbed, acc, fn {k, _v}, inner ->
      Map.put(inner, k, "[REDACTED]")
    end)
  end

  defp format_msg({:string, chardata}), do: IO.chardata_to_string(chardata)
  defp format_msg({:report, report}), do: truncate(inspect(report))

  defp format_msg({fmt, args}) when is_list(args) do
    fmt |> :io_lib.format(args) |> IO.chardata_to_string()
  end

  defp format_msg(other), do: truncate(inspect(other))

  defp safe_value(v) when is_number(v) or is_boolean(v), do: v
  defp safe_value(v) when is_atom(v), do: Atom.to_string(v)
  defp safe_value(v) when is_binary(v), do: truncate(v)
  defp safe_value(v), do: v |> inspect() |> truncate()

  defp truncate(str) when byte_size(str) > @max_value_bytes do
    binary_part(str, 0, @max_value_bytes) <> "...[truncated]"
  end

  defp truncate(str), do: str
end
