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
  @max_hydrate_retries 5
  @hydrate_retry_base_ms 500
  @default_settled_ttl_ms 60_000

  def child_spec({auction_id, _snapshot} = arg) when is_binary(auction_id) do
    %{
      id: {__MODULE__, auction_id},
      start: {__MODULE__, :start_link, [arg]},
      restart: :transient,
      shutdown: 5_000,
      type: :worker
    }
  end

  def child_spec(auction_id) when is_binary(auction_id) do
    %{
      id: {__MODULE__, auction_id},
      start: {__MODULE__, :start_link, [auction_id]},
      restart: :transient,
      shutdown: 5_000,
      type: :worker
    }
  end

  def start_link({auction_id, _snapshot} = arg) when is_binary(auction_id) do
    GenServer.start_link(__MODULE__, arg, name: AuctionRegistry.via_tuple(auction_id))
  end

  def start_link(auction_id) when is_binary(auction_id) do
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
  def init({auction_id, snapshot}) when is_binary(auction_id) and is_map(snapshot) do
    Logger.metadata(auction_id: auction_id)

    state =
      %{
        auction_id: auction_id,
        hydrated: true,
        snapshot: snapshot,
        hydrate_ref: nil,
        hydrate_attempts: 0,
        idle_stop_ref: nil,
        ending_soon_ref: nil,
        ending_soon_sent: false,
        settle_ref: nil,
        settle_attempts: 0
      }
      |> schedule_timers()
      |> maybe_schedule_idle_shutdown()

    {:ok, state}
  end

  def init(auction_id) when is_binary(auction_id) do
    Logger.metadata(auction_id: auction_id)

    state = %{
      auction_id: auction_id,
      hydrated: false,
      snapshot: nil,
      hydrate_ref: nil,
      hydrate_attempts: 0,
      idle_stop_ref: nil,
      ending_soon_ref: nil,
      ending_soon_sent: false,
      settle_ref: nil,
      settle_attempts: 0
    }

    {:ok, state, {:continue, :hydrate}}
  end

  @impl true
  def handle_continue(:hydrate, state) do
    case hydrate_from_core(state) do
      {:ok, new_state} -> {:noreply, new_state}
      {:retry, new_state} -> {:noreply, new_state}
      {:stop, :normal, new_state} -> {:stop, :normal, new_state}
    end
  end

  @impl true
  def handle_call(:get_snapshot, _from, %{hydrated: false} = state) do
    case hydrate_from_core(state) do
      {:ok, new_state} ->
        {:reply, {:ok, build_client_snapshot(new_state)}, new_state}

      {:retry, new_state} ->
        {:reply, {:error, :unavailable}, new_state}

      {:stop, :normal, new_state} ->
        {:stop, :normal, {:error, :not_found}, new_state}
    end
  end

  def handle_call(:get_snapshot, _from, state) do
    {:reply, {:ok, build_client_snapshot(state)}, state}
  end

  @impl true
  def handle_cast({:apply_bid_accepted, event}, %{hydrated: false} = state) do
    case hydrate_from_core(state) do
      {:ok, new_state} -> do_apply_bid_accepted(new_state, event)
      {:retry, new_state} -> {:noreply, new_state}
      {:stop, :normal, new_state} -> {:stop, :normal, new_state}
    end
  end

  def handle_cast({:apply_bid_accepted, event}, state) do
    do_apply_bid_accepted(state, event)
  end

  def handle_cast({:apply_auction_settled, _event}, %{hydrated: false} = state),
    do: {:noreply, state}

  def handle_cast({:apply_auction_settled, event}, state) do
    {:noreply, apply_settled_event(state, event)}
  end

  @impl true
  def handle_info(:retry_hydrate, %{hydrated: true} = state) do
    {:noreply, %{state | hydrate_ref: nil}}
  end

  def handle_info(:retry_hydrate, state) do
    case hydrate_from_core(%{state | hydrate_ref: nil}) do
      {:ok, new_state} -> {:noreply, new_state}
      {:retry, new_state} -> {:noreply, new_state}
      {:stop, :normal, new_state} -> {:stop, :normal, new_state}
    end
  end

  def handle_info(:idle_shutdown, state) do
    {:stop, :normal, %{state | idle_stop_ref: nil}}
  end

  def handle_info(:ending_soon_tick, %{snapshot: %{status: "ACTIVE"}} = state) do
    if state.ending_soon_sent do
      {:noreply, %{state | ending_soon_ref: nil}}
    else
      remaining = max(1, remaining_seconds(state.snapshot.ends_at))
      _ = CoreClient.notify_ending_soon(state.auction_id, remaining)
      {:noreply, %{state | ending_soon_ref: nil, ending_soon_sent: true}}
    end
  end

  def handle_info(:ending_soon_tick, state), do: {:noreply, %{state | ending_soon_ref: nil}}

  def handle_info(:settle_tick, %{snapshot: %{status: "ACTIVE"}} = state) do
    if remaining_ms(state.snapshot.ends_at) > 50 do
      {:noreply, schedule_timers(%{state | settle_ref: nil})}
    else
      {:noreply, attempt_settle(state)}
    end
  end

  def handle_info(:settle_tick, state), do: {:noreply, %{state | settle_ref: nil}}

  def handle_info(msg, state) do
    Logger.warning("AuctionServer received unexpected message",
      auction_id: state.auction_id,
      reason: inspect(msg)
    )

    {:noreply, state}
  end

  @impl true
  def terminate(:normal, _state), do: :ok
  def terminate(:shutdown, _state), do: :ok
  def terminate({:shutdown, _}, _state), do: :ok

  def terminate(reason, state) do
    Logger.error("AuctionServer terminating abnormally",
      auction_id: state.auction_id,
      reason: inspect(reason)
    )

    :ok
  end

  defp do_apply_bid_accepted(%{hydrated: false} = state, _event), do: {:noreply, state}

  defp do_apply_bid_accepted(state, event) do
    incoming_version = fetch_field(event, :version)

    if is_integer(incoming_version) and incoming_version > state.snapshot.version do
      updated_snapshot = merge_bid_into_snapshot(state.snapshot, event, incoming_version)
      broadcast_bid_events(state.auction_id, state.snapshot.ends_at, updated_snapshot, event)
      {:noreply, %{state | snapshot: updated_snapshot} |> schedule_timers()}
    else
      {:noreply, state}
    end
  end

  defp merge_bid_into_snapshot(snap, event, incoming_version) do
    amount_cents =
      fetch_field(event, :amount_cents) ||
        pick(event, :current_price_cents, snap.current_price_cents)

    %{
      snap
      | current_price_cents: amount_cents,
        min_next_bid_cents: pick(event, :min_next_bid_cents, snap.min_next_bid_cents),
        bid_count: pick(event, :bid_count, snap.bid_count),
        current_high_bidder_id: pick(event, :bidder_id, snap.current_high_bidder_id),
        current_high_bidder_display_name:
          pick(event, :bidder_display_name, snap.current_high_bidder_display_name),
        ends_at: pick(event, :ends_at, snap.ends_at),
        server_time: pick(event, :server_time, DateTime.utc_now() |> DateTime.to_iso8601()),
        version: incoming_version,
        anti_snipe: %{
          snap.anti_snipe
          | extension_count: pick(event, :extension_count, snap.anti_snipe.extension_count)
        }
    }
  end

  defp pick(event, key, default) do
    case fetch_field(event, key) do
      nil -> default
      val -> val
    end
  end

  defp broadcast_bid_events(auction_id, prev_ends_at, snap, event) do
    bid_id = fetch_field(event, :bid_id)
    extended? = fetch_field(event, :extended) == true

    broadcast_auction(auction_id, "bid_accepted", %{
      "auction_id" => auction_id,
      "bid_id" => bid_id,
      "bidder_id" => snap.current_high_bidder_id,
      "bidder_display_name" => snap.current_high_bidder_display_name,
      "amount_cents" => snap.current_price_cents,
      "min_next_bid_cents" => snap.min_next_bid_cents,
      "bid_count" => snap.bid_count,
      "ends_at" => snap.ends_at,
      "extended" => extended?,
      "extension_count" => snap.anti_snipe.extension_count,
      "version" => snap.version,
      "server_time" => snap.server_time
    })

    if extended? do
      broadcast_auction(auction_id, "auction_extended", %{
        "auction_id" => auction_id,
        "trigger_bid_id" => bid_id,
        "previous_ends_at" => prev_ends_at,
        "new_ends_at" => snap.ends_at,
        "extended_by_seconds" => snap.anti_snipe.extend_seconds,
        "extension_count" => snap.anti_snipe.extension_count,
        "max_extensions" => snap.anti_snipe.max_extensions,
        "version" => snap.version,
        "server_time" => snap.server_time
      })
    end

    broadcast_lobby(snap)
  end

  defp apply_settled_event(state, event) do
    incoming_version = fetch_field(event, :version)

    if is_integer(incoming_version) and incoming_version > state.snapshot.version do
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

      broadcast_auction(state.auction_id, "auction_settled", %{
        "auction_id" => state.auction_id,
        "status" => status,
        "winner_id" => fetch_field(event, :winner_id),
        "winner_display_name" => fetch_field(event, :winner_display_name),
        "final_price_cents" => final_price,
        "total_bids" => total_bids,
        "settled_at" => settled_at,
        "version" => incoming_version
      })

      broadcast_lobby(updated_snapshot)

      state
      |> cancel_timers()
      |> Map.put(:snapshot, updated_snapshot)
      |> maybe_schedule_idle_shutdown()
    else
      state
    end
  end

  defp attempt_settle(state) do
    idem_key = "settle:#{state.auction_id}:v#{state.snapshot.version}"

    case CoreClient.settle_auction(state.auction_id, idem_key) do
      {:ok, res} ->
        apply_settled_event(%{state | settle_ref: nil, settle_attempts: 0}, res)

      {:error, reason} ->
        schedule_settle_retry(state, reason)
    end
  end

  defp schedule_settle_retry(state, reason) do
    attempt = state.settle_attempts + 1

    if attempt <= @max_settle_retries do
      backoff_ms = trunc(:math.pow(2, attempt - 1) * 500)

      Logger.warning(
        "SettleAuction failed (attempt #{attempt}); retrying in #{backoff_ms}ms",
        auction_id: state.auction_id,
        reason: inspect(reason)
      )

      ref = Process.send_after(self(), :settle_tick, backoff_ms)
      %{state | settle_ref: ref, settle_attempts: attempt}
    else
      Logger.error("SettleAuction exhausted retries",
        auction_id: state.auction_id,
        reason: inspect(reason)
      )

      %{state | settle_ref: nil}
    end
  end

  defp hydrate_from_core(state) do
    case CoreClient.get_auction_state(state.auction_id) do
      {:ok, snapshot} ->
        Logger.debug(fn ->
          "Hydrated auction state (status=#{snapshot.status}, version=#{snapshot.version})"
        end)

        if state.hydrate_ref, do: Process.cancel_timer(state.hydrate_ref)

        new_state =
          %{state | hydrated: true, snapshot: snapshot, hydrate_ref: nil, hydrate_attempts: 0}
          |> schedule_timers()
          |> maybe_schedule_idle_shutdown()

        {:ok, new_state}

      {:error, :not_found} ->
        Logger.info("Stopping AuctionServer for non-existent auction",
          auction_id: state.auction_id
        )

        {:stop, :normal, state}

      {:error, reason} ->
        schedule_hydrate_retry(state, reason)
    end
  end

  defp schedule_hydrate_retry(state, reason) do
    attempt = state.hydrate_attempts + 1

    cond do
      state.hydrate_ref != nil ->
        {:retry, state}

      attempt > @max_hydrate_retries ->
        Logger.warning("Hydration exhausted retries; stopping AuctionServer",
          auction_id: state.auction_id,
          reason: inspect(reason)
        )

        {:stop, :normal, state}

      true ->
        backoff_ms = trunc(:math.pow(2, attempt - 1) * @hydrate_retry_base_ms)

        Logger.warning("Hydration failed; scheduling retry",
          auction_id: state.auction_id,
          reason: inspect(reason)
        )

        ref = Process.send_after(self(), :retry_hydrate, backoff_ms)
        {:retry, %{state | hydrate_ref: ref, hydrate_attempts: attempt}}
    end
  end

  defp maybe_schedule_idle_shutdown(%{snapshot: %{status: status}} = state)
       when status in ["SETTLED", "NO_BIDS", "CANCELLED"] do
    if state.idle_stop_ref, do: Process.cancel_timer(state.idle_stop_ref)

    ttl_ms =
      Application.get_env(:realtime_elixir, :settled_auction_ttl_ms, @default_settled_ttl_ms)

    ref = Process.send_after(self(), :idle_shutdown, ttl_ms)
    %{state | idle_stop_ref: ref}
  end

  defp maybe_schedule_idle_shutdown(state), do: state

  defp schedule_timers(%{snapshot: %{status: "ACTIVE"}} = state) do
    state = cancel_timers(state)
    ms_until_end = remaining_ms(state.snapshot.ends_at)
    settle_ref = Process.send_after(self(), :settle_tick, ms_until_end)

    ending_soon_ref =
      if state.ending_soon_sent do
        nil
      else
        ms_until_soon = max(0, ms_until_end - @ending_soon_threshold_sec * 1_000)
        Process.send_after(self(), :ending_soon_tick, ms_until_soon)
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
