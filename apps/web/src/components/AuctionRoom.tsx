"use client";

import React, { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { apiClient } from "@/lib/api-client";
import {
  computeRemainingMs,
  DEFAULT_AUCTION_DESCRIPTION,
  formatAuctionStatus,
  formatMoney,
  formatTimeRemaining,
  type Auction,
  type AuctionExtendedEvent,
  type AuctionSettledEvent,
  type AuctionStateSnapshot,
  type Bid,
  type BidAcceptedEvent,
  type BidRejectedEvent,
} from "@/lib/contracts";
import { sharedSocket } from "@/lib/phoenix-socket";
import { useAuth } from "@/context/AuthContext";

export function AuctionRoom({ auctionId }: { auctionId: string }) {
  const { user, wallet, refreshWallet } = useAuth();
  const [auction, setAuction] = useState<Auction | null>(null);
  const [snapshot, setSnapshot] = useState<AuctionStateSnapshot | null>(null);
  const [bids, setBids] = useState<Bid[]>([]);
  const [presenceCount, setPresenceCount] = useState(0);
  const [serverOffsetMs, setServerOffsetMs] = useState(0);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [customAmountDollars, setCustomAmountDollars] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [feedback, setFeedback] = useState<{ kind: "error" | "success"; text: string } | null>(
    null
  );
  const [antiSnipeNotice, setAntiSnipeNotice] = useState("");

  const loadInitial = useCallback(async () => {
    try {
      const [a, bidResp] = await Promise.all([
        apiClient.getAuction(auctionId),
        apiClient.listBids(auctionId),
      ]);
      setAuction(a);
      setBids(bidResp.bids);
    } catch (err) {
      setFeedback({
        kind: "error",
        text: err instanceof Error ? err.message : "Failed to load auction",
      });
    }
  }, [auctionId]);

  useEffect(() => {
    void loadInitial();
  }, [loadInitial]);

  useEffect(() => {
    const timer = setInterval(() => setNowMs(Date.now()), 250);
    return () => clearInterval(timer);
  }, []);

  useEffect(() => {
    if (!user) {
      return;
    }

    const topic = `auction:${auctionId}`;

    const offPresenceState = sharedSocket.on(topic, "presence_state", (state) => {
      setPresenceCount(Object.keys(state).length);
    });

    const offPresenceDiff = sharedSocket.on(topic, "presence_diff", (diff) => {
      const joins = Object.keys((diff.joins as Record<string, unknown>) ?? {}).length;
      const leaves = Object.keys((diff.leaves as Record<string, unknown>) ?? {}).length;
      setPresenceCount((prev) => Math.max(0, prev + joins - leaves));
    });

    const offBidAccepted = sharedSocket.on(topic, "bid_accepted", (raw) => {
      const ev = raw as unknown as BidAcceptedEvent;
      const srvMs = Date.parse(ev.server_time);
      if (!Number.isNaN(srvMs)) {
        setServerOffsetMs(srvMs - Date.now());
      }

      setSnapshot((prev) => {
        if (prev && ev.version <= prev.version) {
          return prev;
        }
        return {
          ...(prev ?? {
            auction_id: ev.auction_id,
            title: auction?.title ?? "Live Auction",
            status: "ACTIVE",
            currency: auction?.currency ?? "USD",
            anti_snipe: {
              window_seconds: 10,
              extend_seconds: 15,
              max_extensions: 20,
              extension_count: ev.extension_count,
            },
            presence_count: presenceCount,
          }),
          current_price_cents: ev.amount_cents,
          min_next_bid_cents: ev.min_next_bid_cents,
          bid_count: ev.bid_count,
          current_high_bidder_id: ev.bidder_id,
          current_high_bidder_display_name: ev.bidder_display_name,
          ends_at: ev.ends_at,
          server_time: ev.server_time,
          version: ev.version,
        };
      });

      setBids((prev) => {
        if (prev.some((b) => b.id === ev.bid_id)) {
          return prev;
        }
        return [
          {
            id: ev.bid_id,
            auction_id: ev.auction_id,
            bidder_id: ev.bidder_id,
            amount_cents: ev.amount_cents,
            status: "ACCEPTED",
            triggered_extension: ev.extended,
            created_at: ev.server_time,
          },
          ...prev,
        ];
      });

      void refreshWallet();
    });

    const offExtended = sharedSocket.on(topic, "auction_extended", (raw) => {
      const ev = raw as unknown as AuctionExtendedEvent;
      setAntiSnipeNotice(
        `Anti-sniping triggered (+${ev.extended_by_seconds}s, extension ${ev.extension_count}/${ev.max_extensions})`
      );
    });

    const offRejected = sharedSocket.on(topic, "bid_rejected", (raw) => {
      const ev = raw as unknown as BidRejectedEvent;
      setFeedback({
        kind: "error",
        text: `${ev.reason}: ${ev.message}`,
      });
    });

    const offSettled = sharedSocket.on(topic, "auction_settled", (raw) => {
      const ev = raw as unknown as AuctionSettledEvent;
      setSnapshot((prev) =>
        prev
          ? {
            ...prev,
            status: ev.status,
            current_price_cents: ev.final_price_cents,
            bid_count: ev.total_bids,
            version: ev.version,
          }
          : prev
      );
      void refreshWallet();
    });

    void sharedSocket
      .join(topic)
      .then((snapRaw) => {
        const snap = snapRaw as unknown as AuctionStateSnapshot;
        setSnapshot(snap);
        setPresenceCount(snap.presence_count ?? 1);
        const srvMs = Date.parse(snap.server_time);
        if (!Number.isNaN(srvMs)) {
          setServerOffsetMs(srvMs - Date.now());
        }
      })
      .catch(() => {
        // Fallback REST snapshot remains visible if socket is reconnecting.
      });

    return () => {
      offPresenceState();
      offPresenceDiff();
      offBidAccepted();
      offExtended();
      offRejected();
      offSettled();
      sharedSocket.leave(topic);
    };
  }, [user, auctionId, auction?.title, auction?.currency, presenceCount, refreshWallet]);

  const currentPriceCents =
    snapshot?.current_price_cents ?? auction?.current_price_cents ?? 0;
  const minNextCents =
    snapshot?.min_next_bid_cents ?? auction?.min_next_bid_cents ?? 0;
  const status = snapshot?.status ?? auction?.status ?? "ACTIVE";
  const endsAt = snapshot?.ends_at ?? auction?.ends_at ?? "";
  const currency = snapshot?.currency ?? auction?.currency ?? "USD";
  const bidCount = snapshot?.bid_count ?? auction?.bid_count ?? 0;
  const highBidderId =
    snapshot?.current_high_bidder_id ?? auction?.current_high_bidder_id ?? null;
  const remainingMs = computeRemainingMs(endsAt, serverOffsetMs, nowMs);

  const submitBid = async (amountCents: number) => {
    if (!user) {
      setFeedback({ kind: "error", text: "Please sign in to place bids." });
      return;
    }
    setSubmitting(true);
    setFeedback(null);
    try {
      await sharedSocket.push(`auction:${auctionId}`, "place_bid", {
        amount_cents: amountCents,
        idempotency_key: crypto.randomUUID(),
      });
      setFeedback({
        kind: "success",
        text: `Bid placed for ${formatMoney(amountCents, currency)}`,
      });
      setCustomAmountDollars("");
      await refreshWallet();
    } catch (err) {
      setFeedback({
        kind: "error",
        text: err instanceof Error ? err.message : "Bid rejected",
      });
    } finally {
      setSubmitting(false);
    }
  };

  const handleCustomSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const parsed = Number.parseFloat(customAmountDollars);
    if (Number.isNaN(parsed) || parsed <= 0) {
      setFeedback({ kind: "error", text: "Enter a valid positive bid amount." });
      return;
    }
    void submitBid(Math.round(parsed * 100));
  };

  return (
    <section className="bp-stack">
      <div className="bp-between">
        <Link href="/" className="bp-nav-link">
          Back to Lobby
        </Link>
        <div className="bp-row">
          <span className="bp-badge">{presenceCount} watching</span>
          <span
            className={
              status === "ACTIVE" ? "bp-badge bp-badge-active" : "bp-badge bp-badge-warn"
            }
          >
            {formatAuctionStatus(status)}
          </span>
        </div>
      </div>

      {antiSnipeNotice ? (
        <div className="bp-alert bp-alert-success">{antiSnipeNotice}</div>
      ) : null}

      {feedback ? (
        <div
          className={
            feedback.kind === "error"
              ? "bp-alert bp-alert-error"
              : "bp-alert bp-alert-success"
          }
        >
          {feedback.text}
        </div>
      ) : null}

      <div className="bp-grid-2">
        <div className="bp-card bp-stack">
          <h1>{snapshot?.title ?? auction?.title ?? "Loading auction..."}</h1>
          {auction?.condition ? (
            <div>
              <span className="bp-badge">Condition: {auction.condition}</span>
            </div>
          ) : null}
          <p className="bp-muted">
            {auction ? auction.description || DEFAULT_AUCTION_DESCRIPTION : ""}
          </p>

          <div className="bp-between">
            <div>
              <span className="bp-label">Current Price</span>
              <div className="bp-price">{formatMoney(currentPriceCents, currency)}</div>
            </div>
            <div>
              <span className="bp-label">Time Remaining</span>
              <div className="bp-timer">
                {formatTimeRemaining(status, remainingMs)}
              </div>
            </div>
          </div>

          <div className="bp-between">
            <span className="bp-muted">Total bids: {bidCount}</span>
            <span className="bp-muted">
              Leader:{" "}
              {highBidderId === user?.user_id
                ? "You are leading"
                : snapshot?.current_high_bidder_display_name ||
                (highBidderId ? "Another bidder" : "No bids yet")}
            </span>
          </div>

          {user && wallet ? (
            <div className="bp-alert">
              Available balance:{" "}
              <strong>{formatMoney(wallet.available_cents, wallet.currency)}</strong> |
              Locked in escrow:{" "}
              <strong>{formatMoney(wallet.locked_cents, wallet.currency)}</strong>
            </div>
          ) : null}

          {status === "ACTIVE" ? (
            <div className="bp-stack">
              <div className="bp-row">
                <button
                  type="button"
                  className="bp-btn"
                  disabled={submitting || !user || highBidderId === user?.user_id}
                  onClick={() => void submitBid(minNextCents)}
                >
                  Bid Min ({formatMoney(minNextCents, currency)})
                </button>
                <button
                  type="button"
                  className="bp-btn bp-btn-secondary"
                  disabled={submitting || !user || highBidderId === user?.user_id}
                  onClick={() => void submitBid(minNextCents + 500)}
                >
                  +$5 ({formatMoney(minNextCents + 500, currency)})
                </button>
                <button
                  type="button"
                  className="bp-btn bp-btn-secondary"
                  disabled={submitting || !user || highBidderId === user?.user_id}
                  onClick={() => void submitBid(minNextCents + 2500)}
                >
                  +$25 ({formatMoney(minNextCents + 2500, currency)})
                </button>
              </div>

              <form onSubmit={handleCustomSubmit} className="bp-row">
                <input
                  type="number"
                  step="0.01"
                  min={(minNextCents / 100).toFixed(2)}
                  placeholder={`Custom amount (${currency})`}
                  className="bp-input"
                  value={customAmountDollars}
                  onChange={(e) => setCustomAmountDollars(e.target.value)}
                />
                <button
                  type="submit"
                  className="bp-btn"
                  disabled={submitting || !user || highBidderId === user?.user_id}
                >
                  Place Bid
                </button>
              </form>
            </div>
          ) : (
            <div className="bp-alert">
              Bidding is closed ({formatAuctionStatus(status)}).
            </div>
          )}
        </div>

        <div className="bp-card bp-stack">
          <h2>Live Bid Ladder</h2>
          {bids.length === 0 ? (
            <p className="bp-muted">No bids placed yet. Be the first bidder.</p>
          ) : (
            <table className="bp-table">
              <thead>
                <tr>
                  <th>Amount</th>
                  <th>Status</th>
                  <th>Anti-Snipe</th>
                  <th>Time</th>
                </tr>
              </thead>
              <tbody>
                {bids.map((b) => (
                  <tr key={b.id}>
                    <td>{formatMoney(b.amount_cents, currency)}</td>
                    <td>{b.status}</td>
                    <td>{b.triggered_extension ? "+Extended" : "—"}</td>
                    <td>{new Date(b.created_at).toLocaleTimeString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </section>
  );
}
