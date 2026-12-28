import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { ToastProvider } from "@/components/feedback/Toast";
import NotificationsPage from "../NotificationsPage";

vi.mock("../notificationHooks", () => {
  const action = () => ({ mutate: vi.fn(), isPending: false });
  const item = (id: string, title: string, created_at: string) => ({
    id,
    title,
    created_at,
    body: "",
    type: "task.assigned",
    channel: "in_app",
    read: true,
    resource_type: "task",
    resource_id: "e18a5b27-0000-4000-8000-000000000001",
  });
  return {
    useNotifications: () => ({
      data: [
        item("n2", "#4 Fix login was reopened", "2026-01-02T00:00:00Z"),
        item("n1", "Task assigned to you", "2026-01-01T00:00:00Z"),
      ],
      isLoading: false,
      isError: false,
    }),
    useUnreadCount: () => 0,
    useInboxGroups: () => ({ data: [] }),
    useNotificationMutes: () => ({ data: [] }),
    useMarkNotificationRead: action,
    useMarkAllNotificationsRead: action,
    useMarkInboxGroupRead: action,
    useMuteNotificationResource: action,
    useUnmuteNotificationResource: action,
  };
});

it("heads a card's notifications with the newest title, not with its id, and keeps old titles", () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <ToastProvider>
          <NotificationsPage />
        </ToastProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(screen.getByRole("button", { name: /#4 Fix login was reopened/, expanded: true })).toBeTruthy();
  expect(screen.getByText("Task assigned to you")).toBeTruthy();
  expect(document.body.textContent).not.toContain("e18a5b27");
});
