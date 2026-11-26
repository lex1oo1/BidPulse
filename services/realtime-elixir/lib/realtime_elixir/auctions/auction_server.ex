defmodule RealtimeElixir.Auctions.AuctionServer do
  @moduledoc """
  Per-auction GenServer state machine managing authoritative countdown timers,
  anti-sniping rescheduling, T-60s ending-soon alerts, T-0 settlement, and
  monotonic version-guarded PubSub broadcasts.
  """
  use GenServer, restart: :transient
  require Logger

  alias RealtimeElixir.Auctions.AuctionRegistry
  alias RealtimeElixir.CoreClient
  alias RealtimeElixirWeb.Presence

  @ending_soon_threshold_sec 60
  @max_settle_retries 5
  @hydrate_retry_ms 1_000

  def child_spec(auction_id) do
    %{
      id: {__MODULE__, auction_id},
      start: {__MODULE__, :start_link, [auction_id]},
      restart: :transient,
      shutdown: 5_000,
      type: :worker
    }
  end

  def start_link(auction_id) do
    GenServer.start_link(__MODULE__, auction_id, name: AuctionRegistry.via_tuple(auction_id))
  end

  @spec get_snapshot(String.t()) :: {:ok, map()} | {:error, term()}
  def get_snapshot(auction_id) do
    GenServer.call(AuctionRegistry.via_tuple(auction_id), :get_snapshot, 5_000)
  end

  @spec apply_bid_accepted(String.t(), map()) :: :ok
  def apply_bid_accepted(auction_id, event) do
    case AuctionRegistry.lookup(auction_id) do
      {:ok, pid} -> GenServer.cast(pid, {:apply_bid_accepted, event})
      :error -> :ok
    end
  end

  @spec apply_auction_settled(String.t(), map()) :: :ok
  def apply_auction_settled(auction_id, event) do
    case AuctionRegistry.lookup(auction_id) do
      {:ok, pid} -> GenServer.cast(pid, {:apply_auction_settled, event})
      :error -> :ok
    end
  end

  @impl true
  def init(auction_id) do
    Logger.metadata(auction_id: auction_id)

    state = %{
      auction_id: auction_id,
      hydrated: false,
      snapshot: nil,
      ending_soon_ref: nil,
      ending_soon_sent: false,
      settle_ref: nil,
      settle_attempts: 0
    }

    {:ok, state, {:continue, :hydrate}}
  end

  @impl true
  def handle_continue(:hydrate, state) do
    {:noreply, hydrate_from_core(state)}
  end

  @impl true
  def handle_call(:get_snapshot, _from, %{hydrated: false} = state) do
    new_state = hydrate_from_core(state)

    if new_state.hydrated do
      {:reply, {:ok, build_client_snapshot(new_state)}, new_state}
    else
      {:reply, {:error, :unavailable}, new_state}
    end
  end

  def handle_call(:get_snapshot, _from, state) do
    {:reply, {:ok, build_client_snapshot(state)}, state}
  end

  @impl true
  def handle_cast({:apply_bid_accepted, event}, %{hydrated: false} = state) do
    new_state = hydrate_from_core(state)
    handle_cast({:apply_bid_accepted, event}, new_state)
  end

  def handle_cast({:apply_bid_accepted, event}, state) do
    incoming_version = fetch_field(event, :version)
    current_version = state.snapshot.version

    if is_integer(incoming_version) and incoming_version > current_version do
      prev_ends_at = state.snapshot.ends_at
      new_ends_at = fetch_field(event, :ends_at) || prev_ends_at
      extended? = fetch_field(event, :extended) == true
      ext_count = fetch_field(event, :extension_count) || state.snapshot.anti_snipe.extension_count
      bidder_id = fetch_field(event, :bidder_id) || state.snapshot.current_high_bidder_id

      bidder_name =
        fetch_field(event, :bidder_display_name) ||
          state.snapshot.current_high_bidder_display_name

      amount_cents =
        fetch_field(event, :amount_cents) || fetch_field(event, :current_price_cents) ||
          state.snapshot.current_price_cents

      min_next = fetch_field(event, :min_next_bid_cents) || state.snapshot.min_next_bid_cents
      bid_count = fetch_field(event, :bid_count) || state.snapshot.bid_count
      server_time = fetch_field(event, :server_time) || DateTime.utc_now() |> DateTime.to_iso8601()

      updated_snapshot = %{
        state.snapshot
        | current_price_cents: amount_cents,
          min_next_bid_cents: min_next,
          bid_count: bid_count,
          current_high_bidder_id: bidder_id,
          current_high_bidder_display_name: bidder_name,
          ends_at: new_ends_at,
          server_time: server_time,
          version: incoming_version,
          anti_snipe: %{state.snapshot.anti_snipe | extension_count: ext_count}
      }

      bid_payload = %{
        "auction_id" => state.auction_id,
        "bid_id" => fetch_field(event, :bid_id),
        "bidder_id" => bidder_id,
        "bidder_display_name" => bidder_name,
        "amount_cents" => amount_cents,
        "min_next_bid_cents" => min_next,
        "bid_count" => bid_count,
        "ends_at" => new_ends_at,
        "extended" => extended?,
        "extension_count" => ext_count,
        "version" => incoming_version,
        "server_time" => server_time
      }

      broadcast_auction(state.auction_id, "bid_accepted", bid_payload)

      if extended? do
        ext_payload = %{
          "auction_id" => state.auction_id,
          "trigger_bid_id" => fetch_field(event, :bid_id),
          "previous_ends_at" => prev_ends_at,
          "new_ends_at" => new_ends_at,
          "extended_by_seconds" => updated_snapshot.anti_snipe.extend_seconds,
          "extension_count" => ext_count,
          "max_extensions" => updated_snapshot.anti_snipe.max_extensions,
          "version" => incoming_version,
          "server_time" => server_time
        }

        broadcast_auction(state.auction_id, "auction_extended", ext_payload)
      end

      broadcast_lobby(updated_snapshot)

      new_state =
        %{state | snapshot: updated_snapshot}
        |> schedule_timers()

      {:noreply, new_state}
    else
      {:noreply, state}
    end
  end

  def handle_cast({:apply_auction_settled, _event}, %{hydrated: false} = state),
    do: {:noreply, state}

  def handle_cast({:apply_auction_settled, event}, state) do
    incoming_version = fetch_field(event, :version) || 0

    if incoming_version > state.snapshot.version do
      status = fetch_field(event, :status) || "SETTLED"
      final_price = fetch_field(event, :final_price_cents) || state.snapshot.current_price_cents
      total_bids = fetch_field(event, :total_bids) || state.snapshot.bid_count
      settled_at = fetch_field(event, :settled_at) || DateTime.utc_now() |> DateTime.to_iso8601()

      updated_snapshot = %{
        state.snapshot
        | status: status,
          current_price_cents: final_price,
          bid_count: total_bids,
          version: incoming_version
      }

      settled_payload = %{
        "auction_id" => state.auction_id,
        "status" => status,
        "winner_id" => fetch_field(event, :winner_id),
        "winner_display_name" => fetch_field(event, :winner_display_name),
        "final_price_cents" => final_price,
        "total_bids" => total_bids,
        "settled_at" => settled_at,
        "version" => incoming_version
      }

      broadcast_auction(state.auction_id, "auction_settled", settled_payload)
      broadcast_lobby(updated_snapshot)

      new_state =
        state
        |> cancel_timers()
        |> Map.put(:snapshot, updated_snapshot)

      {:noreply, new_state}
    else
      {:noreply, state}
    end
  end

  @impl true
  def handle_info(:retry_hydrate, state) do
    {:noreply, hydrate_from_core(state)}
  end

  def handle_info(:ending_soon_tick, %{snapshot: %{status: "ACTIVE"}} = state) do
    if not state.ending_soon_sent do
      remaining = max(1, remaining_seconds(state.snapshot.ends_at))
      _ = CoreClient.notify_ending_soon(state.auction_id, remaining)
      {:noreply, %{state | ending_soon_ref: nil, ending_soon_sent: true}}
    else
      {:noreply, %{state | ending_soon_ref: nil}}
    end
  end

  def handle_info(:ending_soon_tick, state), do: {:noreply, %{state | ending_soon_ref: nil}}

  def handle_info(:settle_tick, %{snapshot: %{status: "ACTIVE"}} = state) do
    remaining_ms = remaining_ms(state.snapshot.ends_at)

    if remaining_ms > 50 do
      {:noreply, schedule_timers(%{state | settle_ref: nil})}
    else
      idem_key = "settle:#{state.auction_id}:v#{state.snapshot.version}"

      case CoreClient.settle_auction(state.auction_id, idem_key) do
        {:ok, res} ->
          handle_cast({:apply_auction_settled, res}, %{state | settle_ref: nil, settle_attempts: 0})

        {:error, reason} ->
          attempt = state.settle_attempts + 1

          if attempt <= @max_settle_retries do
            backoff_ms = trunc(:math.pow(2, attempt - 1) * 500)

            Logger.warning(
              "SettleAuction failed (attempt #{attempt}): #{inspect(reason)}; retrying in #{backoff_ms}ms"
            )

            ref = Process.send_after(self(), :settle_tick, backoff_ms)
            {:noreply, %{state | settle_ref: ref, settle_attempts: attempt}}
          else
            Logger.error("SettleAuction exhausted retries: #{inspect(reason)}")
            {:noreply, %{state | settle_ref: nil}}
          end
      end
    end
  end

  def handle_info(:settle_tick, state), do: {:noreply, %{state | settle_ref: nil}}

  defp hydrate_from_core(state) do
    case CoreClient.get_auction_state(state.auction_id) do
      {:ok, snapshot} ->
        %{state | hydrated: true, snapshot: snapshot}
        |> schedule_timers()

      {:error, reason} ->
        Logger.warning("Hydration failed for #{state.auction_id}: #{inspect(reason)}")
        Process.send_after(self(), :retry_hydrate, @hydrate_retry_ms)
        state
    end
  end

  defp schedule_timers(%{snapshot: %{status: "ACTIVE"}} = state) do
    state = cancel_timers(state)
    ms_until_end = remaining_ms(state.snapshot.ends_at)

    settle_ref = Process.send_after(self(), :settle_tick, ms_until_end)

    ending_soon_ref =
      if not state.ending_soon_sent do
        ms_until_soon = max(0, ms_until_end - @ending_soon_threshold_sec * 1_000)
        Process.send_after(self(), :ending_soon_tick, ms_until_soon)
      else
        nil
      end

    %{state | settle_ref: settle_ref, ending_soon_ref: ending_soon_ref}
  end

  defp schedule_timers(state), do: cancel_timers(state)

  defp cancel_timers(state) do
    if state.settle_ref, do: Process.cancel_timer(state.settle_ref)
    if state.ending_soon_ref, do: Process.cancel_timer(state.ending_soon_ref)
    %{state | settle_ref: nil, ending_soon_ref: nil}
  end

  defp remaining_ms(ends_at_iso) when is_binary(ends_at_iso) do
    case DateTime.from_iso8601(ends_at_iso) do
      {:ok, dt, _} -> max(0, DateTime.diff(dt, DateTime.utc_now(), :millisecond))
      _ -> 0
    end
  end

  defp remaining_ms(_), do: 0

  defp remaining_seconds(ends_at_iso), do: div(remaining_ms(ends_at_iso), 1_000)

  defp build_client_snapshot(state) do
    s = state.snapshot

    %{
      "auction_id" => s.auction_id,
      "title" => s.title,
      "status" => s.status,
      "currency" => s.currency,
      "current_price_cents" => s.current_price_cents,
      "min_next_bid_cents" => s.min_next_bid_cents,
      "bid_count" => s.bid_count,
      "current_high_bidder_id" => s.current_high_bidder_id,
      "current_high_bidder_display_name" => s.current_high_bidder_display_name,
      "ends_at" => s.ends_at,
      "server_time" => DateTime.utc_now() |> DateTime.to_iso8601(),
      "anti_snipe" => %{
        "window_seconds" => s.anti_snipe.window_seconds,
        "extend_seconds" => s.anti_snipe.extend_seconds,
        "max_extensions" => s.anti_snipe.max_extensions,
        "extension_count" => s.anti_snipe.extension_count
      },
      "presence_count" => Presence.viewer_count(state.auction_id),
      "version" => s.version
    }
  end

  defp broadcast_auction(auction_id, event_name, payload) do
    RealtimeElixirWeb.Endpoint.broadcast("auction:#{auction_id}", event_name, payload)
  end

  defp broadcast_lobby(snapshot) do
    RealtimeElixirWeb.Endpoint.broadcast("lobby:auctions", "auction_updated", %{
      "auction_id" => snapshot.auction_id,
      "status" => snapshot.status,
      "current_price_cents" => snapshot.current_price_cents,
      "bid_count" => snapshot.bid_count,
      "ends_at" => snapshot.ends_at,
      "version" => snapshot.version
    })
  end

  defp fetch_field(map, atom_key) when is_map(map) do
    case Map.fetch(map, atom_key) do
      {:ok, v} -> v
      :error -> Map.get(map, Atom.to_string(atom_key))
    end
  end
end
