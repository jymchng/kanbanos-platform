import { MemoryRouter } from "react-router-dom";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ToastProvider } from "@/components/feedback/Toast";
import { NotificationBell } from "../NotificationBell";

vi.mock("../notificationHooks", () => ({
  useNotificationStream: () => "live",
  useNotifications: () => ({ data: [], isLoading: false, isError: false }),
  useUnreadCount: () => 0,
  useMarkNotificationRead: () => ({ mutate: vi.fn() }),
  useMarkAllNotificationsRead: () => ({ mutate: vi.fn() }),
}));

function renderBell() {
  render(
    <MemoryRouter>
      <ToastProvider>
        <NotificationBell />
      </ToastProvider>
    </MemoryRouter>,
  );
}

describe("NotificationBell panel", () => {
  it("focuses the dialog, closes on Escape and returns focus to the bell", async () => {
    const user = userEvent.setup();
    renderBell();
    const bell = screen.getByRole("button", { name: /Notifications/ });
    await user.click(bell);

    const panel = screen.getByRole("dialog", { name: "Notifications" });
    expect(document.activeElement).toBe(panel);

    fireEvent.keyDown(window, { key: "Enter" });
    expect(screen.queryByRole("dialog")).toBeTruthy();

    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(bell);
  });
});
