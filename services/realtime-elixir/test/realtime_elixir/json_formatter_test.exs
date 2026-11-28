defmodule RealtimeElixir.Observability.JsonFormatterTest do
  use ExUnit.Case, async: true

  alias RealtimeElixir.Observability.JsonFormatter

  test "formats structured JSON with module/function, scrubbing, and truncation" do
    long_reason = String.duplicate("x", 700)

    event = %{
      level: :warning,
      msg: {:string, "ws auth failed"},
      meta: %{
        time: 1_764_244_800_000_000,
        mfa: {RealtimeElixirWeb.UserSocket, :connect, 3},
        auction_id: "auc-123",
        user_id: "usr-456",
        ws_ticket: "secret-ticket-value",
        token: "secret-token",
        reason: long_reason
      }
    }

    encoded = event |> JsonFormatter.format(%{}) |> IO.iodata_to_binary()
    assert String.ends_with?(encoded, "\n")

    decoded = Jason.decode!(encoded)
    assert decoded["service"] == "realtime-elixir"
    assert decoded["level"] == "warning"
    assert decoded["msg"] == "ws auth failed"
    assert decoded["module"] == "RealtimeElixirWeb.UserSocket"
    assert decoded["function"] == "connect/3"
    assert decoded["auction_id"] == "auc-123"
    assert decoded["user_id"] == "usr-456"
    assert decoded["ws_ticket"] == "[REDACTED]"
    assert decoded["token"] == "[REDACTED]"
    assert String.ends_with?(decoded["reason"], "...[truncated]")
    assert byte_size(decoded["reason"]) < 540
  end

  test "scrubs nested reports, ws_ticket strings, and preserves UTF-8 on truncation" do
    multibyte = String.duplicate("é", 300)

    event = %{
      level: :info,
      msg:
        {:report,
         %{
           url: "wss://ws.test/socket?ws_ticket=secret999",
           nested: %{password: "hunter2"},
           note: multibyte
         }},
      meta: %{
        time: 1_764_244_800_000_000,
        reason: multibyte
      }
    }

    encoded = event |> JsonFormatter.format(%{}) |> IO.iodata_to_binary()
    decoded = Jason.decode!(encoded)
    assert String.valid?(decoded["msg"])
    assert String.valid?(decoded["reason"])
    refute decoded["msg"] =~ "secret999"
    refute decoded["msg"] =~ "hunter2"
    assert decoded["msg"] =~ "[REDACTED]"
  end
end
