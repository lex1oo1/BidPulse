defmodule RealtimeElixirWeb.Presence do
  @moduledoc false
  use Phoenix.Presence,
    otp_app: :realtime_elixir,
    pubsub_server: RealtimeElixir.PubSub

  @spec viewer_count(String.t()) :: non_neg_integer()
  def viewer_count(auction_id) do
    "auction:#{auction_id}"
    |> list()
    |> map_size()
  end
end
