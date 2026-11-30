defmodule RealtimeElixir.AuctionServerTest do
  use RealtimeElixirWeb.ChannelCase, async: false

  alias RealtimeElixir.Auctions.{AuctionRegistry, AuctionServer, AuctionSupervisor}
  alias RealtimeElixir.FakeCoreClient

  defp sample_auction(auction_id, ends_offset_sec, opts \\ []) do
    now = DateTime.utc_now()

    %{
      auction_id: auction_id,
      seller_id: "00000000-0000-4000-8000-000000000001",
      title: "OTP Test Auction",
      currency: "USD",
      status: Keyword.get(opts, :status, "ACTIVE"),
      starting_price_cents: 1_000,
      min_increment_cents: 100,
      current_price_cents: Keyword.get(opts, :price, 1_000),
      min_next_bid_cents: Keyword.get(opts, :price, 1_000) + 100,
      bid_count: Keyword.get(opts, :bid_count, 0),
      current_high_bidder_id: Keyword.get(opts, :high_bidder_id, nil),
      current_high_bidder_display_name: Keyword.get(opts, :high_bidder_name, nil),
      starts_at: DateTime.add(now, -60, :second) |> DateTime.to_iso8601(),
      original_ends_at: DateTime.add(now, ends_offset_sec, :second) |> DateTime.to_iso8601(),
      ends_at: DateTime.add(now, ends_offset_sec, :second) |> DateTime.to_iso8601(),
      anti_snipe: %{
        window_seconds: 10,
        extend_seconds: 15,
        max_extensions: 5,
        extension_count: 0
      },
      version: Keyword.get(opts, :version, 1),
      server_time: DateTime.to_iso8601(now)
    }
  end

  test "hydrates from CoreClient, handles anti-sniping extensions, and rejects stale versions" do
    auction_id = "11111111-1111-4111-8111-111111111111"
    auction = sample_auction(auction_id, 5)
    FakeCoreClient.put_auction(auction)

    Phoenix.PubSub.subscribe(RealtimeElixir.PubSub, "auction:#{auction_id}")
    Phoenix.PubSub.subscribe(RealtimeElixir.PubSub, "lobby:auctions")

    {:ok, pid} = AuctionSupervisor.ensure_started(auction_id)
    on_exit(fn -> AuctionSupervisor.stop_auction(auction_id) end)
    assert is_pid(pid)

    {:ok, snap} = AuctionServer.get_snapshot(auction_id)
    assert snap["title"] == "OTP Test Auction"
    assert snap["version"] == 1

    new_ends = DateTime.add(DateTime.utc_now(), 20, :second) |> DateTime.to_iso8601()

    AuctionServer.apply_bid_accepted(auction_id, %{
      bid_id: "bid-2",
      bidder_id: "22222222-2222-4222-8222-222222222222",
      bidder_display_name: "Alice",
      amount_cents: 1_200,
      min_next_bid_cents: 1_300,
      bid_count: 1,
      ends_at: new_ends,
      extended: true,
      extension_count: 1,
      version: 2,
      server_time: DateTime.to_iso8601(DateTime.utc_now())
    })

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "auction:" <> ^auction_id,
      event: "bid_accepted",
      payload: %{"amount_cents" => 1_200, "extended" => true, "version" => 2}
    }

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "auction:" <> ^auction_id,
      event: "auction_extended",
      payload: %{"extended_by_seconds" => 15, "extension_count" => 1, "version" => 2}
    }

    assert_receive %Phoenix.Socket.Broadcast{
      topic: "lobby:auctions",
      event: "auction_updated",
      payload: %{"auction_id" => ^auction_id, "current_price_cents" => 1_200}
    }

    # Stale event (version <= 2) must be ignored
    AuctionServer.apply_bid_accepted(auction_id, %{
      bid_id: "bid-stale",
      amount_cents: 1_100,
      version: 2
    })

    refute_receive %Phoenix.Socket.Broadcast{event: "bid_accepted"}, 50
  end

  test "restarts automatically on GenServer crash and re-hydrates latest state from CoreClient" do
    auction_id = "33333333-3333-4333-8333-333333333333"
    FakeCoreClient.put_auction(sample_auction(auction_id, 120, price: 1_000, version: 1))

    {:ok, old_pid} = AuctionSupervisor.ensure_started(auction_id)
    on_exit(fn -> AuctionSupervisor.stop_auction(auction_id) end)

    {:ok, snap1} = AuctionServer.get_snapshot(auction_id)
    assert snap1["current_price_cents"] == 1_000

    # Update authoritative state in CoreClient before simulating crash
    FakeCoreClient.put_auction(
      sample_auction(auction_id, 120,
        price: 2_500,
        bid_count: 4,
        high_bidder_id: "44444444-4444-4444-8444-444444444444",
        high_bidder_name: "RecoveredWinner",
        version: 5
      )
    )

    ref = Process.monitor(old_pid)
    Process.exit(old_pid, :kill)
    assert_receive {:DOWN, ^ref, :process, ^old_pid, :killed}

    # Wait for DynamicSupervisor to restart AuctionServer under AuctionRegistry
    new_pid =
      Enum.reduce_while(1..40, nil, fn _, _acc ->
        case AuctionRegistry.lookup(auction_id) do
          {:ok, pid} when pid != old_pid ->
            {:halt, pid}

          _ ->
            Process.sleep(25)
            {:cont, nil}
        end
      end)

    assert is_pid(new_pid)
    assert new_pid != old_pid

    {:ok, recovered} = AuctionServer.get_snapshot(auction_id)
    assert recovered["current_price_cents"] == 2_500
    assert recovered["bid_count"] == 4
    assert recovered["version"] == 5
    assert recovered["current_high_bidder_display_name"] == "RecoveredWinner"
  end

  test "triggers T-60s ending soon and retries T-0 settlement with backoff on transient failure" do
    auction_id = "55555555-5555-4555-8555-555555555555"

    FakeCoreClient.put_auction(
      sample_auction(auction_id, 1,
        price: 1_800,
        bid_count: 2,
        high_bidder_id: "66666666-6666-4666-8666-666666666666",
        high_bidder_name: "FinalBidder",
        version: 3
      )
    )

    FakeCoreClient.set_fail_settle_times(1)
    Phoenix.PubSub.subscribe(RealtimeElixir.PubSub, "auction:#{auction_id}")

    {:ok, _pid} = AuctionSupervisor.ensure_started(auction_id)
    on_exit(fn -> AuctionSupervisor.stop_auction(auction_id) end)

    assert_receive %Phoenix.Socket.Broadcast{
                     topic: "auction:" <> ^auction_id,
                     event: "auction_settled",
                     payload: %{
                       "auction_id" => ^auction_id,
                       "status" => "SETTLED",
                       "final_price_cents" => 1_800,
                       "version" => 4
                     }
                   },
                   3_000

    assert FakeCoreClient.get_ending_soon_count(auction_id) == 1
  end

  test "stops cleanly when core-go reports :not_found during hydration" do
    missing_id = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
    {:ok, pid} = AuctionSupervisor.ensure_started(missing_id)
    ref = Process.monitor(pid)
    assert_receive {:DOWN, ^ref, :process, ^pid, reason} when reason in [:normal, :noproc], 1_000

    # Registry unregisters asynchronously on :DOWN
    Enum.reduce_while(1..20, nil, fn _, _ ->
      case AuctionRegistry.lookup(missing_id) do
        :error ->
          {:halt, :ok}

        {:ok, _} ->
          Process.sleep(10)
          {:cont, nil}
      end
    end)

    assert :error = AuctionRegistry.lookup(missing_id)
  end
end
