export type UserRole = "bidder" | "admin" | "bot";

export const AUCTION_CONDITIONS = [
  "For Parts / Not Working",
  "Fair",
  "Good",
  "Excellent",
  "Mint/ Like new",
] as const;

export type AuctionCondition = (typeof AUCTION_CONDITIONS)[number];

export const DEFAULT_AUCTION_DESCRIPTION = "No description provided";

export type AuctionStatus =
  | "DRAFT"
  | "SCHEDULED"
  | "ACTIVE"
  | "SETTLING"
  | "SETTLED"
  | "NO_BIDS"
  | "CANCELLED";

export type NotificationType =
  | "OUTBID"
  | "AUCTION_WON"
  | "AUCTION_LOST"
  | "AUCTION_ENDING_SOON";

export interface AuthUser {
  user_id: string;
  display_name: string;
  role: UserRole;
  csrf_token: string;
}

export type SessionUser = Omit<AuthUser, "csrf_token">;

export interface AntiSnipeConfig {
  window_seconds: number;
  extend_seconds: number;
  max_extensions: number;
  extension_count: number;
}

export interface Auction {
  id: string;
  seller_id: string;
  title: string;
  description: string;
  condition: AuctionCondition;
  currency: string;
  starting_price_cents: number;
  min_increment_cents: number;
  current_price_cents: number;
  min_next_bid_cents: number;
  bid_count: number;
  current_high_bidder_id: string | null;
  status: AuctionStatus;
  starts_at: string;
  original_ends_at: string;
  ends_at: string;
  extension_count: number;
  max_extensions: number;
  version: number;
}

export interface Bid {
  id: string;
  auction_id: string;
  bidder_id: string;
  amount_cents: number;
  status: "ACCEPTED" | "OUTBID" | "WON" | "LOST";
  triggered_extension: boolean;
  created_at: string;
}

export interface Wallet {
  user_id: string;
  currency: string;
  available_cents: number;
  locked_cents: number;
  version: number;
}

export interface WalletLedgerEntry {
  id: string;
  auction_id: string | null;
  entry_type:
    | "DEPOSIT"
    | "ESCROW_LOCK"
    | "ESCROW_RELEASE"
    | "ESCROW_CAPTURE"
    | "REFUND"
    | "ADMIN_ADJUST";
  delta_available_cents: number;
  delta_locked_cents: number;
  balance_available_after: number;
  balance_locked_after: number;
  created_at: string;
}

export interface NotificationMetadata {
  escrow_released_cents?: number;
  new_price_cents?: number;
  final_price_cents?: number;
  seconds_remaining?: number;
}

export interface NotificationItem {
  id: string;
  auction_id: string;
  type: NotificationType;
  title: string;
  body: string;
  metadata: NotificationMetadata;
  read_at: string | null;
  created_at: string;
}

export interface AuctionStateSnapshot {
  auction_id: string;
  title: string;
  status: AuctionStatus;
  currency: string;
  current_price_cents: number;
  min_next_bid_cents: number;
  bid_count: number;
  current_high_bidder_id: string | null;
  current_high_bidder_display_name: string | null;
  ends_at: string;
  server_time: string;
  anti_snipe: AntiSnipeConfig;
  presence_count: number;
  version: number;
}

export interface BidAcceptedEvent {
  auction_id: string;
  bid_id: string;
  bidder_id: string;
  bidder_display_name: string;
  amount_cents: number;
  min_next_bid_cents: number;
  bid_count: number;
  ends_at: string;
  extended: boolean;
  extension_count: number;
  version: number;
  server_time: string;
}

export interface BidRejectedEvent {
  auction_id: string;
  idempotency_key: string;
  reason: string;
  message: string;
  min_next_bid_cents: number;
  current_price_cents: number;
  server_time: string;
}

export interface AuctionExtendedEvent {
  auction_id: string;
  trigger_bid_id: string;
  previous_ends_at: string;
  new_ends_at: string;
  extended_by_seconds: number;
  extension_count: number;
  max_extensions: number;
  version: number;
  server_time: string;
}

export interface AuctionSettledEvent {
  auction_id: string;
  status: "SETTLED" | "NO_BIDS" | "CANCELLED";
  winner_id: string | null;
  winner_display_name: string | null;
  final_price_cents: number;
  total_bids: number;
  settled_at: string;
  version: number;
}

export interface UserNotificationEvent {
  notification_id: string;
  type: NotificationType;
  auction_id: string;
  title: string;
  body: string;
  metadata: NotificationMetadata;
  unread_count: number;
  read_at: string | null;
  created_at: string;
}

export interface DemoStatus {
  running: boolean;
  active_bots: number;
  active_auctions: number;
  bids_submitted: number;
}

export interface AuditLogEntry {
  id: number;
  actor_id: string | null;
  actor_role: string;
  action: string;
  resource_type: string;
  resource_id: string | null;
  created_at: string;
}

export function formatMoney(cents: number, currency = "USD"): string {
  const major = cents / 100;
  try {
    return new Intl.NumberFormat("en-US", {
      style: "currency",
      currency,
      minimumFractionDigits: 2,
      maximumFractionDigits: 2,
    }).format(major);
  } catch {
    return `${currency} ${major.toFixed(2)}`;
  }
}

export function maskEmail(email: string): string {
  const atIdx = email.indexOf("@");
  if (atIdx <= 1) {
    return "***";
  }
  const local = email.slice(0, atIdx);
  const domain = email.slice(atIdx + 1);
  return `${local[0]}***@${domain}`;
}

export function computeRemainingMs(
  endsAtIso: string,
  serverOffsetMs = 0,
  nowMs = Date.now()
): number {
  const endMs = Date.parse(endsAtIso);
  if (Number.isNaN(endMs)) {
    return 0;
  }
  const adjustedNow = nowMs + serverOffsetMs;
  return Math.max(0, endMs - adjustedNow);
}

export function formatCountdown(remainingMs: number): string {
  const totalSec = Math.ceil(remainingMs / 1000);
  if (totalSec <= 0) {
    return "00:00";
  }
  const hours = Math.floor(totalSec / 3600);
  const mins = Math.floor((totalSec % 3600) / 60);
  const secs = totalSec % 60;
  if (hours > 0) {
    return `${String(hours).padStart(2, "0")}:${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
  }
  return `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}

export function formatAuctionStatus(status: AuctionStatus): string {
  switch (status) {
    case "ACTIVE":
      return "Active";
    case "SCHEDULED":
      return "Scheduled";
    case "DRAFT":
      return "Draft";
    case "SETTLING":
      return "Settling";
    case "SETTLED":
      return "Settled";
    case "NO_BIDS":
      return "No Bids";
    case "CANCELLED":
      return "Cancelled";
  }
}

export function formatTimeRemaining(status: AuctionStatus, remainingMs: number): string {
  if (status === "ACTIVE") {
    return remainingMs > 0 ? formatCountdown(remainingMs) : "Ended";
  }
  if (status === "SCHEDULED") {
    return "Not started";
  }
  if (status === "DRAFT") {
    return "Draft";
  }
  return "Ended";
}
