import React from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { NotificationCenter } from "@/components/NotificationCenter";

const markReadMock = vi.fn().mockResolvedValue(undefined);
const markAllReadMock = vi.fn().mockResolvedValue(undefined);

vi.mock("@/context/NotificationContext", () => ({
  useNotifications: () => ({
    unreadCount: 1,
    toasts: [],
    dismissToast: vi.fn(),
    refresh: vi.fn(),
    markRead: markReadMock,
    markAllRead: markAllReadMock,
    notifications: [
      {
        id: "notif-1",
        auction_id: "auc-1",
        type: "OUTBID",
        title: "Outbid <script>alert(1)</script>",
        body: "Escrow released back to available balance.",
        metadata: { escrow_released_cents: 2500 },
        read_at: null,
        created_at: "2026-11-26T12:00:00Z",
      },
    ],
  }),
}));

describe("NotificationCenter", () => {
  it("shows unread count, escapes XSS payloads via React JSX, and marks read", () => {
    const { container } = render(<NotificationCenter />);
    expect(screen.getByTestId("unread-count")).toHaveTextContent("1");

    fireEvent.click(screen.getByRole("button", { name: /Notifications/i }));

    expect(screen.getByText("Outbid <script>alert(1)</script>")).toBeInTheDocument();
    expect(container.querySelector("script")).toBeNull();
    expect(screen.getByText(/Escrow released: \$25\.00/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Mark read" }));
    expect(markReadMock).toHaveBeenCalledWith("notif-1");

    fireEvent.click(screen.getByRole("button", { name: "Mark all read" }));
    expect(markAllReadMock).toHaveBeenCalledTimes(1);
  });
});
