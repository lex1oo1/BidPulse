defmodule RealtimeElixirWeb.ChannelCase do
  @moduledoc false
  use ExUnit.CaseTemplate

  using do
    quote do
      import Phoenix.ChannelTest
      @endpoint RealtimeElixirWeb.Endpoint
    end
  end

  setup do
    RealtimeElixir.FakeCoreClient.reset!()
    RealtimeElixir.RateLimiter.reset!()
    :ok
  end
end
