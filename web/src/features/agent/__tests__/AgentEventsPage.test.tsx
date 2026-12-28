import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { api } from "@/lib/api";
import AgentEventsPage from "../AgentEventsPage";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("follows a subscription with ordinary requests and continues from the last event", async () => {
  const fetchMock = vi.fn();
  vi.stubGlobal("fetch", fetchMock);
  const delivery = (seq: number) => ({
    id: `d${seq}`, event_seq: seq, event_type: `task.step${seq}`, aggregate_type: "task", aggregate_id: "t1",
    actor_type: "human", actor_id: "u1", occurred_at: "2026-12-28T10:00:00Z", delivered_at: "2026-12-28T10:00:00Z", payload: {},
  });
  const polls: string[] = [];
  vi.spyOn(api, "get").mockImplementation(async (path: string) => {
    if (path.startsWith("/agent/subscriptions")) {
      return { data: [{ id: "s1", name: "Mine", event_types: [], status: "active", cursor: 0, pending_deliveries: 0, lag_events: 0 }] };
    }
    polls.push(path);
    const seq = polls.length;
    return { data: { subscription_id: "s1", events: seq <= 2 ? [delivery(seq)] : [], next_cursor: seq, has_more: seq === 1 } };
  });

  render(<MemoryRouter><AgentEventsPage /></MemoryRouter>);

  expect((await screen.findAllByText("task.step2")).length).toBeGreaterThan(0);
  expect(screen.getAllByText("task.step1").length).toBeGreaterThan(0);
  await waitFor(() => expect(polls.length).toBeGreaterThanOrEqual(2));
  expect(polls[0]).not.toContain("cursor=");
  expect(polls[1]).toContain("cursor=1");
  expect(fetchMock).not.toHaveBeenCalled();
});
