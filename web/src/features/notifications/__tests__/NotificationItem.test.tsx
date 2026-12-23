import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it } from "vitest";
import type { Notification } from "@/lib/api";
import { NotificationItem, isReviewNotification, notificationLink } from "../NotificationItem";

function notification(overrides: Partial<Notification> = {}): Notification {
  return {
    id: "n1",
    tenant_id: "tenant-1",
    recipient_id: "user-1",
    channel: "in_app",
    type: "task.assigned",
    title: "Assigned",
    resource_type: "task",
    resource_id: "task-1",
    read: false,
    created_at: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

describe("notification links", () => {
  it("sends review and approval notifications to the review queue", () => {
    for (const type of ["task.review.requested", "approval.requested", "review_requested"]) {
      const entry = notification({ type });
      expect(isReviewNotification(entry)).toBe(true);
      expect(notificationLink(entry, "ws-1")).toBe("/workspaces/ws-1/review-queue?task=task-1");
    }
  });

  it("keeps other task notifications on the task list", () => {
    const entry = notification({ type: "task.assigned" });
    expect(isReviewNotification(entry)).toBe(false);
    expect(notificationLink(entry, "ws-1")).toBe("/workspaces/ws-1/tasks?task=task-1");
  });

  it("returns null without a workspace or resource", () => {
    expect(notificationLink(notification({ type: "task.review.requested" }), null)).toBeNull();
    expect(notificationLink(notification({ resource_id: "" }), "ws-1")).toBeNull();
  });

  it("maps board and hierarchy resources", () => {
    expect(notificationLink(notification({ resource_type: "board", resource_id: "b1" }), "ws-1")).toBe(
      "/workspaces/ws-1/boards/b1",
    );
    expect(
      notificationLink(notification({ resource_type: "hierarchy_node", resource_id: "h1" }), "ws-1"),
    ).toBe("/workspaces/ws-1/hierarchy?node=h1");
  });

  it("announces unread state in text, not only colour", () => {
    const { unmount } = render(
      <MemoryRouter>
        <NotificationItem notification={notification()} />
      </MemoryRouter>,
    );
    expect(screen.getByText("Unread:")).toBeTruthy();
    unmount();
    render(
      <MemoryRouter>
        <NotificationItem notification={notification({ read: true })} />
      </MemoryRouter>,
    );
    expect(screen.queryByText("Unread:")).toBeNull();
  });
});
