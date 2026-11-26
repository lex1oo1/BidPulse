"use client";

import React from "react";
import Link from "next/link";
import { useAuth } from "@/context/AuthContext";
import { formatMoney } from "@/lib/contracts";
import { NotificationCenter } from "./NotificationCenter";

export function Navbar() {
  const { user, wallet, logout } = useAuth();

  return (
    <header className="bp-nav">
      <div className="bp-nav-inner">
        <nav className="bp-nav-left" aria-label="Main navigation">
          <Link href="/" className="bp-brand">
            BidPulse
          </Link>
          <Link href="/" className="bp-nav-link">
            Lobby
          </Link>
          {user ? (
            <Link href="/wallet" className="bp-nav-link">
              Wallet
            </Link>
          ) : null}
          {user?.role === "admin" ? (
            <Link href="/admin" className="bp-nav-link">
              Admin & Demo
            </Link>
          ) : null}
        </nav>

        <div className="bp-nav-right">
          {user && wallet ? (
            <span className="bp-badge bp-badge-active">
              Avail: {formatMoney(wallet.available_cents, wallet.currency)} | Locked:{" "}
              {formatMoney(wallet.locked_cents, wallet.currency)}
            </span>
          ) : null}

          {user ? (
            <>
              <NotificationCenter />
              <span className="bp-muted">{user.display_name}</span>
              <button
                type="button"
                className="bp-btn bp-btn-secondary"
                onClick={() => void logout()}
              >
                Sign out
              </button>
            </>
          ) : (
            <Link href="/login" className="bp-btn">
              Sign in
            </Link>
          )}
        </div>
      </div>
    </header>
  );
}
