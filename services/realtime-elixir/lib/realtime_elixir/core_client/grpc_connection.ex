defmodule RealtimeElixir.CoreClient.GRPCConnection do
  @moduledoc false
  use GenServer
  require Logger

  @reconnect_delay_ms 2_000

  def start_link(opts \\ []) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  @spec get_channel() :: {:ok, GRPC.Channel.t()} | {:error, :unavailable}
  def get_channel do
    case Process.whereis(__MODULE__) do
      nil -> {:error, :unavailable}
      _pid -> GenServer.call(__MODULE__, :get_channel, 3_000)
    end
  end

  @spec reconnect() :: :ok
  def reconnect do
    if Process.whereis(__MODULE__), do: GenServer.cast(__MODULE__, :reconnect)
    :ok
  end

  @impl true
  def init(_opts) do
    addr = Application.get_env(:realtime_elixir, :core_grpc_addr, "127.0.0.1:9090")
    {:ok, %{addr: addr, channel: nil}, {:continue, :connect}}
  end

  @impl true
  def handle_continue(:connect, state) do
    {:noreply, attempt_connect(state)}
  end

  @impl true
  def handle_call(:get_channel, _from, %{channel: nil} = state) do
    new_state = attempt_connect(state)

    case new_state.channel do
      nil -> {:reply, {:error, :unavailable}, new_state}
      ch -> {:reply, {:ok, ch}, new_state}
    end
  end

  def handle_call(:get_channel, _from, %{channel: ch} = state) do
    {:reply, {:ok, ch}, state}
  end

  @impl true
  def handle_cast(:reconnect, state) do
    if state.channel, do: GRPC.Stub.disconnect(state.channel)
    {:noreply, attempt_connect(%{state | channel: nil})}
  end

  @impl true
  def handle_info(:retry_connect, %{channel: nil} = state) do
    {:noreply, attempt_connect(state)}
  end

  def handle_info(:retry_connect, state), do: {:noreply, state}

  def handle_info(msg, state) do
    Logger.warning("GRPCConnection received unexpected message", reason: inspect(msg))
    {:noreply, state}
  end

  @impl true
  def terminate(:normal, _state), do: :ok
  def terminate(:shutdown, _state), do: :ok
  def terminate({:shutdown, _}, _state), do: :ok

  def terminate(reason, _state) do
    Logger.error("GRPCConnection terminating abnormally", reason: inspect(reason))
    :ok
  end

  defp attempt_connect(state) do
    connect_opts = build_connect_opts()

    case GRPC.Stub.connect(state.addr, connect_opts) do
      {:ok, channel} ->
        Logger.info("Connected gRPC channel to core-go at #{state.addr}")
        %{state | channel: channel}

      {:error, reason} ->
        Logger.warning("Failed to connect gRPC channel to #{state.addr}",
          reason: inspect(reason)
        )

        Process.send_after(self(), :retry_connect, @reconnect_delay_ms)
        %{state | channel: nil}
    end
  end

  defp build_connect_opts do
    base = [adapter: GRPC.Client.Adapters.Mint]

    if Application.get_env(:realtime_elixir, :core_grpc_tls, false) do
      ca_file = Application.get_env(:realtime_elixir, :core_grpc_ca_file) || CAStore.file_path()
      cert_file = Application.get_env(:realtime_elixir, :core_grpc_cert_file)
      key_file = Application.get_env(:realtime_elixir, :core_grpc_key_file)

      ssl_opts =
        [verify: :verify_peer, cacertfile: String.to_charlist(ca_file)]
        |> maybe_put_ssl_opt(:certfile, cert_file)
        |> maybe_put_ssl_opt(:keyfile, key_file)

      Keyword.put(base, :cred, GRPC.Credential.new(ssl: ssl_opts))
    else
      base
    end
  end

  defp maybe_put_ssl_opt(opts, _key, nil), do: opts
  defp maybe_put_ssl_opt(opts, _key, ""), do: opts
  defp maybe_put_ssl_opt(opts, key, path), do: Keyword.put(opts, key, String.to_charlist(path))
end
