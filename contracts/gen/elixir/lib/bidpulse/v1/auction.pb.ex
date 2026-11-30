defmodule Bidpulse.V1.AuctionSnapshot do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.AuctionSnapshot",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :seller_id, 2, type: :string, json_name: "sellerId"
  field :title, 3, type: :string
  field :currency, 4, type: :string
  field :status, 5, type: Bidpulse.V1.AuctionStatus, enum: true
  field :starting_price_cents, 6, type: :int64, json_name: "startingPriceCents"
  field :min_increment_cents, 7, type: :int64, json_name: "minIncrementCents"
  field :current_price_cents, 8, type: :int64, json_name: "currentPriceCents"
  field :min_next_bid_cents, 9, type: :int64, json_name: "minNextBidCents"
  field :bid_count, 10, type: :int32, json_name: "bidCount"
  field :current_high_bid_id, 11, type: :string, json_name: "currentHighBidId"
  field :current_high_bidder_id, 12, type: :string, json_name: "currentHighBidderId"

  field :current_high_bidder_display_name, 13,
    type: :string,
    json_name: "currentHighBidderDisplayName"

  field :starts_at, 14, type: Google.Protobuf.Timestamp, json_name: "startsAt"
  field :original_ends_at, 15, type: Google.Protobuf.Timestamp, json_name: "originalEndsAt"
  field :ends_at, 16, type: Google.Protobuf.Timestamp, json_name: "endsAt"
  field :anti_snipe, 17, type: Bidpulse.V1.AntiSnipeConfig, json_name: "antiSnipe"
  field :version, 18, type: :int64
  field :server_time, 19, type: Google.Protobuf.Timestamp, json_name: "serverTime"
end

defmodule Bidpulse.V1.GetAuctionStateRequest do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.GetAuctionStateRequest",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :context, 2, type: Bidpulse.V1.RequestContext
end

defmodule Bidpulse.V1.GetAuctionStateResponse do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.GetAuctionStateResponse",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction, 1, type: Bidpulse.V1.AuctionSnapshot
end

defmodule Bidpulse.V1.ListActiveAuctionsRequest do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.ListActiveAuctionsRequest",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :page_size, 1, type: :int32, json_name: "pageSize"
  field :page_token, 2, type: :string, json_name: "pageToken"
  field :context, 3, type: Bidpulse.V1.RequestContext
end

defmodule Bidpulse.V1.ListActiveAuctionsResponse do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.ListActiveAuctionsResponse",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auctions, 1, repeated: true, type: Bidpulse.V1.AuctionSnapshot
  field :next_page_token, 2, type: :string, json_name: "nextPageToken"
  field :server_time, 3, type: Google.Protobuf.Timestamp, json_name: "serverTime"
end

defmodule Bidpulse.V1.PlaceBidRequest do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.PlaceBidRequest",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :bidder_id, 2, type: :string, json_name: "bidderId"
  field :amount_cents, 3, type: :int64, json_name: "amountCents"
  field :idempotency_key, 4, type: :string, json_name: "idempotencyKey"
  field :context, 5, type: Bidpulse.V1.RequestContext
end

defmodule Bidpulse.V1.PlaceBidResponse do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.PlaceBidResponse",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :accepted, 1, type: :bool

  field :rejection_reason, 2,
    type: Bidpulse.V1.BidRejectionReason,
    json_name: "rejectionReason",
    enum: true

  field :message, 3, type: :string
  field :bid_id, 4, type: :string, json_name: "bidId"
  field :auction_id, 5, type: :string, json_name: "auctionId"
  field :amount_cents, 6, type: :int64, json_name: "amountCents"
  field :current_price_cents, 7, type: :int64, json_name: "currentPriceCents"
  field :min_next_bid_cents, 8, type: :int64, json_name: "minNextBidCents"
  field :bid_count, 9, type: :int32, json_name: "bidCount"
  field :ends_at, 10, type: Google.Protobuf.Timestamp, json_name: "endsAt"
  field :extended, 11, type: :bool
  field :extension_count, 12, type: :int32, json_name: "extensionCount"
  field :previous_high_bidder_id, 13, type: :string, json_name: "previousHighBidderId"
  field :released_escrow_cents, 14, type: :int64, json_name: "releasedEscrowCents"
  field :version, 15, type: :int64
  field :server_time, 16, type: Google.Protobuf.Timestamp, json_name: "serverTime"
