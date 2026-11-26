"use client";

import React, { useEffect, useState } from "react";
import { apiClient } from "@/lib/api-client";
import { formatMoney, type WalletLedgerEntry } from "@/lib/contracts";
import { useAuth } from "@/context/AuthContext";

export default function WalletPage() {
  const { user, wallet } = useAuth();
  const [entries, setEntries] = useState<WalletLedgerEntry[]>([]);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!user) {
      return;
    }
    void apiClient
      .getWalletLedger()
      .then((res) => setEntries(res.entries))
      .catch((err) =>
        setError(err instanceof Error ? err.message : "Failed to load wallet ledger")
      );
  }, [user]);

  if (!user) {
    return <div className="bp-card">Sign in to view your wallet and escrow ledger.</div>;
  }

  return (
    <section className="bp-stack">
      <h1>Wallet & Escrow Ledger</h1>
      {error ? <div className="bp-alert bp-alert-error">{error}</div> : null}

      {wallet ? (
        <div className="bp-grid-2">
          <div className="bp-card">
            <span className="bp-label">Available Balance</span>
            <div className="bp-price">
              {formatMoney(wallet.available_cents, wallet.currency)}
            </div>
          </div>
          <div className="bp-card">
            <span className="bp-label">Locked in Active Escrow</span>
            <div className="bp-price">
              {formatMoney(wallet.locked_cents, wallet.currency)}
            </div>
          </div>
        </div>
      ) : null}

      <div className="bp-card bp-stack">
        <h2>Double-Entry Ledger</h2>
        <table className="bp-table">
          <thead>
            <tr>
              <th>Type</th>
              <th>Available Delta</th>
              <th>Locked Delta</th>
              <th>Available After</th>
              <th>Locked After</th>
              <th>Time</th>
            </tr>
          </thead>
          <tbody>
            {entries.map((entry) => (
              <tr key={entry.id}>
                <td>{entry.entry_type}</td>
                <td>{formatMoney(entry.delta_available_cents)}</td>
                <td>{formatMoney(entry.delta_locked_cents)}</td>
                <td>{formatMoney(entry.balance_available_after)}</td>
                <td>{formatMoney(entry.balance_locked_after)}</td>
                <td>{new Date(entry.created_at).toLocaleString()}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
