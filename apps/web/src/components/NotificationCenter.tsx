"use client";

import React, { useState } from "react";
import Link from "next/link";
import { useNotifications } from "@/context/NotificationContext";
import { formatMoney } from "@/lib/contracts";

export function NotificationCenter() {
  const { notifications, unreadCount, markRead, markAllRead } = useNotifications();
  const [open, setOpen] = useState(false);

  return (
    <div className="bp-notif-wrap">
      <button
        type="button"
        className="bp-btn bp-btn-secondary"
        aria-label="Notifications"
        aria-expanded={open}
        onClick={() => setOpen((prev) => !prev)}
      >
        Alerts
        {unreadCount > 0 ? (
          <span className="bp-bell-count" data-testid="unread-count">
            {unreadCount}
          </span>
        ) : null}
      </button>

      {open ? (
        <div className="bp-notif-drawer" role="region" aria-label="Notification Center">
          <div className="bp-between">
            <strong>Notifications</strong>
            <button
              type="button"
              className="bp-btn bp-btn-secondary"
              disabled={unreadCount === 0}
              onClick={() => void markAllRead()}
            >
              Mark all read
            </button>
          </div>

          <div className="bp-stack">
            {notifications.length === 0 ? (
              <p className="bp-muted">No notifications yet.</p>
            ) : (
              notifications.map((n) => (
                <div
                  key={n.id}
                  className={
                    n.read_at ? "bp-notif-item" : "bp-notif-item bp-notif-unread"
                  }
                >
                  <div className="bp-between">
                    <span className="bp-badge">{n.type}</span>
                    {!n.read_at ? (
                      <button
                        type="button"
                        className="bp-btn bp-btn-secondary"
                        onClick={() => void markRead(n.id)}
                      >
                        Mark read
                      </button>
                    ) : (
                      <span className="bp-muted">Read</span>
                    )}
                  </div>
                  <p>{n.title}</p>
                  <p className="bp-muted">{n.body}</p>
                  {typeof n.metadata?.escrow_released_cents === "number" ? (
                    <p className="bp-muted">
                      Escrow released:{" "}
                      {formatMoney(n.metadata.escrow_released_cents)}
                    </p>
                  ) : null}
                  <Link
                    href={`/auctions/${n.auction_id}`}
                    className="bp-nav-link"
                    onClick={() => setOpen(false)}
                  >
                    View auction
                  </Link>
                </div>
              ))
            )}
          </div>
        </div>
      ) : null}
    </div>
  );
}
