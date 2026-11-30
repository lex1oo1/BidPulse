"use client";

import React, { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { apiClient } from "@/lib/api-client";
import {
  computeRemainingMs,
  formatAuctionStatus,
  formatMoney,
  formatTimeRemaining,
  type Auction,
  type AuctionStatus,
} from "@/lib/contracts";
import { sharedSocket } from "@/lib/phoenix-socket";
import { useAuth } from "@/context/AuthContext";

const FILTERS: Array<{ label: string; value: "" | AuctionStatus }> = [
  { label: "All", value: "" },
  { label: "Active", value: "ACTIVE" },
  { label: "Scheduled", value: "SCHEDULED" },
  { label: "Settled", value: "SETTLED" },
];

export function AuctionLobby() {
  const { user } = useAuth();
  const [auctions, setAuctions] = useState<Auction[]>([]);
  const [statusFilter, setStatusFilter] = useState<"" | AuctionStatus>("ACTIVE");
  const [serverOffsetMs, setServerOffsetMs] = useState(0);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);

  const loadAuctions = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const data = await apiClient.listAuctions(statusFilter || undefined);
      setAuctions(data.auctions);
      const srvMs = Date.parse(data.server_time);
      if (!Number.isNaN(srvMs)) {
        setServerOffsetMs(srvMs - Date.now());
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load auctions");
    } finally {
      setLoading(false);
    }
  }, [statusFilter]);

  useEffect(() => {
    void loadAuctions();
  }, [loadAuctions]);

  useEffect(() => {
    const timer = setInterval(() => setNowMs(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);

  useEffect(() => {
    if (!user) {
      return;
    }
    const off = sharedSocket.on("lobby:auctions", "auction_updated", (payload) => {
      const auctionId = String(payload.auction_id ?? "");
      if (!auctionId) {
        return;
      }
      setAuctions((prev) => {
        const idx = prev.findIndex((a) => a.id === auctionId);
        if (idx === -1) {
          void loadAuctions();
          return prev;
        }
        const incomingVersion = Number(payload.version ?? 0);
        if (incomingVersion <= prev[idx].version) {
          return prev;
        }
        const updated = {
          ...prev[idx],
          status: (payload.status as AuctionStatus) ?? prev[idx].status,
          current_price_cents: Number(
            payload.current_price_cents ?? prev[idx].current_price_cents
          ),
          bid_count: Number(payload.bid_count ?? prev[idx].bid_count),
          ends_at: String(payload.ends_at ?? prev[idx].ends_at),
          version: incomingVersion,
        };
        const copy = [...prev];
        copy[idx] = updated;
        return copy;
      });
    });

    const offDeleted = sharedSocket.on("lobby:auctions", "auction_deleted", (payload) => {
      const auctionId = String(payload.auction_id ?? "");
      if (!auctionId) {
        return;
      }
      setAuctions((prev) => prev.filter((a) => a.id !== auctionId));
    });

    void sharedSocket.join("lobby:auctions").catch(() => {
      // Realtime updates activate once WebSocket connection establishes.
    });

    return () => {
      off();
      offDeleted();
      sharedSocket.leave("lobby:auctions");
    };
  }, [user, loadAuctions]);

  return (
    <section className="bp-stack">
      <div className="bp-between">
        <div>
          <h1>Live Auction Lobby</h1>
          <p className="bp-muted">
            Real-time English auctions backed by PostgreSQL escrow and OTP state machines.
          </p>
        </div>
        <div className="bp-row">
          {FILTERS.map((f) => (
            <button
              key={f.label}
              type="button"
              className={
                statusFilter === f.value ? "bp-btn" : "bp-btn bp-btn-secondary"
              }
              onClick={() => setStatusFilter(f.value)}
            >
              {f.label}
            </button>
          ))}
        </div>
      </div>

      {error ? <div className="bp-alert bp-alert-error">{error}</div> : null}

      {loading ? (
        <div className="bp-card">Loading auctions...</div>
      ) : auctions.length === 0 ? (
        <div className="bp-card">
          <p className="bp-muted">
            No auctions match this filter. Admins can create auctions or launch Demo Mode.
          </p>
        </div>
      ) : (
        <div className="bp-grid-3">
          {auctions.map((a) => {
            const remMs = computeRemainingMs(a.ends_at, serverOffsetMs, nowMs);
            return (
              <article key={a.id} className="bp-card bp-stack">
                <div className="bp-between">
                  <span
                    className={
                      a.status === "ACTIVE" ? "bp-badge bp-badge-active" : "bp-badge"
                    }
                  >
                    {formatAuctionStatus(a.status)}
                  </span>
                  <span className="bp-muted">{a.bid_count} bids</span>
                </div>
                <h2>{a.title}</h2>
                <div className="bp-between">
                  <span className="bp-price">
                    {formatMoney(a.current_price_cents, a.currency)}
                  </span>
                  <span className="bp-timer">
                    {formatTimeRemaining(a.status, remMs)}
                  </span>
                </div>
                <Link href={`/auctions/${a.id}`} className="bp-btn">
                  Enter Auction Room
                </Link>
              </article>
            );
          })}
        </div>
      )}
    </section>
  );
}
