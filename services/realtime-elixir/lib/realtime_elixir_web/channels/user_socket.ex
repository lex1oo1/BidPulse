defmodule RealtimeElixirWeb.UserSocket do
  use Phoenix.Socket
  require Logger

  alias RealtimeElixir.CoreClient

  channel("auction:*", RealtimeElixirWeb.AuctionChannel)
  channel("lobby:auctions", RealtimeElixirWeb.LobbyChannel)
  channel("user:*", RealtimeElixirWeb.UserChannel)

  @impl true
  def connect(%{"ws_ticket" => ticket}, socket, _connect_info)
      when is_binary(ticket) and byte_size(ticket) > 0 do
    case CoreClient.verify_session(ticket) do
      {:ok, %{valid: true, user_id: user_id, role: role, display_name: display_name}}
      when is_binary(user_id) and user_id != "" ->
        Logger.metadata(user_id: user_id)
        Logger.debug(fn -> "Authenticated WebSocket connection" end)
        :telemetry.execute([:bidpulse, :ws, :connections], %{delta: 1}, %{user_id: user_id})

        socket =
          socket
          |> assign(:user_id, user_id)
          |> assign(:role, role || "bidder")
          |> assign(:display_name, display_name || "Bidder")

        {:ok, socket}

      _ ->
        Logger.warning("Rejected WebSocket connection with invalid or expired ws_ticket")
        :error
    end
  end

  def connect(_params, _socket, _connect_info), do: :error

  @impl true
  def id(socket), do: "users_socket:#{socket.assigns.user_id}"
end
