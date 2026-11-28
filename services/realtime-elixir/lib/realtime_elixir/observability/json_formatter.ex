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
  @scrubbed_string_keys MapSet.new(Enum.map(@scrubbed_keys, &Atom.to_string/1))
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

  defp format_msg({:string, chardata}) do
    chardata |> IO.chardata_to_string() |> scrub_string() |> truncate()
  end

  defp format_msg({:report, report}) do
    report
    |> scrub_term()
    |> inspect(limit: 20, printable_limit: 512)
    |> scrub_string()
    |> truncate()
  end

  defp format_msg({fmt, args}) when is_list(args) do
    fmt |> :io_lib.format(args) |> IO.chardata_to_string() |> scrub_string() |> truncate()
  end

  defp format_msg(other),
    do: other |> inspect(limit: 20, printable_limit: 512) |> scrub_string() |> truncate()

  defp safe_value(v) when is_number(v) or is_boolean(v), do: v
  defp safe_value(v) when is_atom(v), do: Atom.to_string(v)
  defp safe_value(v) when is_binary(v), do: v |> scrub_string() |> truncate()

  defp safe_value(v),
    do:
      v
      |> scrub_term()
      |> inspect(limit: 20, printable_limit: 512)
      |> scrub_string()
      |> truncate()

  defp scrub_term(%_{} = struct), do: struct |> Map.from_struct() |> scrub_term()

  defp scrub_term(map) when is_map(map) do
    Map.new(map, fn {k, v} ->
      if scrubbed_key?(k), do: {k, "[REDACTED]"}, else: {k, scrub_term(v)}
    end)
  end

  defp scrub_term(list) when is_list(list) do
    Enum.map(list, fn
      {k, v} -> if scrubbed_key?(k), do: {k, "[REDACTED]"}, else: {k, scrub_term(v)}
      item -> scrub_term(item)
    end)
  end

  defp scrub_term(tuple) when is_tuple(tuple) do
    tuple |> Tuple.to_list() |> scrub_term() |> List.to_tuple()
  end

  defp scrub_term(val) when is_binary(val), do: scrub_string(val)
  defp scrub_term(val), do: val

  defp scrubbed_key?(k) when is_atom(k), do: k in @scrubbed_keys

  defp scrubbed_key?(k) when is_binary(k),
    do: MapSet.member?(@scrubbed_string_keys, String.downcase(k))

  defp scrubbed_key?(_), do: false

  defp scrub_string(str) when is_binary(str) do
    str
    |> String.replace(~r/(ws_ticket=)[^&\s"']+/, "\\1[REDACTED]")
    |> String.replace(~r/bidpulse-ticket\.[A-Za-z0-9._-]+/, "bidpulse-ticket.[REDACTED]")
    |> String.replace(~r/(?i)(password|token|secret)\s*([:=])\s*[^\s,;'"\)]+/, "\\1\\2[REDACTED]")
  end

  defp truncate(str) when byte_size(str) > @max_value_bytes do
    utf8_prefix(str, @max_value_bytes) <> "...[truncated]"
  end

  defp truncate(str), do: str

  defp utf8_prefix(str, max_bytes) do
    case str do
      <<prefix::binary-size(max_bytes), _rest::binary>> -> trim_incomplete_utf8(prefix)
      _ -> str
    end
  end

  defp trim_incomplete_utf8(bin) when is_binary(bin) do
    if String.valid?(bin) do
      bin
    else
      trim_incomplete_utf8(binary_part(bin, 0, byte_size(bin) - 1))
    end
  end
end
