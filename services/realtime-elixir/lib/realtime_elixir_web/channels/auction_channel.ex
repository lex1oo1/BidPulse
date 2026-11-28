defmodule RealtimeElixirWeb.AuctionChannel do
  use Phoenix.Channel
  require Logger

  alias RealtimeElixir.Auctions.{AuctionRegistry, AuctionServer, AuctionSupervisor}
  alias RealtimeElixir.CoreClient
  alias RealtimeElixir.RateLimiter
  alias RealtimeElixirWeb.Presence

  @uuid_regex ~r/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
  @idempotency_regex ~r/^[A-Za-z0-9_.:-]{16,128}$/
  @bid_rate_limit 10
  @bid_rate_window_ms 1_000
  @join_rate_limit 20
  @join_rate_window_ms 5_000

  @impl true
  def join("auction:" <> raw_auction_id, _payload, socket) do
    if Regex.match?(@uuid_regex, raw_auction_id) do
      auction_id = String.downcase(raw_auction_id)

      if RateLimiter.allow?(
           {:join, socket.assigns.user_id},
           @join_rate_limit,
           @join_rate_window_ms
         ) do
        do_join(auction_id, socket)
      else
        {:error, %{reason: "rate_limited"}}
      end
    else
      {:error, %{reason: "invalid_auction_id"}}
    end
  end

  defp do_join(auction_id, socket) do
    Logger.metadata(auction_id: auction_id, user_id: socket.assigns.user_id)

    case fetch_or_start_snapshot(auction_id) do
      {:ok, snapshot} ->
        Logger.debug(fn -> "User joined auction channel" end)
        send(self(), :after_join)
        socket = assign(socket, :auction_id, auction_id)
        {:ok, snapshot, socket}

      _ ->
        {:error, %{reason: "auction_unavailable"}}
    end
  end

  defp fetch_or_start_snapshot(auction_id) do
    case AuctionRegistry.lookup(auction_id) do
      {:ok, _pid} ->
        AuctionServer.get_snapshot(auction_id)

      :error ->
        with {:ok, snapshot} <- CoreClient.get_auction_state(auction_id),
             {:ok, _pid} <- AuctionSupervisor.ensure_started(auction_id, snapshot) do
          AuctionServer.get_snapshot(auction_id)
        end
    end
  end

  @impl true
  def handle_info(:after_join, socket) do
    auction_id = socket.assigns.auction_id

    {:ok, _} =
      Presence.track(socket, socket.assigns.user_id, %{
        display_name: socket.assigns.display_name,
        joined_at: System.system_time(:second)
      })

    push(socket, "presence_state", Presence.list(socket))

    :telemetry.execute(
      [:bidpulse, :presence, :viewers],
      %{count: Presence.viewer_count(auction_id)},
      %{auction_id: auction_id}
    )

    {:noreply, socket}
  end

  @impl true
  def handle_in("place_bid", payload, socket) do
    start_time = System.monotonic_time()
    auction_id = socket.assigns.auction_id
    user_id = socket.assigns.user_id

    with true <- RateLimiter.allow?({:bid, user_id}, @bid_rate_limit, @bid_rate_window_ms),
         {:ok, amount_cents, idempotency_key} <- validate_bid_payload(payload) do
      case CoreClient.place_bid(%{
             auction_id: auction_id,
             bidder_id: user_id,
             amount_cents: amount_cents,
             idempotency_key: idempotency_key
           }) do
        {:ok, %{accepted: true} = resp} ->
          enriched =
            resp
            |> Map.put(:bidder_id, user_id)
            |> Map.put(:bidder_display_name, socket.assigns.display_name)

          AuctionServer.apply_bid_accepted(auction_id, enriched)

          emit_push_latency(start_time)
          {:reply, {:ok, stringify_keys(enriched)}, socket}

        {:ok, %{accepted: false} = resp} ->
          rejection = %{
            "auction_id" => auction_id,
            "idempotency_key" => idempotency_key,
            "reason" => resp.rejection_reason,
            "message" => resp.message,
            "min_next_bid_cents" => resp.min_next_bid_cents,
            "current_price_cents" => resp.current_price_cents,
            "server_time" => resp.server_time
          }

          push(socket, "bid_rejected", rejection)
          emit_push_latency(start_time)
          {:reply, {:error, rejection}, socket}

        {:error, _reason} ->
          {:reply,
           {:error,
            %{"reason" => "SERVICE_UNAVAILABLE", "message" => "core service unavailable"}},
           socket}
      end
    else
      false ->
        safe_idempotency =
          if is_map(payload) and is_binary(Map.get(payload, "idempotency_key")),
            do: Map.get(payload, "idempotency_key"),
            else: ""

        rejection = %{
          "auction_id" => auction_id,
          "idempotency_key" => safe_idempotency,
          "reason" => "RATE_LIMITED",
          "message" => "too many bid requests",
          "min_next_bid_cents" => 0,
          "current_price_cents" => 0,
          "server_time" => DateTime.utc_now() |> DateTime.to_iso8601()
        }

        push(socket, "bid_rejected", rejection)
        {:reply, {:error, rejection}, socket}

      {:error, msg} ->
        {:reply, {:error, %{"reason" => "INVALID_PAYLOAD", "message" => msg}}, socket}
    end
  end

  @max_amount_cents 1_000_000_000_000

  defp validate_bid_payload(%{"amount_cents" => amount, "idempotency_key" => key})
       when is_integer(amount) and amount > 0 and amount <= @max_amount_cents and is_binary(key) do
    if Regex.match?(@idempotency_regex, key) do
      {:ok, amount, key}
    else
      {:error, "invalid idempotency_key"}
    end
  end

  defp validate_bid_payload(_), do: {:error, "amount_cents and idempotency_key are required"}

  defp emit_push_latency(start_time) do
    duration = System.monotonic_time() - start_time
    :telemetry.execute([:bidpulse, :channel, :push], %{duration: duration}, %{})
  end

  defp stringify_keys(map) do
    Map.new(map, fn {k, v} -> {to_string(k), v} end)
  end
end
