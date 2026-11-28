defmodule RealtimeElixirWeb.ChannelsTest do
  use RealtimeElixirWeb.ChannelCase, async: false

  import Plug.Test

  alias RealtimeElixir.Auctions.{AuctionRegistry, AuctionSupervisor}
  alias RealtimeElixir.FakeCoreClient

  alias RealtimeElixirWeb.{
    AuctionChannel,
    AuthWebSocketPlug,
    LobbyChannel,
    UserChannel,
    UserSocket
  }

  defp seed_active_auction(auction_id) do
    now = DateTime.utc_now()

    FakeCoreClient.put_auction(%{
      auction_id: auction_id,
      seller_id: "00000000-0000-4000-8000-000000000001",
      title: "Channel Test Auction",
      currency: "USD",
      status: "ACTIVE",
      starting_price_cents: 1_000,
      min_increment_cents: 100,
      current_price_cents: 1_000,
      min_next_bid_cents: 1_100,
      bid_count: 0,
      current_high_bidder_id: nil,
      current_high_bidder_display_name: nil,
      starts_at: DateTime.add(now, -60, :second) |> DateTime.to_iso8601(),
      original_ends_at: DateTime.add(now, 8, :second) |> DateTime.to_iso8601(),
      ends_at: DateTime.add(now, 8, :second) |> DateTime.to_iso8601(),
      anti_snipe: %{window_seconds: 10, extend_seconds: 15, max_extensions: 5, extension_count: 0},
      version: 1,
      server_time: DateTime.to_iso8601(now)
    })
  end

  defp connect_with_ticket(ticket) do
    connect(UserSocket, %{}, connect_info: %{x_headers: [{"x-bidpulse-ws-ticket", ticket}]})
  end

  test "UserSocket enforces single-use ws_ticket via connect_info and rejects query strings" do
    assert :error = connect(UserSocket, %{})
    assert :error = connect_with_ticket("invalid-ticket")

    FakeCoreClient.put_ticket("single-use-ticket-1", %{
      user_id: "user-1",
      role: "bidder",
      display_name: "Alice"
    })

    # Query-string tickets must be rejected even if the ticket would otherwise be valid
    assert :error = connect(UserSocket, %{"ws_ticket" => "single-use-ticket-1"})

    assert {:ok, socket} = connect_with_ticket("single-use-ticket-1")
    assert socket.assigns.user_id == "user-1"
    assert UserSocket.id(socket) == "users_socket:user-1"

    # Replaying the exact same ticket MUST be rejected
    assert :error = connect_with_ticket("single-use-ticket-1")
  end

  test "AuthWebSocketPlug extracts subprotocol ticket, prevents spoofing, and blocks query tickets" do
    query_conn = conn(:get, "/socket/websocket?vsn=2.0.0&ws_ticket=leak")
    assert {:error, :query_ticket_forbidden, _} = AuthWebSocketPlug.prepare_ws_conn(query_conn)

    ws_conn =
      conn(:get, "/socket/websocket?vsn=2.0.0")
      |> Plug.Conn.put_req_header("x-bidpulse-ws-ticket", "spoofed-header")
      |> Plug.Conn.put_req_header(
        "sec-websocket-protocol",
        "bidpulse.v1, bidpulse-ticket.secret123"
      )

    assert {:ok, prepared} = AuthWebSocketPlug.prepare_ws_conn(ws_conn)
    assert {"x-bidpulse-ws-ticket", "secret123"} in prepared.req_headers
    refute {"x-bidpulse-ws-ticket", "spoofed-header"} in prepared.req_headers
    assert {"sec-websocket-protocol", "bidpulse.v1"} in prepared.req_headers
  end

  test "AuctionChannel tracks Presence, broadcasts bids, rejects low bids, and rate limits" do
    auction_id = "77777777-7777-4777-8777-777777777777"
    seed_active_auction(auction_id)
    on_exit(fn -> AuctionSupervisor.stop_auction(auction_id) end)

    FakeCoreClient.put_ticket("t-alice", %{
      user_id: "alice-1",
      role: "bidder",
      display_name: "Alice"
    })

    FakeCoreClient.put_ticket("t-bob", %{user_id: "bob-1", role: "bidder", display_name: "Bob"})

    {:ok, s_alice} = connect_with_ticket("t-alice")
    {:ok, s_bob} = connect_with_ticket("t-bob")

    {:ok, snap, ch_alice} = subscribe_and_join(s_alice, AuctionChannel, "auction:#{auction_id}")
    assert snap["title"] == "Channel Test Auction"
    assert_push("presence_state", %{"alice-1" => _})

    {:ok, _snap_bob, ch_bob} = subscribe_and_join(s_bob, AuctionChannel, "auction:#{auction_id}")
    assert_push("presence_state", %{"alice-1" => _, "bob-1" => _})

    # Low bid rejected
    ref_low =
      push(ch_alice, "place_bid", %{
        "amount_cents" => 500,
        "idempotency_key" => "low-bid-key-000001"
      })

    assert_reply(ref_low, :error, %{"reason" => "BID_TOO_LOW"})
    assert_push("bid_rejected", %{"reason" => "BID_TOO_LOW"})

    # Valid bid accepted and broadcast to both Alice and Bob
    ref_ok =
      push(ch_alice, "place_bid", %{
        "amount_cents" => 1_200,
        "idempotency_key" => "valid-bid-key-0001"
      })

    assert_reply(ref_ok, :ok, %{"accepted" => true, "version" => 2})

    assert_broadcast("bid_accepted", %{
      "auction_id" => ^auction_id,
      "bidder_id" => "alice-1",
      "bidder_display_name" => "Alice",
      "amount_cents" => 1_200,
      "extended" => true,
      "version" => 2
    })

    assert_broadcast("auction_extended", %{"extended_by_seconds" => 15, "version" => 2})

    # Rate limiter triggers after 10 pushes in 1s for Bob
    for idx <- 1..10 do
      r =
        push(ch_bob, "place_bid", %{
          "amount_cents" => 1_300 + idx * 100,
          "idempotency_key" => "bob-burst-key-0000#{idx}"
        })

      assert_reply(r, :ok, _)
    end

    ref_limited =
      push(ch_bob, "place_bid", %{
        "amount_cents" => 5_000,
        "idempotency_key" => "bob-rate-limit-key-11"
      })

    assert_reply(ref_limited, :error, %{"reason" => "RATE_LIMITED"})
  end

  test "AuctionChannel does not spawn AuctionServer for non-existent UUIDs and normalizes UUID casing" do
    missing_id = "99999999-9999-4999-8999-999999999999"
    existing_id = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
    seed_active_auction(existing_id)
    on_exit(fn -> AuctionSupervisor.stop_auction(existing_id) end)

    FakeCoreClient.put_ticket("t-case", %{
      user_id: "case-user",
      role: "bidder",
      display_name: "CaseUser"
    })

    {:ok, socket} = connect_with_ticket("t-case")

    assert {:error, %{reason: "auction_unavailable"}} =
             subscribe_and_join(socket, AuctionChannel, "auction:#{missing_id}")

    assert :error = AuctionRegistry.lookup(missing_id)

    assert {:ok, _snap, _ch} =
             subscribe_and_join(socket, AuctionChannel, "auction:#{String.upcase(existing_id)}")

    assert {:ok, _pid} = AuctionRegistry.lookup(existing_id)
  end

  test "UserChannel enforces ownership and delivers notifications across user sessions" do
    FakeCoreClient.put_ticket("t-u1a", %{user_id: "user-A", role: "bidder", display_name: "UserA"})

    FakeCoreClient.put_ticket("t-u1b", %{user_id: "user-A", role: "bidder", display_name: "UserA"})

    {:ok, s1} = connect_with_ticket("t-u1a")
    {:ok, s2} = connect_with_ticket("t-u1b")

    assert {:error, %{reason: "forbidden"}} = subscribe_and_join(s1, UserChannel, "user:user-B")
    assert {:ok, _, _ch1} = subscribe_and_join(s1, UserChannel, "user:user-A")
    assert {:ok, _, _ch2} = subscribe_and_join(s2, UserChannel, "user:user-A")

    assert {:ok, _, _lobby} = subscribe_and_join(s1, LobbyChannel, "lobby:auctions")

    RealtimeElixirWeb.Endpoint.broadcast("user:user-A", "user_notification", %{
      "type" => "OUTBID",
      "unread_count" => 1
    })

    assert_push("user_notification", %{"type" => "OUTBID", "unread_count" => 1})
    assert_push("user_notification", %{"type" => "OUTBID", "unread_count" => 1})
  end

  test "AuctionChannel rejects oversized bid amounts above MaxAmountCents" do
    auction_id = "66666666-6666-4666-8666-666666666666"
    seed_active_auction(auction_id)
    on_exit(fn -> AuctionSupervisor.stop_auction(auction_id) end)

    FakeCoreClient.put_ticket("t-max", %{user_id: "max-user", role: "bidder", display_name: "Max"})

    {:ok, s_max} = connect_with_ticket("t-max")
    {:ok, _snap, ch} = subscribe_and_join(s_max, AuctionChannel, "auction:#{auction_id}")

    ref =
      push(ch, "place_bid", %{
        "amount_cents" => 1_000_000_000_001,
        "idempotency_key" => "oversized-bid-key-0001"
      })

    assert_reply(ref, :error, %{"reason" => "INVALID_PAYLOAD"})
  end
end
