defmodule RealtimeElixir.CoreClient do
  @moduledoc """
  Behaviour and dispatcher for synchronous gRPC calls to core-go AuctionService.
  """

  @callback get_auction_state(auction_id :: String.t(), opts :: keyword()) ::
              {:ok, map()} | {:error, term()}
  @callback list_active_auctions(page_size :: pos_integer(), opts :: keyword()) ::
              {:ok, [map()]} | {:error, term()}
  @callback place_bid(params :: map(), opts :: keyword()) ::
              {:ok, map()} | {:error, term()}
  @callback settle_auction(
              auction_id :: String.t(),
              idempotency_key :: String.t(),
              opts :: keyword()
            ) ::
              {:ok, map()} | {:error, term()}
  @callback notify_ending_soon(
              auction_id :: String.t(),
              seconds_remaining :: pos_integer(),
              opts :: keyword()
            ) ::
              {:ok, map()} | {:error, term()}
  @callback verify_session(ws_ticket :: String.t(), opts :: keyword()) ::
              {:ok, map()} | {:error, term()}
  @callback health_check() :: :ok | {:error, term()}

  def adapter do
    Application.get_env(:realtime_elixir, :core_client, RealtimeElixir.CoreClient.GRPCClient)
  end

  def get_auction_state(auction_id, opts \\ []), do: adapter().get_auction_state(auction_id, opts)

  def list_active_auctions(page_size \\ 100, opts \\ []),
    do: adapter().list_active_auctions(page_size, opts)

  def place_bid(params, opts \\ []), do: adapter().place_bid(params, opts)

  def settle_auction(auction_id, idempotency_key, opts \\ []),
    do: adapter().settle_auction(auction_id, idempotency_key, opts)

  def notify_ending_soon(auction_id, seconds_remaining, opts \\ []),
    do: adapter().notify_ending_soon(auction_id, seconds_remaining, opts)

  def verify_session(ws_ticket, opts \\ []), do: adapter().verify_session(ws_ticket, opts)
  def health_check, do: adapter().health_check()
end
