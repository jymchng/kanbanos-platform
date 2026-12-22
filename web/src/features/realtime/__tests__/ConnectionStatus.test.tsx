import { describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ConnectionStatus, ConnectionStatusView } from "../ConnectionStatus";

const { statusListeners, replayListeners } = vi.hoisted(() => ({
  statusListeners: new Set<(state: "connected" | "reconnecting" | "offline") => void>(),
  replayListeners: new Set<(notice: { sinceSeq: number; lastSeq: number; window: number }) => void>(),
}));

vi.mock("@/lib/ws", () => ({
  wsClient: {
    getState: () => "reconnecting",
    getReplayWindowNotice: () => null,
    onStatus: (listener: (state: "connected" | "reconnecting" | "offline") => void) => {
      statusListeners.add(listener);
      listener("reconnecting");
      return () => statusListeners.delete(listener);
    },
    onReplayWindowExceeded: (listener: (notice: { sinceSeq: number; lastSeq: number; window: number }) => void) => {
      replayListeners.add(listener);
      return () => replayListeners.delete(listener);
    },
  },
}));

describe("ConnectionStatusView", () => {
  it.each([
    ["connected", "Live updates connected"],
    ["reconnecting", "Reconnecting to live updates"],
    ["offline", "Live updates offline"],
  ] as const)("announces the %s state accessibly", (state, label) => {
    render(<ConnectionStatusView state={state} />);
    const status = screen.getByRole("status");
    // The live region's text is what a screen reader announces; the visible
    // short label is aria-hidden so it is not read twice.
    expect(status.textContent).toContain(label);
  });

  it("offers a keyboard-operable reload when the replay window was exceeded", async () => {
    const onReload = vi.fn();
    const user = userEvent.setup();
    render(
      <ConnectionStatusView
        state="connected"
        replayNotice={{ sinceSeq: 2, lastSeq: 5_000, window: 5_000 }}
        onReload={onReload}
      />,
    );
    const button = screen.getByRole("button", { name: "Reload to catch up" });
    await user.tab();
    expect(document.activeElement).toBe(button);
    await user.keyboard("{Enter}");
    expect(onReload).toHaveBeenCalledTimes(1);
    await user.click(button);
    expect(onReload).toHaveBeenCalledTimes(2);
  });

  it("shows no reload action without a replay-window notice", () => {
    render(<ConnectionStatusView state="connected" />);
    expect(screen.queryByRole("button")).toBeNull();
  });
});

describe("ConnectionStatus", () => {
  it("follows the socket client's state", () => {
    render(<ConnectionStatus />);
    expect(screen.getByText("Reconnecting to live updates")).toBeTruthy();

    act(() => {
      statusListeners.forEach((listener) => listener("offline"));
    });
    expect(screen.getByText("Live updates offline")).toBeTruthy();
  });
});
