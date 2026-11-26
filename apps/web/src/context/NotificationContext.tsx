"use client";

import React, { createContext, useCallback, useContext, useEffect, useState } from "react";
import { apiClient } from "@/lib/api-client";
import type { NotificationItem, UserNotificationEvent } from "@/lib/contracts";
import { sharedSocket } from "@/lib/phoenix-socket";
import { useAuth } from "./AuthContext";

export interface ToastMessage {
  id: string;
  type: NotificationItem["type"];
  title: string;
  body: string;
  auctionId: string;
}

interface NotificationContextValue {
  notifications: NotificationItem[];
  unreadCount: number;
  toasts: ToastMessage[];
  dismissToast: (id: string) => void;
  markRead: (notificationId: string) => Promise<void>;
  markAllRead: () => Promise<void>;
  refresh: () => Promise<void>;
}

const NotificationContext = createContext<NotificationContextValue | null>(null);

export function NotificationProvider({ children }: { children: React.ReactNode }) {
  const { user, refreshWallet } = useAuth();
  const [notifications, setNotifications] = useState<NotificationItem[]>([]);
  const [unreadCount, setUnreadCount] = useState(0);
  const [toasts, setToasts] = useState<ToastMessage[]>([]);

  const refresh = useCallback(async () => {
    if (!user) {
      setNotifications([]);
      setUnreadCount(0);
      return;
    }
    try {
      const data = await apiClient.listNotifications(false);
      setNotifications(data.notifications);
      setUnreadCount(data.unread_count);
    } catch {
      // Transient fetch failure preserves current UI state.
    }
  }, [user]);

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  useEffect(() => {
    if (!user) {
      setNotifications([]);
      setUnreadCount(0);
      setToasts([]);
      return;
    }

    void refresh();
    const topic = `user:${user.user_id}`;

    const off = sharedSocket.on(topic, "user_notification", (raw) => {
      const ev = raw as unknown as UserNotificationEvent;
      const item: NotificationItem = {
        id: ev.notification_id,
        auction_id: ev.auction_id,
        type: ev.type,
        title: ev.title,
        body: ev.body,
        metadata: ev.metadata ?? {},
        read_at: ev.read_at ?? null,
        created_at: ev.created_at,
      };

      setNotifications((prev) => {
        if (prev.some((existing) => existing.id === item.id)) {
          return prev;
        }
        return [item, ...prev];
      });
      setUnreadCount(ev.unread_count);
      setToasts((prev) => [
        {
          id: item.id,
          type: item.type,
          title: item.title,
          body: item.body,
          auctionId: item.auction_id,
        },
        ...prev.slice(0, 4),
      ]);

      if (ev.type === "OUTBID" || ev.type === "AUCTION_WON") {
        void refreshWallet();
      }
    });

    void sharedSocket.join(topic).catch(() => {
      // Initial WS connect retries automatically when realtime-elixir is online.
    });

    return () => {
      off();
      sharedSocket.leave(topic);
    };
  }, [user, refresh, refreshWallet]);

  const markRead = useCallback(async (notificationId: string) => {
    const updated = await apiClient.markNotificationRead(notificationId);
    setNotifications((prev) =>
      prev.map((n) => (n.id === notificationId ? updated : n))
    );
    setUnreadCount((prev) => Math.max(0, prev - 1));
  }, []);

  const markAllRead = useCallback(async () => {
    const res = await apiClient.markAllNotificationsRead();
    const nowIso = new Date().toISOString();
    setNotifications((prev) =>
      prev.map((n) => (n.read_at ? n : { ...n, read_at: nowIso }))
    );
    setUnreadCount(res.unread_count);
  }, []);

  return (
    <NotificationContext.Provider
      value={{
        notifications,
        unreadCount,
        toasts,
        dismissToast,
        markRead,
        markAllRead,
        refresh,
      }}
    >
      {children}
    </NotificationContext.Provider>
  );
}

export function useNotifications(): NotificationContextValue {
  const ctx = useContext(NotificationContext);
  if (!ctx) {
    throw new Error("useNotifications must be used inside NotificationProvider");
  }
  return ctx;
}
