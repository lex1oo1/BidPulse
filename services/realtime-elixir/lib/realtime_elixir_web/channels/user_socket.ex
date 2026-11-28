defmodule RealtimeElixirWeb.UserSocket do
  use Phoenix.Socket
  require Logger

  alias RealtimeElixir.CoreClient

  channel("auction:*", RealtimeElixirWeb.AuctionChannel)
  channel("lobby:auctions", RealtimeElixirWeb.LobbyChannel)
  channel("user:*", RealtimeElixirWeb.UserChannel)

  @max_ticket_bytes 256

  @impl true
  def connect(%{"ws_ticket" => _}, _socket, _connect_info) do
    Logger.warning("Rejected WebSocket connection passing ws_ticket in URL query string")
    :error
  end

  def connect(_params, socket, connect_info) do
    with ticket
         when is_binary(ticket) and byte_size(ticket) > 0 and
                byte_size(ticket) <= @max_ticket_bytes <-
           extract_ticket(connect_info),
         {:ok, %{valid: true, user_id: user_id, role: role, display_name: display_name}}
         when is_binary(user_id) and user_id != "" <- CoreClient.verify_session(ticket) do
      Logger.metadata(user_id: user_id)
      Logger.debug(fn -> "Authenticated WebSocket connection" end)
      :telemetry.execute([:bidpulse, :ws, :connections], %{delta: 1}, %{user_id: user_id})

      socket =
        socket
        |> assign(:user_id, user_id)
        |> assign(:role, role || "bidder")
        |> assign(:display_name, display_name || "Bidder")

      {:ok, socket}
    else
      _ ->
        Logger.warning("Rejected WebSocket connection with invalid or missing ws_ticket")
        :error
    end
  end

  @impl true
  def id(socket), do: "users_socket:#{socket.assigns.user_id}"

  defp extract_ticket(%{x_headers: headers}) when is_list(headers) do
    Enum.find_value(headers, fn
      {"x-bidpulse-ws-ticket", val} -> val
      _ -> nil
    end)
  end

  defp extract_ticket(_), do: nil
end
