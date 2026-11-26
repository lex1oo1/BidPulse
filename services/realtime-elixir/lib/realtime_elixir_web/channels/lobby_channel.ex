defmodule RealtimeElixirWeb.LobbyChannel do
  use Phoenix.Channel

  @impl true
  def join("lobby:auctions", _payload, socket) do
    {:ok, %{status: "subscribed"}, socket}
  end
end