end

defmodule Bidpulse.V1.SettleAuctionRequest do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.SettleAuctionRequest",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :idempotency_key, 2, type: :string, json_name: "idempotencyKey"
  field :context, 3, type: Bidpulse.V1.RequestContext
end

defmodule Bidpulse.V1.SettleAuctionResponse do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.SettleAuctionResponse",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :status, 2, type: Bidpulse.V1.AuctionStatus, enum: true
  field :winner_id, 3, type: :string, json_name: "winnerId"
  field :winner_display_name, 4, type: :string, json_name: "winnerDisplayName"
  field :final_price_cents, 5, type: :int64, json_name: "finalPriceCents"
  field :total_bids, 6, type: :int32, json_name: "totalBids"
  field :active_bidder_count, 7, type: :int32, json_name: "activeBidderCount"
  field :settled_at, 8, type: Google.Protobuf.Timestamp, json_name: "settledAt"
  field :version, 9, type: :int64
end

defmodule Bidpulse.V1.NotifyEndingSoonRequest do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.NotifyEndingSoonRequest",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :seconds_remaining, 2, type: :int32, json_name: "secondsRemaining"
  field :context, 3, type: Bidpulse.V1.RequestContext
end

defmodule Bidpulse.V1.NotifyEndingSoonResponse do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.NotifyEndingSoonResponse",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :already_notified, 2, type: :bool, json_name: "alreadyNotified"
  field :notified_count, 3, type: :int32, json_name: "notifiedCount"
end

defmodule Bidpulse.V1.VerifySessionRequest do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.VerifySessionRequest",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :ws_ticket, 1, type: :string, json_name: "wsTicket"
  field :context, 2, type: Bidpulse.V1.RequestContext
end

defmodule Bidpulse.V1.VerifySessionResponse do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.VerifySessionResponse",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :valid, 1, type: :bool
  field :user_id, 2, type: :string, json_name: "userId"
  field :role, 3, type: :string
  field :display_name, 4, type: :string, json_name: "displayName"
  field :expires_at, 5, type: Google.Protobuf.Timestamp, json_name: "expiresAt"
end

defmodule Bidpulse.V1.AuctionService.Service do
  @moduledoc false

  use GRPC.Service, name: "bidpulse.v1.AuctionService", protoc_gen_elixir_version: "0.17.1"

  rpc :GetAuctionState, Bidpulse.V1.GetAuctionStateRequest, Bidpulse.V1.GetAuctionStateResponse

  rpc :ListActiveAuctions,
      Bidpulse.V1.ListActiveAuctionsRequest,
      Bidpulse.V1.ListActiveAuctionsResponse

  rpc :PlaceBid, Bidpulse.V1.PlaceBidRequest, Bidpulse.V1.PlaceBidResponse

  rpc :SettleAuction, Bidpulse.V1.SettleAuctionRequest, Bidpulse.V1.SettleAuctionResponse

  rpc :NotifyEndingSoon, Bidpulse.V1.NotifyEndingSoonRequest, Bidpulse.V1.NotifyEndingSoonResponse

  rpc :VerifySession, Bidpulse.V1.VerifySessionRequest, Bidpulse.V1.VerifySessionResponse
end

defmodule Bidpulse.V1.AuctionService.Stub do
  @moduledoc false

  use GRPC.Stub, service: Bidpulse.V1.AuctionService.Service
end
