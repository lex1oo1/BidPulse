defmodule RealtimeElixir.Auctions.AuctionRegistry do
  @moduledoc false

  @registry __MODULE__

  def child_spec(_opts) do
    Registry.child_spec(keys: :unique, name: @registry)
  end

  @spec via_tuple(String.t()) :: {:via, Registry, {module(), String.t()}}
  def via_tuple(auction_id), do: {:via, Registry, {@registry, auction_id}}

  @spec lookup(String.t()) :: {:ok, pid()} | :error
  def lookup(auction_id) do
    case Registry.lookup(@registry, auction_id) do
      [{pid, _}] -> {:ok, pid}
      [] -> :error
    end
  end

  @spec count() :: non_neg_integer()
  def count do
    Registry.count(@registry)
  end
end
