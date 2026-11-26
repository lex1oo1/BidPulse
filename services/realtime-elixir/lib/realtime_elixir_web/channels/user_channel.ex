defmodule RealtimeElixirWeb.UserChannel do
  @moduledoc """
  Authenticated per-user channel delivering real-time OUTBID, AUCTION_WON,
  AUCTION_LOST, and AUCTION_ENDING_SOON notifications across all active sessions.
  """
  use Phoenix.Channel

  @impl true
  def join("user:" <> requested_user_id, _payload, socket) do
    if socket.assigns.user_id == requested_user_id do
      {:ok, %{user_id: requested_user_id}, socket}
    else
      {:error, %{reason: "forbidden"}}
    end
  end
end
