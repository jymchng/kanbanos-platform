import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { OfflineBanner } from "@/features/shell/OfflineBanner";
import { useOfflineMutation, useOnlineStatus } from "./offline";

function OnlineProbe() {
  const online = useOnlineStatus();
  return <span data-testid="online">{online ? "online" : "offline"}</span>;
}

function renderProbe(ui: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

afterEach(() => {
  act(() => onlineManager.setOnline(true));
});

describe("offline state", () => {
  it("tracks online/offline transitions", () => {
    render(<OnlineProbe />);
    expect(screen.getByTestId("online").textContent).toBe("online");

    act(() => onlineManager.setOnline(false));
    expect(screen.getByTestId("online").textContent).toBe("offline");

    act(() => onlineManager.setOnline(true));
    expect(screen.getByTestId("online").textContent).toBe("online");
  });

  it("shows the banner only while offline", () => {
    render(<OfflineBanner />);
    expect(screen.queryByRole("status")).toBeNull();

    act(() => onlineManager.setOnline(false));
    expect(screen.getByRole("status").textContent).toMatch(/offline/i);

    act(() => onlineManager.setOnline(true));
    expect(screen.queryByRole("status")).toBeNull();
  });
});

describe("useOfflineMutation", () => {
  const calls: string[] = [];

  function MutationProbe() {
    const mutation = useOfflineMutation({
      mutationKey: ["offline-test"],
      mutationFn: async (value: string) => {
        calls.push(value);
        return value;
      },
    });
    return (
      <button type="button" onClick={() => mutation.mutate("action")}>
        {mutation.isOffline ? "offline" : "online"}
      </button>
    );
  }

  it("queues one action while offline and clears the queue on reconnect", async () => {
    calls.length = 0;
    act(() => onlineManager.setOnline(false));
    renderProbe(<MutationProbe />);

    const button = screen.getByRole("button");
    expect(button.textContent).toBe("offline");
    const user = userEvent.setup();
    await user.click(button);
    await user.click(button);
    await user.click(button);

    // The mutation is paused, not executed, and repeats are dropped.
    expect(calls).toEqual([]);

    act(() => onlineManager.setOnline(true));
    await waitFor(() => expect(calls).toEqual(["action"]));
    expect(button.textContent).toBe("online");
  });
});
