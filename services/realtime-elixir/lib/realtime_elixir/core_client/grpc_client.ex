defmodule RealtimeElixir.CoreClient.GRPCClient do
  @moduledoc false
  @behaviour RealtimeElixir.CoreClient

  alias Bidpulse.V1.{
    AuctionService.Stub,
    GetAuctionStateRequest,
    ListActiveAuctionsRequest,
    NotifyEndingSoonRequest,
    PlaceBidRequest,
    RequestContext,
    SettleAuctionRequest,
    VerifySessionRequest
  }

  alias RealtimeElixir.CoreClient.GRPCConnection

  @default_timeout_ms 3_000

  @impl true
  def get_auction_state(auction_id, opts \\ []) do
    req = %GetAuctionStateRequest{
      auction_id: auction_id,
      context: build_context(opts)
    }

    with_channel(fn channel ->
      case Stub.get_auction_state(channel, req, rpc_opts()) do
        {:ok, resp} -> {:ok, snapshot_to_map(resp.auction)}
        {:error, reason} -> {:error, map_grpc_error(reason)}
      end
    end)
  end

  @impl true
  def list_active_auctions(page_size \\ 100, opts \\ []) do
    req = %ListActiveAuctionsRequest{
      page_size: page_size,
      page_token: Keyword.get(opts, :page_token, ""),
      context: build_context(opts)
    }

    with_channel(fn channel ->
      case Stub.list_active_auctions(channel, req, rpc_opts()) do
        {:ok, resp} -> {:ok, Enum.map(resp.auctions, &snapshot_to_map/1)}
        {:error, reason} -> {:error, map_grpc_error(reason)}
      end
    end)
  end

  @impl true
  def place_bid(params, opts \\ []) do
    req = %PlaceBidRequest{
      auction_id: Map.fetch!(params, :auction_id),
      bidder_id: Map.fetch!(params, :bidder_id),
      amount_cents: Map.fetch!(params, :amount_cents),
      idempotency_key: Map.fetch!(params, :idempotency_key),
      context: build_context(opts)
    }

    with_channel(fn channel ->
      case Stub.place_bid(channel, req, rpc_opts()) do
        {:ok, resp} ->
          {:ok,
           %{
             accepted: resp.accepted,
             rejection_reason: format_rejection_reason(resp.rejection_reason),
             message: resp.message,
             bid_id: empty_to_nil(resp.bid_id),
             auction_id: resp.auction_id,
             amount_cents: resp.amount_cents,
             current_price_cents: resp.current_price_cents,
             min_next_bid_cents: resp.min_next_bid_cents,
             bid_count: resp.bid_count,
             ends_at: ts_to_iso8601(resp.ends_at),
             extended: resp.extended,
             extension_count: resp.extension_count,
             previous_high_bidder_id: empty_to_nil(resp.previous_high_bidder_id),
             released_escrow_cents: resp.released_escrow_cents,
             version: resp.version,
             server_time: ts_to_iso8601(resp.server_time)
           }}

        {:error, reason} ->
          {:error, map_grpc_error(reason)}
      end
    end)
  end

  @impl true
  def settle_auction(auction_id, idempotency_key, opts \\ []) do
    req = %SettleAuctionRequest{
      auction_id: auction_id,
      idempotency_key: idempotency_key,
      context: build_context(opts)
    }

    with_channel(fn channel ->
      case Stub.settle_auction(channel, req, rpc_opts()) do
        {:ok, resp} ->
          {:ok,
           %{
             auction_id: resp.auction_id,
             status: format_status(resp.status),
             winner_id: empty_to_nil(resp.winner_id),
             winner_display_name: empty_to_nil(resp.winner_display_name),
             final_price_cents: resp.final_price_cents,
             total_bids: resp.total_bids,
             active_bidder_count: resp.active_bidder_count,
             settled_at: ts_to_iso8601(resp.settled_at),
             version: resp.version
           }}

        {:error, reason} ->
          {:error, map_grpc_error(reason)}
      end
    end)
  end

  @impl true
  def notify_ending_soon(auction_id, seconds_remaining, opts \\ []) do
    req = %NotifyEndingSoonRequest{
      auction_id: auction_id,
      seconds_remaining: seconds_remaining,
      context: build_context(opts)
    }

    with_channel(fn channel ->
      case Stub.notify_ending_soon(channel, req, rpc_opts()) do
        {:ok, resp} ->
          {:ok,
           %{
             auction_id: resp.auction_id,
             already_notified: resp.already_notified,
             notified_count: resp.notified_count
           }}

        {:error, reason} ->
          {:error, map_grpc_error(reason)}
      end
    end)
  end

  @impl true
  def verify_session(ws_ticket, opts \\ []) do
    req = %VerifySessionRequest{
      ws_ticket: ws_ticket,
      context: build_context(opts)
    }

    with_channel(fn channel ->
      case Stub.verify_session(channel, req, rpc_opts()) do
        {:ok, resp} ->
          {:ok,
           %{
             valid: resp.valid,
             user_id: empty_to_nil(resp.user_id),
             role: empty_to_nil(resp.role),
             display_name: empty_to_nil(resp.display_name),
             expires_at: ts_to_iso8601(resp.expires_at)
           }}

        {:error, reason} ->
          {:error, map_grpc_error(reason)}
      end
    end)
  end

  @impl true
  def health_check do
    case list_active_auctions(1) do
      {:ok, _} -> :ok
      {:error, reason} -> {:error, reason}
    end
  end

  defp with_channel(fun) do
    case GRPCConnection.get_channel() do
      {:ok, channel} ->
        case fun.(channel) do
          {:error, :unavailable} = err ->
            GRPCConnection.reconnect()
            err

          other ->
            other
        end

      {:error, _} = err ->
        err
    end
  end

  defp rpc_opts do
    base = [timeout: @default_timeout_ms]

    case Application.get_env(:realtime_elixir, :core_grpc_auth_token) do
      token when is_binary(token) and token != "" ->
        Keyword.put(base, :metadata, %{"authorization" => "Bearer #{token}"})

      _ ->
        base
    end
  end

  defp build_context(opts) do
    %RequestContext{
      trace_id: Keyword.get(opts, :trace_id, ""),
      request_id: Keyword.get(opts, :request_id, "")
    }
  end

  defp snapshot_to_map(nil), do: %{}

  defp snapshot_to_map(a) do
    anti = a.anti_snipe || %Bidpulse.V1.AntiSnipeConfig{}

    %{
      auction_id: a.auction_id,
      seller_id: a.seller_id,
      title: a.title,
      currency: a.currency,
      status: format_status(a.status),
      starting_price_cents: a.starting_price_cents,
      min_increment_cents: a.min_increment_cents,
      current_price_cents: a.current_price_cents,
      min_next_bid_cents: a.min_next_bid_cents,
      bid_count: a.bid_count,
      current_high_bidder_id: empty_to_nil(a.current_high_bidder_id),
      current_high_bidder_display_name: empty_to_nil(a.current_high_bidder_display_name),
      starts_at: ts_to_iso8601(a.starts_at),
      original_ends_at: ts_to_iso8601(a.original_ends_at),
      ends_at: ts_to_iso8601(a.ends_at),
      anti_snipe: %{
        window_seconds: anti.window_seconds,
        extend_seconds: anti.extend_seconds,
        max_extensions: anti.max_extensions,
        extension_count: anti.extension_count
      },
      version: a.version,
      server_time: ts_to_iso8601(a.server_time)
    }
  end

  defp format_status(status) when is_atom(status) do
    status |> Atom.to_string() |> String.replace_prefix("AUCTION_STATUS_", "")
  end

  defp format_status(_), do: "UNSPECIFIED"

  defp format_rejection_reason(reason) when is_atom(reason) do
    reason |> Atom.to_string() |> String.replace_prefix("BID_REJECTION_REASON_", "")
  end

  defp format_rejection_reason(_), do: "UNSPECIFIED"

  defp ts_to_iso8601(nil), do: nil

  defp ts_to_iso8601(%Google.Protobuf.Timestamp{seconds: s, nanos: n}) do
    DateTime.from_unix!(s * 1_000_000_000 + n, :nanosecond)
    |> DateTime.to_iso8601()
  end

  defp empty_to_nil(""), do: nil
  defp empty_to_nil(v), do: v

  defp map_grpc_error(%GRPC.RPCError{status: status, message: msg}) do
    cond do
      status == GRPC.Status.not_found() -> :not_found
      status == GRPC.Status.unavailable() -> :unavailable
      status == GRPC.Status.deadline_exceeded() -> :timeout
      true -> {:grpc_error, status, msg}
    end
  end

  defp map_grpc_error(other), do: other
end
