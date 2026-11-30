defmodule RealtimeElixir.RedisSubscriberTest do
  use RealtimeElixirWeb.ChannelCase, async: false

  alias RealtimeElixir.Auctions.{AuctionRegistry, AuctionServer, AuctionSupervisor}
  alias RealtimeElixir.FakeCoreClient
  alias RealtimeElixir.PubSub.RedisSubscriber

  test "routes auction, lobby, and user envelopes and ignores malformed payloads" do
    auction_id = "88888888-8888-4888-8888-888888888888"
    now = DateTime.utc_now()

    FakeCoreClient.put_auction(%{
      auction_id: auction_id,
      seller_id: "00000000-0000-4000-8000-000000000001",
      title: "PubSub Routing Auction",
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
      original_ends_at: DateTime.add(now, 60, :second) |> DateTime.to_iso8601(),
      ends_at: DateTime.add(now, 60, :second) |> DateTime.to_iso8601(),
      anti_snipe: %{window_seconds: 10, extend_seconds: 15, max_extensions: 5, extension_count: 0},
      version: 1,
      server_time: DateTime.to_iso8601(now)
    })

    on_exit(fn -> AuctionSupervisor.stop_auction(auction_id) end)

    Phoenix.PubSub.subscribe(RealtimeElixir.PubSub, "auction:#{auction_id}")
    Phoenix.PubSub.subscribe(RealtimeElixir.PubSub, "lobby:auctions")
    Phoenix.PubSub.subscribe(RealtimeElixir.PubSub, "user:user-42")

    bid_msg =
      Jason.encode!(%{
        "schema_version" => "1.0.0",
        "event_id" => "evt-1",
        "event_type" => "bid_accepted",
        "payload" => %{
          "auction_id" => auction_id,
          "bid_id" => "bid-2",
          "bidder_id" => "user-99",
          "bidder_display_name" => "Bob",
          "amount_cents" => 1_500,
          "min_next_bid_cents" => 1_600,
          "bid_count" => 1,
          "ends_at" => DateTime.add(now, 60, :second) |> DateTime.to_iso8601(),
          "extended" => false,
          "extension_count" => 0,
          "version" => 2
        }
      })

    assert :ok = RedisSubscriber.route_message("bidpulse:auction:#{auction_id}", bid_msg)

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "auction:" <> ^auction_id,
      event: "bid_accepted",
      payload: %{"amount_cents" => 1_500, "version" => 2}
    }

    {:ok, snap} = AuctionServer.get_snapshot(auction_id)
    assert snap["current_price_cents"] == 1_500

    notif_msg =
      Jason.encode!(%{
        "schema_version" => "1.0.0",
        "event_type" => "user_notification",
        "payload" => %{"type" => "OUTBID", "unread_count" => 2}
      })

    assert :ok = RedisSubscriber.route_message("bidpulse:user:user-42", notif_msg)

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "user:user-42",
      event: "user_notification",
      payload: %{"type" => "OUTBID", "unread_count" => 2}
    }

    lobby_msg =
      Jason.encode!(%{
        "schema_version" => "1.0.0",
        "event_type" => "auction_status_changed",
        "payload" => %{"auction_id" => auction_id, "status" => "ACTIVE"}
      })

    assert :ok = RedisSubscriber.route_message("bidpulse:lobby", lobby_msg)

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "lobby:auctions",
      event: "auction_updated",
      payload: %{"auction_id" => ^auction_id}
    }

    assert {:error, :invalid_payload} =
             RedisSubscriber.route_message("bidpulse:lobby", "{broken-json")

    assert {:error, :invalid_payload} =
             RedisSubscriber.route_message(
               "bidpulse:auction:not-a-uuid",
               Jason.encode!(%{"event_type" => "bid_accepted", "payload" => %{"version" => 2}})
             )

    assert {:error, :invalid_payload} =
             RedisSubscriber.route_message(
               "bidpulse:lobby",
               Jason.encode!(%{
                 "event_type" => "auction_status_changed",
                 "payload" => "bad-scalar"
               })
             )

    Phoenix.PubSub.subscribe(RealtimeElixir.PubSub, "users_socket:user-42")

    revoke_msg = Jason.encode!(%{"event_type" => "session_revoked", "payload" => %{}})
    assert :ok = RedisSubscriber.route_message("bidpulse:user:user-42", revoke_msg)

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "users_socket:user-42",
      event: "disconnect"
    }

    assert {:ok, _pid} = AuctionRegistry.lookup(auction_id)

    deleted_payload = %{
      "auction_id" => auction_id,
      "status" => "CANCELLED",
      "reason" => "retention_expired",
      "version" => 3
    }

    assert :ok =
             RedisSubscriber.route_message(
               "bidpulse:auction:#{auction_id}",
               Jason.encode!(%{"event_type" => "auction_deleted", "payload" => deleted_payload})
             )

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "auction:" <> ^auction_id,
      event: "auction_deleted",
      payload: %{"auction_id" => ^auction_id, "reason" => "retention_expired"}
    }

    assert :error = AuctionRegistry.lookup(auction_id)

    assert :ok =
             RedisSubscriber.route_message(
               "bidpulse:lobby",
               Jason.encode!(%{"event_type" => "auction_deleted", "payload" => deleted_payload})
             )

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "lobby:auctions",
      event: "auction_deleted",
      payload: %{"auction_id" => ^auction_id}
    }
  end
end
