defmodule RealtimeElixir.RateLimiter do
  @moduledoc """
  ETS-backed sliding-window rate limiter for WebSocket commands.
  """
  use GenServer

  @table :bidpulse_rate_limiter
  @sweep_interval_ms 60_000

  def start_link(opts \\ []) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @spec allow?(term(), pos_integer(), pos_integer()) :: boolean()
  def allow?(key, limit, window_ms) when is_integer(limit) and limit > 0 and window_ms > 0 do
    now_ms = System.monotonic_time(:millisecond)
    bucket = div(now_ms, window_ms)
    ets_key = {key, bucket}
    expires_at = (bucket + 2) * window_ms

    case :ets.update_counter(@table, ets_key, {2, 1}, {ets_key, 0, expires_at}) do
      count when count <= limit -> true
      _ -> false
    end
  rescue
    ArgumentError -> true
  end

  @spec reset!() :: :ok
  def reset! do
    if :ets.whereis(@table) != :undefined do
      :ets.delete_all_objects(@table)
    end

    :ok
  end

  @impl true
  def init(_opts) do
    table = :ets.new(@table, [:named_table, :public, :set, write_concurrency: true])
    schedule_sweep()
    {:ok, %{table: table}}
  end

  @impl true
  def handle_info(:sweep, state) do
    now_ms = System.monotonic_time(:millisecond)

    :ets.select_delete(@table, [
      {{:_, :_, :"$1"}, [{:<, :"$1", now_ms}], [true]}
    ])

    schedule_sweep()
    {:noreply, state}
  end

  defp schedule_sweep do
    Process.send_after(self(), :sweep, @sweep_interval_ms)
  end
end
