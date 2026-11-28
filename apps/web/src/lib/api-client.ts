import type {
  Auction,
  AuctionCondition,
  AuditLogEntry,
  AuthUser,
  Bid,
  DemoStatus,
  NotificationItem,
  Wallet,
  WalletLedgerEntry,
} from "./contracts";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

let inMemoryCsrfToken = "";

export function setInMemoryCsrfToken(token: string): void {
  inMemoryCsrfToken = token;
}

export function getInMemoryCsrfToken(): string {
  return inMemoryCsrfToken;
}

async function request<T>(
  path: string,
  options: RequestInit & { idempotencyKey?: string } = {}
): Promise<T> {
  const method = (options.method ?? "GET").toUpperCase();
  const headers = new Headers(options.headers);
  if (options.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  if (method !== "GET" && method !== "HEAD" && inMemoryCsrfToken) {
    headers.set("X-CSRF-Token", inMemoryCsrfToken);
  }
  if (options.idempotencyKey) {
    headers.set("Idempotency-Key", options.idempotencyKey);
  }

  const resp = await fetch(`/api/bff${path}`, {
    ...options,
    method,
    headers,
    credentials: "include",
    cache: "no-store",
  });

  if (resp.status === 204) {
    return undefined as T;
  }

  const text = await resp.text();
  let parsed: Record<string, unknown> = {};
  if (text) {
    try {
      parsed = JSON.parse(text) as Record<string, unknown>;
    } catch {
      parsed = { message: `Request failed with status ${resp.status}` };
    }
  }

  if (!resp.ok) {
    const code = typeof parsed.code === "string" ? parsed.code : "HTTP_ERROR";
    const msg =
      typeof parsed.message === "string"
        ? parsed.message
        : `Request failed with status ${resp.status}`;
    throw new ApiError(resp.status, code, msg);
  }

  return parsed as T;
}

export const apiClient = {
  register(payload: { email: string; display_name: string; password: string }) {
    return request<AuthUser>("/auth/register", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  login(payload: { email: string; password: string }) {
    return request<AuthUser>("/auth/login", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  logout() {
    return request<void>("/auth/logout", { method: "POST" });
  },

  me() {
    return request<AuthUser>("/auth/me", { method: "GET" });
  },

  issueWsTicket() {
    return request<{ ticket: string; expires_at: string }>("/auth/ws-ticket", {
      method: "POST",
    });
  },

  listAuctions(status?: string) {
    const q = status ? `?status=${encodeURIComponent(status)}&limit=50` : "?limit=50";
    return request<{ auctions: Auction[]; server_time: string }>(`/auctions${q}`, {
      method: "GET",
    });
  },

  getAuction(auctionId: string) {
    return request<Auction>(`/auctions/${encodeURIComponent(auctionId)}`, {
      method: "GET",
    });
  },

  listBids(auctionId: string) {
    return request<{ bids: Bid[] }>(`/auctions/${encodeURIComponent(auctionId)}/bids`, {
      method: "GET",
    });
  },

  getWallet() {
    return request<Wallet>("/wallet", { method: "GET" });
  },

  getWalletLedger() {
    return request<{ entries: WalletLedgerEntry[] }>("/wallet/ledger", {
      method: "GET",
    });
  },

  listNotifications(unreadOnly = false) {
    return request<{ notifications: NotificationItem[]; unread_count: number }>(
      `/notifications?unread_only=${unreadOnly ? "true" : "false"}&limit=40`,
      { method: "GET" }
    );
  },

  markNotificationRead(notificationId: string) {
    return request<NotificationItem>(
      `/notifications/${encodeURIComponent(notificationId)}/read`,
      { method: "POST" }
    );
  },

  markAllNotificationsRead() {
    return request<{ updated_count: number; unread_count: number }>(
      "/notifications/read-all",
      { method: "POST" }
    );
  },

  createAuction(
    payload: {
      title: string;
      description: string;
      condition: AuctionCondition;
      currency: string;
      starting_price_cents: number;
      min_increment_cents: number;
      starts_at: string;
      ends_at: string;
      anti_snipe_window_seconds: number;
      anti_snipe_extend_seconds: number;
      max_extensions: number;
    },
    idempotencyKey: string
  ) {
    return request<Auction>("/admin/auctions", {
      method: "POST",
      body: JSON.stringify(payload),
      idempotencyKey,
    });
  },

  cancelAuction(auctionId: string, idempotencyKey: string) {
    return request<Auction>(
      `/admin/auctions/${encodeURIComponent(auctionId)}/cancel`,
      {
        method: "POST",
        idempotencyKey,
      }
    );
  },

  startDemo(payload: {
    auction_count: number;
    bot_count: number;
    pace: "slow" | "normal" | "intense";
  }) {
    return request<DemoStatus>("/admin/demo/start", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  stopDemo() {
    return request<DemoStatus>("/admin/demo/stop", { method: "POST" });
  },

  demoStatus() {
    return request<DemoStatus>("/admin/demo/status", { method: "GET" });
  },

  auditLogs() {
    return request<{ entries: AuditLogEntry[] }>("/admin/audit-logs", {
      method: "GET",
    });
  },
};
