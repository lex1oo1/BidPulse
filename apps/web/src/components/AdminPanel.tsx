"use client";

import React, { useCallback, useEffect, useState } from "react";
import { apiClient } from "@/lib/api-client";
import {
  AUCTION_CONDITIONS,
  formatAuctionStatus,
  formatMoney,
  type Auction,
  type AuctionCondition,
  type AuditLogEntry,
  type DemoStatus,
} from "@/lib/contracts";
import { useAuth } from "@/context/AuthContext";

export function AdminPanel() {
  const { user, loading: authLoading } = useAuth();
  const [auctions, setAuctions] = useState<Auction[]>([]);
  const [demoStatus, setDemoStatus] = useState<DemoStatus | null>(null);
  const [auditLogs, setAuditLogs] = useState<AuditLogEntry[]>([]);
  const [cancelTarget, setCancelTarget] = useState<Auction | null>(null);
  const [feedback, setFeedback] = useState<{ kind: "error" | "success"; text: string } | null>(
    null
  );

  // Create auction form
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [condition, setCondition] = useState<"" | AuctionCondition>("");
  const [startingDollars, setStartingDollars] = useState("25.00");
  const [incrementDollars, setIncrementDollars] = useState("5.00");
  const [durationMinutes, setDurationMinutes] = useState("10");

  // Demo mode form
  const [demoAuctions, setDemoAuctions] = useState("3");
  const [demoBots, setDemoBots] = useState("6");
  const [demoPace, setDemoPace] = useState<"slow" | "normal" | "intense">("normal");

  const loadAdminData = useCallback(async () => {
    if (user?.role !== "admin") {
      return;
    }
    try {
      const [auctionData, logsData] = await Promise.all([
        apiClient.listAuctions(),
        apiClient.auditLogs(),
      ]);
      setAuctions(auctionData.auctions);
      setAuditLogs(logsData.entries);
    } catch (err) {
      setFeedback({
        kind: "error",
        text: err instanceof Error ? err.message : "Failed to load admin data",
      });
    }

    try {
      const ds = await apiClient.demoStatus();
      setDemoStatus(ds);
    } catch {
      setDemoStatus(null);
    }
  }, [user]);

  useEffect(() => {
    void loadAdminData();
  }, [loadAdminData]);

  useEffect(() => {
    if (user?.role !== "admin") {
      return;
    }
    const timer = setInterval(() => {
      void apiClient
        .demoStatus()
        .then(setDemoStatus)
        .catch(() => { });
    }, 3000);
    return () => clearInterval(timer);
  }, [user]);

  if (authLoading) {
    return <div className="bp-card">Checking administrator session...</div>;
  }

  if (!user || user.role !== "admin") {
    return (
      <div className="bp-alert bp-alert-error">
        Admin privileges are required to access this workspace.
      </div>
    );
  }

  const handleCreateAuction = async (e: React.FormEvent) => {
    e.preventDefault();
    setFeedback(null);
    if (!condition) {
      setFeedback({ kind: "error", text: "Please select an item condition." });
      return;
    }
    const startMs = Date.now();
    const durationMs = Math.max(1, Number.parseInt(durationMinutes, 10) || 10) * 60_000;
    try {
      await apiClient.createAuction(
        {
          title,
          description,
          condition,
          currency: "USD",
          starting_price_cents: Math.round(Number.parseFloat(startingDollars) * 100),
          min_increment_cents: Math.round(Number.parseFloat(incrementDollars) * 100),
          starts_at: new Date(startMs).toISOString(),
          ends_at: new Date(startMs + durationMs).toISOString(),
          anti_snipe_window_seconds: 10,
          anti_snipe_extend_seconds: 15,
          max_extensions: 20,
        },
        crypto.randomUUID()
      );
      setTitle("");
      setDescription("");
      setCondition("");
      setFeedback({ kind: "success", text: "Auction created." });
      await loadAdminData();
    } catch (err) {
      setFeedback({
        kind: "error",
        text: err instanceof Error ? err.message : "Failed to create auction",
      });
    }
  };

  const confirmCancelAuction = async () => {
    if (!cancelTarget) {
      return;
    }
    setFeedback(null);
    try {
      await apiClient.cancelAuction(cancelTarget.id, crypto.randomUUID());
      setFeedback({ kind: "success", text: `Cancelled "${cancelTarget.title}".` });
      setCancelTarget(null);
      await loadAdminData();
    } catch (err) {
      setFeedback({
        kind: "error",
        text: err instanceof Error ? err.message : "Failed to cancel auction",
      });
      setCancelTarget(null);
    }
  };

  const handleStartDemo = async (e: React.FormEvent) => {
    e.preventDefault();
    setFeedback(null);
    try {
      const ds = await apiClient.startDemo({
        auction_count: Number.parseInt(demoAuctions, 10) || 3,
        bot_count: Number.parseInt(demoBots, 10) || 6,
        pace: demoPace,
      });
      setDemoStatus(ds);
      setFeedback({ kind: "success", text: "Demo Mode started." });
      await loadAdminData();
    } catch (err) {
      setFeedback({
        kind: "error",
        text: err instanceof Error ? err.message : "Failed to start Demo Mode",
      });
    }
  };

  const handleStopDemo = async () => {
    setFeedback(null);
    try {
      const ds = await apiClient.stopDemo();
      setDemoStatus(ds);
      setFeedback({ kind: "success", text: "Demo Mode stopped." });
    } catch (err) {
      setFeedback({
        kind: "error",
        text: err instanceof Error ? err.message : "Failed to stop Demo Mode",
      });
    }
  };

  return (
    <section className="bp-stack">
      <h1>Admin & Demo Control Panel</h1>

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
        <form onSubmit={handleCreateAuction} className="bp-card bp-stack">
          <h2>Create Auction</h2>
          <div>
            <label className="bp-label" htmlFor="auction-title">
              Title
            </label>
            <input
              id="auction-title"
              required
              minLength={3}
              className="bp-input"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
          </div>
          <div>
              <label className="bp-label" htmlFor="auction-condition">
                Condition
              </label>
              <select
                id="auction-condition"
                required
                className="bp-select"
                value={condition}
                onChange={(e) => setCondition(e.target.value as "" | AuctionCondition)}
              >
                <option value="" disabled>
                  Select condition...
                </option>
                {AUCTION_CONDITIONS.map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </select>
          </div>
          <div>
            <div className="bp-between">
              <label className="bp-label" htmlFor="auction-desc">
                Description
              </label>
              <span className="bp-muted">{description.length}/200</span>
            </div>
            <textarea
              id="auction-desc"
              rows={2}
              maxLength={200}
              placeholder="No description provided"
              className="bp-textarea"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </div>
          <div className="bp-row">
            <div>
              <label className="bp-label" htmlFor="start-price">
                Starting Price (USD)
              </label>
              <input
                id="start-price"
                type="number"
                step="0.01"
                min="1"
                className="bp-input"
                value={startingDollars}
                onChange={(e) => setStartingDollars(e.target.value)}
              />
            </div>
            <div>
              <label className="bp-label" htmlFor="min-inc">
                Min Increment (USD)
              </label>
              <input
                id="min-inc"
                type="number"
                step="0.01"
                min="0.01"
                className="bp-input"
                value={incrementDollars}
                onChange={(e) => setIncrementDollars(e.target.value)}
              />
            </div>
            <div>
              <label className="bp-label" htmlFor="dur-min">
                Duration (min)
              </label>
              <input
                id="dur-min"
                type="number"
                min="1"
                className="bp-input"
                value={durationMinutes}
                onChange={(e) => setDurationMinutes(e.target.value)}
              />
            </div>
          </div>
          <button type="submit" className="bp-btn">
            Publish Auction
          </button>
        </form>

        <form onSubmit={handleStartDemo} className="bp-card bp-stack">
          <div className="bp-between">
            <h2>Demo Mode Bot Fleet</h2>
            <span
              className={
                demoStatus?.running ? "bp-badge bp-badge-active" : "bp-badge"
              }
            >
              {demoStatus?.running ? "RUNNING" : "IDLE"}
            </span>
          </div>
          <p className="bp-muted">
            Spawns isolated Go bots over real Phoenix WebSockets with Aggressive, Sniper, and
            Conservative bidding strategies.
          </p>
          <div className="bp-row">
            <div>
              <label className="bp-label" htmlFor="demo-n">
                Auctions (N)
              </label>
              <input
                id="demo-n"
                type="number"
                min="1"
                max="20"
                className="bp-input"
                value={demoAuctions}
                onChange={(e) => setDemoAuctions(e.target.value)}
              />
            </div>
            <div>
              <label className="bp-label" htmlFor="demo-m">
                Bots (M)
              </label>
              <input
                id="demo-m"
                type="number"
                min="1"
                max="100"
                className="bp-input"
                value={demoBots}
                onChange={(e) => setDemoBots(e.target.value)}
              />
            </div>
            <div>
              <label className="bp-label" htmlFor="demo-pace">
                Pace
              </label>
              <select
                id="demo-pace"
                className="bp-select"
                value={demoPace}
                onChange={(e) =>
                  setDemoPace(e.target.value as "slow" | "normal" | "intense")
                }
              >
                <option value="slow">Slow</option>
                <option value="normal">Normal</option>
                <option value="intense">Intense</option>
              </select>
            </div>
          </div>
          <div className="bp-row">
            <button type="submit" className="bp-btn" disabled={demoStatus?.running}>
              Start Demo
            </button>
            <button
              type="button"
              className="bp-btn bp-btn-danger"
              disabled={!demoStatus?.running}
              onClick={() => void handleStopDemo()}
            >
              Stop Demo
            </button>
          </div>
          {demoStatus ? (
            <div className="bp-alert">
              Active bots: <strong>{demoStatus.active_bots}</strong> | Active auctions:{" "}
              <strong>{demoStatus.active_auctions}</strong> | Bids sent:{" "}
              <strong>{demoStatus.bids_submitted}</strong>
            </div>
          ) : (
            <p className="bp-muted">Bot Fleet status appears when bot-fleet is connected.</p>
          )}
        </form>
      </div>

      <div className="bp-card bp-stack">
        <h2>Manage Auctions</h2>
        <table className="bp-table">
          <thead>
            <tr>
              <th>Title</th>
              <th>Status</th>
              <th>Price</th>
              <th>Bids</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {auctions.map((a) => (
              <tr key={a.id}>
                <td>{a.title}</td>
                <td>{formatAuctionStatus(a.status)}</td>
                <td>{formatMoney(a.current_price_cents, a.currency)}</td>
                <td>{a.bid_count}</td>
                <td>
                  {a.status === "ACTIVE" || a.status === "SCHEDULED" ? (
                    <button
                      type="button"
                      className="bp-btn bp-btn-danger"
                      onClick={() => setCancelTarget(a)}
                    >
                      Cancel
                    </button>
                  ) : (
                    <span className="bp-muted">—</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <div className="bp-card bp-stack">
        <h2>Recent Audit Logs</h2>
        <table className="bp-table">
          <thead>
            <tr>
              <th>Action</th>
              <th>Role</th>
              <th>Resource</th>
              <th>Timestamp</th>
            </tr>
          </thead>
          <tbody>
            {auditLogs.map((log) => (
              <tr key={log.id}>
                <td>{log.action}</td>
                <td>{log.actor_role}</td>
                <td>{log.resource_type}</td>
                <td>{new Date(log.created_at).toLocaleString()}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {cancelTarget ? (
        <div className="bp-modal-backdrop" role="dialog" aria-modal="true">
          <div className="bp-modal bp-stack">
            <h3>Cancel Auction?</h3>
            <p className="bp-muted">
              Cancel &ldquo;{cancelTarget.title}&rdquo; and release held escrow back to the
              highest bidder?
            </p>
            <div className="bp-row">
              <button
                type="button"
                className="bp-btn bp-btn-danger"
                onClick={() => void confirmCancelAuction()}
              >
                Confirm Cancel
              </button>
              <button
                type="button"
                className="bp-btn bp-btn-secondary"
                onClick={() => setCancelTarget(null)}
              >
                Keep Running
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </section>
  );
}
