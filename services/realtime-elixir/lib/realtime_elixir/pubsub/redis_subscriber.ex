defmodule RealtimeElixir.PubSub.RedisSubscriber do
  @moduledoc """
  Bridges Redis PubSub notifications and auction events into Phoenix.PubSub
  and per-auction AuctionServer GenServers.
  """
  use GenServer
  require Logger

  alias RealtimeElixir.Auctions.{AuctionServer, AuctionSupervisor}

  def start_link(opts \\ []) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @spec ready?() :: boolean()
  def ready? do
    case Process.whereis(__MODULE__) do
      nil -> false
      pid -> GenServer.call(pid, :ready?, 1_000)
    end
  catch
    :exit, _ -> false
  end

  @spec route_message(String.t(), binary()) :: :ok | {:error, term()}
  def route_message(channel, raw_payload) when is_binary(channel) and is_binary(raw_payload) do
    with {:ok, envelope} <- Jason.decode(raw_payload),
         true <- is_map(envelope) do
      dispatch_envelope(channel, envelope)
    else
      _ ->
        Logger.warning("Ignoring malformed PubSub message", channel: channel)
        {:error, :invalid_payload}
    end
  end

  defp dispatch_envelope("bidpulse:auction:" <> auction_id, envelope) do
    event_type = Map.get(envelope, "event_type")
    payload = Map.get(envelope, "payload", %{})

    case event_type do
      "bid_accepted" ->
        _ = AuctionSupervisor.ensure_started(auction_id)
        AuctionServer.apply_bid_accepted(auction_id, payload)
        :ok

      "auction_settled" ->
        _ = AuctionSupervisor.ensure_started(auction_id)
        AuctionServer.apply_auction_settled(auction_id, payload)
        :ok

      _ ->
        :ok
    end
  end

  defp dispatch_envelope("bidpulse:lobby", envelope) do
    payload = Map.get(envelope, "payload", %{})
    RealtimeElixirWeb.Endpoint.broadcast("lobby:auctions", "auction_updated", payload)
  end

  defp dispatch_envelope("bidpulse:user:" <> user_id, envelope) do
    payload = Map.get(envelope, "payload", %{})
    RealtimeElixirWeb.Endpoint.broadcast("user:#{user_id}", "user_notification", payload)
  end

  defp dispatch_envelope(_channel, _envelope), do: :ok

  @impl true
  def init(_opts) do
    host = Application.get_env(:realtime_elixir, :redis_host, "127.0.0.1")
    port = Application.get_env(:realtime_elixir, :redis_port, 6379)
    password = Application.get_env(:realtime_elixir, :redis_password)

    ssl_enabled = Application.get_env(:realtime_elixir, :redis_ssl, false)

    conn_opts =
      [host: host, port: port, sync_connect: false]
      |> maybe_put_password(password)
      |> maybe_put_ssl(ssl_enabled)

    case Redix.PubSub.start_link(conn_opts) do
      {:ok, pubsub} ->
        {:ok, _ref1} =
          Redix.PubSub.psubscribe(pubsub, ["bidpulse:auction:*", "bidpulse:user:*"], self())

        {:ok, _ref2} = Redix.PubSub.subscribe(pubsub, "bidpulse:lobby", self())
        {:ok, %{pubsub: pubsub, connected: false}}

      {:error, reason} ->
        {:stop, reason}
    end
  end

  @impl true
  def handle_call(:ready?, _from, state) do
    {:reply, state.connected, state}
  end

  @impl true
  def handle_info({:redix_pubsub, _pubsub, _ref, :subscribed, _meta}, state) do
    {:noreply, %{state | connected: true}}
  end

  def handle_info({:redix_pubsub, _pubsub, _ref, :psubscribed, _meta}, state) do
    {:noreply, %{state | connected: true}}
  end

  def handle_info({:redix_pubsub, _pubsub, _ref, :disconnected, %{error: reason}}, state) do
    Logger.warning("Redis PubSub disconnected", reason: inspect(reason))
    {:noreply, %{state | connected: false}}
  end

  def handle_info(
        {:redix_pubsub, _pubsub, _ref, :message, %{channel: channel, payload: payload}},
        state
      ) do
    _ = route_message(channel, payload)
    {:noreply, state}
  end

  def handle_info(
        {:redix_pubsub, _pubsub, _ref, :pmessage, %{channel: channel, payload: payload}},
        state
      ) do
    _ = route_message(channel, payload)
    {:noreply, state}
  end

  def handle_info(msg, state) do
    Logger.warning("RedisSubscriber received unexpected message", reason: inspect(msg))
    {:noreply, state}
  end

  @impl true
  def terminate(:normal, _state), do: :ok
  def terminate(:shutdown, _state), do: :ok
  def terminate({:shutdown, _}, _state), do: :ok

  def terminate(reason, _state) do
    Logger.error("RedisSubscriber terminating abnormally", reason: inspect(reason))
    :ok
  end

  defp maybe_put_password(opts, nil), do: opts
  defp maybe_put_password(opts, ""), do: opts
  defp maybe_put_password(opts, pw), do: Keyword.put(opts, :password, pw)

  defp maybe_put_ssl(opts, false), do: opts

  defp maybe_put_ssl(opts, true) do
    ca_file = Application.get_env(:realtime_elixir, :redis_ca_file) || CAStore.file_path()

    opts
    |> Keyword.put(:ssl, true)
    |> Keyword.put(:socket_opts, verify: :verify_peer, cacertfile: String.to_charlist(ca_file))
  end
end
