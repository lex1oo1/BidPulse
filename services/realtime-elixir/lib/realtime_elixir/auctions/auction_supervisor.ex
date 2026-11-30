defmodule RealtimeElixir.Auctions.AuctionSupervisor do
  @moduledoc false
  use DynamicSupervisor

  alias RealtimeElixir.Auctions.{AuctionRegistry, AuctionServer}

  @default_max_children 10_000

  def start_link(opts \\ []) do
    DynamicSupervisor.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @impl true
  def init(_opts) do
    max_children =
      Application.get_env(:realtime_elixir, :max_auction_servers, @default_max_children)

    DynamicSupervisor.init(strategy: :one_for_one, max_children: max_children)
  end

  @spec ensure_started(String.t(), map() | nil) :: {:ok, pid()} | {:error, term()}
  def ensure_started(auction_id, initial_snapshot \\ nil) do
    normalized_id = String.downcase(auction_id)

    case AuctionRegistry.lookup(normalized_id) do
      {:ok, pid} ->
        {:ok, pid}

      :error ->
        child_arg =
          if is_map(initial_snapshot) do
            {normalized_id, initial_snapshot}
          else
            normalized_id
          end

        spec = {AuctionServer, child_arg}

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
    normalized_id = String.downcase(auction_id)

    case AuctionRegistry.lookup(normalized_id) do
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
