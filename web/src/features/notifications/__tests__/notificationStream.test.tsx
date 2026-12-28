import { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { wsClient } from "@/lib/ws";
import { useNotificationStream } from "../notificationHooks";

class FakeSocket {
  static OPEN = 1;
  static all: FakeSocket[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((message: { data: string }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  constructor() {
    FakeSocket.all.push(this);
  }
  send() {}
  close() {}
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  drop() {
    this.readyState = 3;
    this.onclose?.({ code: 1006 });
  }
}

const lastSocket = () => FakeSocket.all[FakeSocket.all.length - 1];
const fetchMock = vi.fn();
let refreshes = 0;

function start() {
  const client = new QueryClient();
  refreshes = 0;
  vi.spyOn(client, "invalidateQueries").mockImplementation(async (filters) => {
    if (filters?.queryKey?.[0] === "notifications") refreshes += 1;
  });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const hook = renderHook(() => useNotificationStream(), { wrapper });
  act(() => wsClient.connect("token"));
  return hook;
}

beforeEach(() => {
  vi.useFakeTimers();
  FakeSocket.all = [];
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("fetch", fetchMock.mockReset());
});

afterEach(() => {
  wsClient.disconnect();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("refreshes when the socket delivers a notification and opens no HTTP stream", () => {
  const { result } = start();
  act(() => lastSocket().open());
  expect(result.current).toBe("live");
  expect(refreshes).toBe(0);
  act(() => lastSocket().onmessage?.({ data: JSON.stringify({ type: "notification", payload: { id: "n1" } }) }));
  expect(refreshes).toBe(1);
  act(() => vi.advanceTimersByTime(120_000));
  expect(refreshes).toBe(1);
  expect(fetchMock).not.toHaveBeenCalled();
});

it("refreshes once after a reconnect", () => {
  const { result } = start();
  act(() => lastSocket().open());
  act(() => lastSocket().drop());
  expect(result.current).toBe("connecting");
  expect(refreshes).toBe(0);
  act(() => vi.advanceTimersByTime(2_000));
  expect(FakeSocket.all).toHaveLength(2);
  act(() => lastSocket().open());
  expect(result.current).toBe("live");
  expect(refreshes).toBe(1);
  act(() => vi.advanceTimersByTime(120_000));
  expect(refreshes).toBe(1);
});

it("polls while the socket cannot connect and stops once it does", () => {
  const { result, unmount } = start();
  // A proxy that blocks the upgrade: every attempt closes at once.
  for (let second = 0; second < 61; second += 1) {
    act(() => {
      if (lastSocket().readyState === 0) lastSocket().drop();
      vi.advanceTimersByTime(1_000);
    });
  }
  expect(result.current).toBe("polling");
  expect(refreshes).toBe(2);
  while (lastSocket().readyState !== 0) act(() => vi.advanceTimersByTime(1_000));
  const before = refreshes;
  act(() => lastSocket().open());
  expect(result.current).toBe("live");
  expect(refreshes).toBe(before + 1);
  act(() => vi.advanceTimersByTime(120_000));
  expect(refreshes).toBe(before + 1);
  unmount();
});
