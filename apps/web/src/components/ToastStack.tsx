"use client";

import React from "react";
import Link from "next/link";
import { useNotifications } from "@/context/NotificationContext";

export function ToastStack() {
  const { toasts, dismissToast } = useNotifications();

  if (toasts.length === 0) {
    return null;
  }

  return (
    <div className="bp-toast-stack" aria-live="polite">
      {toasts.map((toast) => (
        <div key={toast.id} className="bp-toast" role="status">
          <div className="bp-between">
            <span className="bp-badge bp-badge-warn">{toast.type}</span>
            <button
              type="button"
              className="bp-btn bp-btn-secondary"
              onClick={() => dismissToast(toast.id)}
            >
              Dismiss
            </button>
          </div>
          <p>{toast.title}</p>
          <p className="bp-muted">{toast.body}</p>
          <Link href={`/auctions/${toast.auctionId}`} className="bp-nav-link">
            Open room
          </Link>
        </div>
      ))}
    </div>
  );
}
