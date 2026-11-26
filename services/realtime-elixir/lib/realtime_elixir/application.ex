defmodule RealtimeElixir.Application do
  @moduledoc false
  use Application

  @impl true
  def start(_type, _args) do
    children =
      [
        RealtimeElixir.Observability.Telemetry,
        {Phoenix.PubSub, name: RealtimeElixir.PubSub},
        RealtimeElixirWeb.Presence,
        RealtimeElixir.RateLimiter
      ] ++
        optional_child(:start_grpc_client, RealtimeElixir.CoreClient.GRPCConnection) ++
        [
          RealtimeElixir.Auctions.AuctionRegistry,
          RealtimeElixir.Auctions.AuctionSupervisor
        ] ++
        optional_child(:start_redis_subscriber, RealtimeElixir.PubSub.RedisSubscriber) ++
        [
          RealtimeElixirWeb.Endpoint
        ] ++
        optional_child(:start_boot_loader, RealtimeElixir.Auctions.BootLoader)

    opts = [strategy: :one_for_one, name: RealtimeElixir.Supervisor]
    Supervisor.start_link(children, opts)
  end

  @impl true
  def config_change(changed, _new, removed) do
    RealtimeElixirWeb.Endpoint.config_change(changed, removed)
    :ok
  end

  defp optional_child(config_key, child_spec) do
    if Application.get_env(:realtime_elixir, config_key, true) do
      [child_spec]
    else
      []
    end
  end
end
