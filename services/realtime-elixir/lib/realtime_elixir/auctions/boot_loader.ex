defmodule RealtimeElixir.Auctions.BootLoader do
  @moduledoc """
  Warms the AuctionSupervisor tree for all active auctions on node startup.
  """
  use GenServer
  require Logger

  alias RealtimeElixir.Auctions.AuctionSupervisor
  alias RealtimeElixir.CoreClient

  @retry_delay_ms 3_000

  def start_link(opts \\ []) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @impl true
  def init(_opts) do
    {:ok, %{loaded: false}, {:continue, :load_active}}
  end

  @impl true
  def handle_continue(:load_active, state) do
    {:noreply, load_active_auctions(state)}
  end

  @impl true
  def handle_info(:retry_load, state) do
    {:noreply, load_active_auctions(state)}
  end

  def handle_info(msg, state) do
    Logger.warning("BootLoader received unexpected message", reason: inspect(msg))
    {:noreply, state}
  end

  defp load_active_auctions(state) do
    case CoreClient.list_active_auctions(100) do
      {:ok, auctions} ->
        Enum.each(auctions, fn a ->
          _ = AuctionSupervisor.ensure_started(a.auction_id)
        end)

        Logger.info("BootLoader warmed #{length(auctions)} active auction server(s)")
        %{state | loaded: true}

      {:error, reason} ->
        Logger.warning("BootLoader failed to query active auctions", reason: inspect(reason))
        Process.send_after(self(), :retry_load, @retry_delay_ms)
        state
    end
  end
end
