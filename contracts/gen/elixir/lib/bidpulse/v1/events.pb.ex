defmodule Bidpulse.V1.EventEnvelope do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.EventEnvelope",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  oneof :payload, 0

  field :schema_version, 1, type: :string, json_name: "schemaVersion"
  field :event_id, 2, type: :string, json_name: "eventId"
  field :event_type, 3, type: :string, json_name: "eventType"
  field :trace_id, 4, type: :string, json_name: "traceId"
  field :occurred_at, 5, type: Google.Protobuf.Timestamp, json_name: "occurredAt"
  field :bid_accepted, 10, type: Bidpulse.V1.BidAcceptedEvent, json_name: "bidAccepted", oneof: 0

  field :auction_extended, 11,
    type: Bidpulse.V1.AuctionExtendedEvent,
    json_name: "auctionExtended",
    oneof: 0

  field :auction_status_changed, 12,
    type: Bidpulse.V1.AuctionStatusChangedEvent,
    json_name: "auctionStatusChanged",
    oneof: 0

  field :auction_settled, 13,
    type: Bidpulse.V1.AuctionSettledEvent,
    json_name: "auctionSettled",
    oneof: 0

  field :user_notification, 14,
    type: Bidpulse.V1.UserNotificationEvent,
    json_name: "userNotification",
    oneof: 0
end

defmodule Bidpulse.V1.BidAcceptedEvent do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.BidAcceptedEvent",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :bid_id, 2, type: :string, json_name: "bidId"
  field :bidder_id, 3, type: :string, json_name: "bidderId"
  field :bidder_display_name, 4, type: :string, json_name: "bidderDisplayName"
  field :amount_cents, 5, type: :int64, json_name: "amountCents"
  field :min_next_bid_cents, 6, type: :int64, json_name: "minNextBidCents"
  field :bid_count, 7, type: :int32, json_name: "bidCount"
  field :ends_at, 8, type: Google.Protobuf.Timestamp, json_name: "endsAt"
  field :extended, 9, type: :bool
  field :extension_count, 10, type: :int32, json_name: "extensionCount"
  field :version, 11, type: :int64
  field :server_time, 12, type: Google.Protobuf.Timestamp, json_name: "serverTime"
end

defmodule Bidpulse.V1.AuctionExtendedEvent do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.AuctionExtendedEvent",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :trigger_bid_id, 2, type: :string, json_name: "triggerBidId"
  field :previous_ends_at, 3, type: Google.Protobuf.Timestamp, json_name: "previousEndsAt"
  field :new_ends_at, 4, type: Google.Protobuf.Timestamp, json_name: "newEndsAt"
  field :extended_by_seconds, 5, type: :int32, json_name: "extendedBySeconds"
  field :extension_count, 6, type: :int32, json_name: "extensionCount"
  field :max_extensions, 7, type: :int32, json_name: "maxExtensions"
  field :version, 8, type: :int64
  field :server_time, 9, type: Google.Protobuf.Timestamp, json_name: "serverTime"
end

defmodule Bidpulse.V1.AuctionStatusChangedEvent do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.AuctionStatusChangedEvent",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"

  field :previous_status, 2,
    type: Bidpulse.V1.AuctionStatus,
    json_name: "previousStatus",
    enum: true

  field :new_status, 3, type: Bidpulse.V1.AuctionStatus, json_name: "newStatus", enum: true
  field :current_price_cents, 4, type: :int64, json_name: "currentPriceCents"
  field :bid_count, 5, type: :int32, json_name: "bidCount"
  field :ends_at, 6, type: Google.Protobuf.Timestamp, json_name: "endsAt"
  field :version, 7, type: :int64
end

defmodule Bidpulse.V1.AuctionSettledEvent do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.AuctionSettledEvent",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :auction_id, 1, type: :string, json_name: "auctionId"
  field :status, 2, type: Bidpulse.V1.AuctionStatus, enum: true
  field :winner_id, 3, type: :string, json_name: "winnerId"
  field :winner_display_name, 4, type: :string, json_name: "winnerDisplayName"
  field :final_price_cents, 5, type: :int64, json_name: "finalPriceCents"
  field :total_bids, 6, type: :int32, json_name: "totalBids"
  field :settled_at, 7, type: Google.Protobuf.Timestamp, json_name: "settledAt"
  field :version, 8, type: :int64
end

defmodule Bidpulse.V1.UserNotificationEvent do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.UserNotificationEvent",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :notification_id, 1, type: :string, json_name: "notificationId"
  field :user_id, 2, type: :string, json_name: "userId"
  field :auction_id, 3, type: :string, json_name: "auctionId"
  field :type, 4, type: Bidpulse.V1.NotificationType, enum: true
  field :title, 5, type: :string
  field :body, 6, type: :string
  field :escrow_released_cents, 7, type: :int64, json_name: "escrowReleasedCents"
  field :current_price_cents, 8, type: :int64, json_name: "currentPriceCents"
  field :final_price_cents, 9, type: :int64, json_name: "finalPriceCents"
  field :seconds_remaining, 10, type: :int32, json_name: "secondsRemaining"
  field :unread_count, 11, type: :int32, json_name: "unreadCount"
  field :created_at, 12, type: Google.Protobuf.Timestamp, json_name: "createdAt"
end
