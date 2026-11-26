defmodule RealtimeElixir.Auctions.AuctionSupervisor do
  @moduledoc false
  use DynamicSupervisor

  alias RealtimeElixir.Auctions.{AuctionRegistry, AuctionServer}

  def start_link(opts \\ []) do
    DynamicSupervisor.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @impl true
  def init(_opts) do
    DynamicSupervisor.init(strategy: :one_for_one)
  end

  @spec ensure_started(String.t()) :: {:ok, pid()} | {:error, term()}
  def ensure_started(auction_id) do
    case AuctionRegistry.lookup(auction_id) do
      {:ok, pid} ->
        {:ok, pid}

      :error ->
        spec = {AuctionServer, auction_id}

        case DynamicSupervisor.start_child(__MODULE__, spec) do
          {:ok, pid} ->
            emit_active_count()
            {:ok, pid}

          {:error, {:already_started, pid}} ->
            {:ok, pid}

          {:error, reason} ->
            {:error, reason}
        end
    end
  end

  @spec stop_auction(String.t()) :: :ok
  def stop_auction(auction_id) do
    case AuctionRegistry.lookup(auction_id) do
      {:ok, pid} ->
        _ = DynamicSupervisor.terminate_child(__MODULE__, pid)
        emit_active_count()
        :ok

      :error ->
        :ok
    end
  end

  defp emit_active_count do
    :telemetry.execute(
      [:bidpulse, :auction_servers, :gauge],
      %{count: AuctionRegistry.count()},
      %{}
    )
  end
end
