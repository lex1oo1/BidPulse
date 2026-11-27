defmodule RealtimeElixirWeb.UserChannel do
  @moduledoc """
  Authenticated per-user channel delivering real-time OUTBID, AUCTION_WON,
  AUCTION_LOST, and AUCTION_ENDING_SOON notifications across all active sessions.
  """
  use Phoenix.Channel
  require Logger

  @impl true
  def join("user:" <> requested_user_id, _payload, socket) do
    if socket.assigns.user_id == requested_user_id do
      Logger.metadata(user_id: requested_user_id)
      Logger.debug(fn -> "User joined notification channel" end)
      {:ok, %{user_id: requested_user_id}, socket}
    else
      Logger.warning("Rejected unauthorized user channel join", user_id: socket.assigns.user_id)
      {:error, %{reason: "forbidden"}}
    end
  end
end
