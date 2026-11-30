defmodule RealtimeElixir.FakeCoreClient do
  @moduledoc false
  @behaviour RealtimeElixir.CoreClient

  use Agent

  def start_link(_opts \\ []) do
    Agent.start_link(fn -> initial_state() end, name: __MODULE__)
  end

  defp initial_state do
    %{
      healthy: true,
      tickets: %{},
      auctions: %{},
      fail_settle_times: 0,
      ending_soon_calls: %{}
    }
  end

  def reset! do
    Agent.update(__MODULE__, fn _ -> initial_state() end)
  end

  def set_healthy(healthy?) do
    Agent.update(__MODULE__, &%{&1 | healthy: healthy?})
  end

  def set_fail_settle_times(count) do
    Agent.update(__MODULE__, &%{&1 | fail_settle_times: count})
  end

  def put_ticket(ticket, claims) do
    Agent.update(__MODULE__, fn state ->
      put_in(state, [:tickets, ticket], claims)
    end)
  end

  def put_auction(auction) do
    Agent.update(__MODULE__, fn state ->
      put_in(state, [:auctions, auction.auction_id], auction)
    end)
  end

  def get_ending_soon_count(auction_id) do
    Agent.get(__MODULE__, &Map.get(&1.ending_soon_calls, auction_id, 0))
  end

  @impl true
  def get_auction_state(auction_id, _opts \\ []) do
    Agent.get(__MODULE__, fn state ->
      case Map.fetch(state.auctions, auction_id) do
        {:ok, auction} -> {:ok, auction}
        :error -> {:error, :not_found}
      end
    end)
  end

  @impl true
  def list_active_auctions(_page_size \\ 100, _opts \\ []) do
    Agent.get(__MODULE__, fn state ->
      active =
        state.auctions
        |> Map.values()
        |> Enum.filter(&(&1.status == "ACTIVE"))

      {:ok, active}
    end)
  end

  @impl true
  def verify_session(ws_ticket, _opts \\ []) do
    Agent.get_and_update(__MODULE__, fn state ->
      case Map.pop(state.tickets, ws_ticket) do
        {nil, new_tickets} ->
          {{:ok, %{valid: false, user_id: nil, role: nil, display_name: nil}},
           %{state | tickets: new_tickets}}

        {claims, new_tickets} ->
          {{:ok, Map.put(claims, :valid, true)}, %{state | tickets: new_tickets}}
      end
    end)
  end

  @impl true
  def place_bid(params, _opts \\ []) do
    Agent.get_and_update(__MODULE__, &do_place_bid(&1, params))
  end

  @impl true
  def settle_auction(auction_id, _idempotency_key, _opts \\ []) do
    Agent.get_and_update(__MODULE__, &do_settle_auction(&1, auction_id))
  end

  @impl true
  def notify_ending_soon(auction_id, _seconds_remaining, _opts \\ []) do
    Agent.get_and_update(__MODULE__, fn state ->
      calls = Map.update(state.ending_soon_calls, auction_id, 1, &(&1 + 1))

      {{:ok, %{auction_id: auction_id, already_notified: false, notified_count: 1}},
       %{state | ending_soon_calls: calls}}
    end)
  end

  @impl true
  def health_check do
    Agent.get(__MODULE__, fn state ->
      if state.healthy, do: :ok, else: {:error, :unavailable}
    end)
  end

  defp do_place_bid(state, params) do
    now = DateTime.utc_now()

    case Map.fetch(state.auctions, params.auction_id) do
      :error ->
        {reject_resp("AUCTION_NOT_FOUND", "auction not found", 0, 0, now), state}

      {:ok, a} ->
        evaluate_bid(state, a, params, now)
    end
  end

  defp evaluate_bid(state, %{status: status} = a, _params, now) when status != "ACTIVE" do
    {reject_resp(
       "AUCTION_NOT_ACTIVE",
       "auction is not active",
       a.min_next_bid_cents,
       a.current_price_cents,
       now
     ), state}
  end

  defp evaluate_bid(state, a, %{amount_cents: amount}, now)
       when amount < a.min_next_bid_cents do
    {reject_resp("BID_TOO_LOW", "bid too low", a.min_next_bid_cents, a.current_price_cents, now),
     state}
  end

  defp evaluate_bid(state, a, params, now) do
    {:ok, ends_dt, _} = DateTime.from_iso8601(a.ends_at)
    {new_ends_dt, extended?, ext_count} = apply_anti_snipe(a, ends_dt, now)
    new_ends_iso = DateTime.to_iso8601(new_ends_dt)
    min_next = params.amount_cents + a.min_increment_cents
    new_version = a.version + 1

    updated_auction = %{
      a
      | current_price_cents: params.amount_cents,
        min_next_bid_cents: min_next,
        bid_count: a.bid_count + 1,
        current_high_bidder_id: params.bidder_id,
        ends_at: new_ends_iso,
        version: new_version,
        anti_snipe: %{a.anti_snipe | extension_count: ext_count}
    }

    resp = %{
      accepted: true,
      rejection_reason: "UNSPECIFIED",
      message: "bid accepted",
      bid_id: "bid-#{new_version}",
      auction_id: params.auction_id,
      amount_cents: params.amount_cents,
      current_price_cents: params.amount_cents,
      min_next_bid_cents: min_next,
      bid_count: updated_auction.bid_count,
      ends_at: new_ends_iso,
      extended: extended?,
      extension_count: ext_count,
      previous_high_bidder_id: a.current_high_bidder_id,
      released_escrow_cents: a.current_price_cents,
      version: new_version,
      server_time: DateTime.to_iso8601(now)
    }

    {{:ok, resp}, put_in(state, [:auctions, params.auction_id], updated_auction)}
  end

  defp apply_anti_snipe(a, ends_dt, now) do
    diff_sec = DateTime.diff(ends_dt, now, :second)

    if diff_sec <= a.anti_snipe.window_seconds and
         a.anti_snipe.extension_count < a.anti_snipe.max_extensions do
      {DateTime.add(ends_dt, a.anti_snipe.extend_seconds, :second), true,
       a.anti_snipe.extension_count + 1}
    else
      {ends_dt, false, a.anti_snipe.extension_count}
    end
  end

  defp reject_resp(reason, message, min_next, current_price, now) do
    {:ok,
     %{
       accepted: false,
       rejection_reason: reason,
       message: message,
       min_next_bid_cents: min_next,
       current_price_cents: current_price,
       server_time: DateTime.to_iso8601(now)
     }}
  end

  defp do_settle_auction(%{fail_settle_times: n} = state, _auction_id) when n > 0 do
    {{:error, :unavailable}, %{state | fail_settle_times: n - 1}}
  end

  defp do_settle_auction(state, auction_id) do
    a = Map.fetch!(state.auctions, auction_id)
    now_iso = DateTime.utc_now() |> DateTime.to_iso8601()
    status = if a.bid_count > 0, do: "SETTLED", else: "NO_BIDS"
    new_version = a.version + 1
    updated = %{a | status: status, version: new_version}

    res = %{
      auction_id: auction_id,
      status: status,
      winner_id: a.current_high_bidder_id,
      winner_display_name: a.current_high_bidder_display_name,
      final_price_cents: a.current_price_cents,
      total_bids: a.bid_count,
      active_bidder_count: if(a.bid_count > 0, do: 1, else: 0),
      settled_at: now_iso,
      version: new_version
    }

    {{:ok, res}, put_in(state, [:auctions, auction_id], updated)}
  end
end
