defmodule Bidpulse.V1.AuctionStatus do
  @moduledoc false

  use Protobuf,
    enum: true,
    full_name: "bidpulse.v1.AuctionStatus",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :AUCTION_STATUS_UNSPECIFIED, 0
  field :AUCTION_STATUS_DRAFT, 1
  field :AUCTION_STATUS_SCHEDULED, 2
  field :AUCTION_STATUS_ACTIVE, 3
  field :AUCTION_STATUS_SETTLING, 4
  field :AUCTION_STATUS_SETTLED, 5
  field :AUCTION_STATUS_NO_BIDS, 6
  field :AUCTION_STATUS_CANCELLED, 7
end

defmodule Bidpulse.V1.BidRejectionReason do
  @moduledoc false

  use Protobuf,
    enum: true,
    full_name: "bidpulse.v1.BidRejectionReason",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :BID_REJECTION_REASON_UNSPECIFIED, 0
  field :BID_REJECTION_REASON_AUCTION_NOT_FOUND, 1
  field :BID_REJECTION_REASON_AUCTION_NOT_ACTIVE, 2
  field :BID_REJECTION_REASON_AUCTION_ENDED, 3
  field :BID_REJECTION_REASON_BID_TOO_LOW, 4
  field :BID_REJECTION_REASON_INSUFFICIENT_FUNDS, 5
  field :BID_REJECTION_REASON_SELLER_CANNOT_BID, 6
  field :BID_REJECTION_REASON_ALREADY_HIGHEST_BIDDER, 7
  field :BID_REJECTION_REASON_IDEMPOTENCY_CONFLICT, 8
  field :BID_REJECTION_REASON_RATE_LIMITED, 9
end

defmodule Bidpulse.V1.NotificationType do
  @moduledoc false

  use Protobuf,
    enum: true,
    full_name: "bidpulse.v1.NotificationType",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :NOTIFICATION_TYPE_UNSPECIFIED, 0
  field :NOTIFICATION_TYPE_OUTBID, 1
  field :NOTIFICATION_TYPE_AUCTION_WON, 2
  field :NOTIFICATION_TYPE_AUCTION_LOST, 3
  field :NOTIFICATION_TYPE_AUCTION_ENDING_SOON, 4
end

defmodule Bidpulse.V1.Money do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.Money",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :amount_cents, 1, type: :int64, json_name: "amountCents"
  field :currency, 2, type: :string
end

defmodule Bidpulse.V1.AntiSnipeConfig do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.AntiSnipeConfig",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :window_seconds, 1, type: :int32, json_name: "windowSeconds"
  field :extend_seconds, 2, type: :int32, json_name: "extendSeconds"
  field :max_extensions, 3, type: :int32, json_name: "maxExtensions"
  field :extension_count, 4, type: :int32, json_name: "extensionCount"
end

defmodule Bidpulse.V1.RequestContext do
  @moduledoc false

  use Protobuf,
    full_name: "bidpulse.v1.RequestContext",
    protoc_gen_elixir_version: "0.17.1",
    syntax: :proto3

  field :trace_id, 1, type: :string, json_name: "traceId"
  field :request_id, 2, type: :string, json_name: "requestId"
end
