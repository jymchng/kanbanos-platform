import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { backoffDelay, BASE_RETRY_DELAY_MS, MAX_RETRY_DELAY_MS, wsClient } from "./ws";

/** Minimal stand-in for the browser WebSocket, driven by the test as the server. */
class FakeSocket {
  static OPEN = 1;
  static instances: FakeSocket[] = [];

  readyState = 0;
  sent: Record<string, unknown>[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((message: { data: string }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(public url: string) {
    FakeSocket.instances.push(this);
  }

  send(data: string): void {
    this.sent.push(JSON.parse(data) as Record<string, unknown>);
  }

  close(): void {
    if (this.readyState === 3) return;
    this.readyState = 3;
    this.onclose?.({ code: 1000 });
  }

  // server side
  serverOpen(): void {
    this.readyState = FakeSocket.OPEN;
    this.onopen?.();
  }

  serverSend(message: unknown): void {
    this.onmessage?.({ data: JSON.stringify(message) });
  }

  serverClose(code = 1006): void {
    this.readyState = 3;
    this.onclose?.({ code });
  }
}

function event(seq: number) {
  return { type: "event", seq, event: { type: "task.updated", aggregate_type: "task", aggregate_id: `t${seq}` } };
}

describe("backoffDelay", () => {
  it("grows exponentially with equal jitter and is capped", () => {
    expect(backoffDelay(0, () => 0)).toBe(BASE_RETRY_DELAY_MS / 2);
    expect(backoffDelay(0, () => 1)).toBe(BASE_RETRY_DELAY_MS);
    expect(backoffDelay(1, () => 0.5)).toBe(1_500);
    expect(backoffDelay(10, () => 1)).toBe(MAX_RETRY_DELAY_MS);
    expect(backoffDelay(10, () => 0)).toBe(MAX_RETRY_DELAY_MS / 2);
    expect(backoffDelay(1_000, () => 1)).toBe(MAX_RETRY_DELAY_MS);
  });

  it("stays between half the ceiling and the cap for every attempt", () => {
    for (let attempt = 0; attempt < 12; attempt++) {
      const ceiling = Math.min(MAX_RETRY_DELAY_MS, BASE_RETRY_DELAY_MS * 2 ** attempt);
      for (const roll of [0, 0.25, 0.5, 0.75, 0.999]) {
        const delay = backoffDelay(attempt, () => roll);
        expect(delay).toBeGreaterThanOrEqual(Math.floor(ceiling / 2));
        expect(delay).toBeLessThanOrEqual(ceiling);
      }
    }
  });
});

describe("wsClient", () => {
  beforeEach(() => {
    vi.stubGlobal("WebSocket", FakeSocket);
    FakeSocket.instances = [];
  });

  afterEach(() => {
    wsClient.disconnect();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it("keeps a single socket per tab, including while a retry is pending", async () => {
    vi.useFakeTimers();
    vi.spyOn(Math, "random").mockReturnValue(0);
    wsClient.connect("token");
    wsClient.connect("token");
    wsClient.subscribe(["all"]);
    expect(FakeSocket.instances).toHaveLength(1);

    FakeSocket.instances[0].serverOpen();
    FakeSocket.instances[0].serverClose();
    expect(wsClient.getState()).toBe("reconnecting");
    // A second connect during the backoff wait must not open another socket.
    wsClient.connect("token");
    expect(FakeSocket.instances).toHaveLength(1);

    await vi.advanceTimersByTimeAsync(backoffDelay(0, () => 0));
    expect(FakeSocket.instances).toHaveLength(2);
  });

  it("reconnects and replays from the last cursor without losing events", async () => {
    vi.useFakeTimers();
    vi.spyOn(Math, "random").mockReturnValue(0);
    const received: number[] = [];
    wsClient.onEvent((evt) => {
      if (typeof evt.seq === "number") received.push(evt.seq);
    });

    wsClient.connect("token");
    const first = FakeSocket.instances[0];
    first.serverOpen();
    wsClient.subscribe(["board"], ["board-1"]);
    // Events 1 and 2 arrive live.
    first.serverSend(event(1));
    first.serverSend(event(2));
    expect(received).toEqual([1, 2]);

    // The socket dies; events 3 and 4 are committed while it is down.
    first.serverClose();
    await vi.advanceTimersByTimeAsync(backoffDelay(0, () => 0));
    const second = FakeSocket.instances[1];
    expect(second).toBeDefined();
    second.serverOpen();

    // Resubscribe first, then resume from the last seen event.
    expect(second.sent).toEqual([
      { type: "subscribe", types: ["board"], ids: ["board-1"] },
      { type: "replay", replay: { since_seq: 2 } },
    ]);
    // The server replays the backlog and continues live.
    second.serverSend(event(3));
    second.serverSend(event(4));
    expect(received).toEqual([1, 2, 3, 4]);
  });

  it("marks an event about something that is out of sight now", () => {
    const seen: (boolean | undefined)[] = [];
    const off = wsClient.onEvent((evt) => seen.push(evt.removed));
    wsClient.connect("token");
    FakeSocket.instances[0].serverOpen();
    FakeSocket.instances[0].serverSend({ ...event(1), removed: true });
    FakeSocket.instances[0].serverSend(event(2));
    expect(seen).toEqual([true, undefined]);
    off();
  });

  it("surfaces a replay-window notice with the cursor the server confirmed", () => {
    const notices: unknown[] = [];
    wsClient.onReplayWindowExceeded((notice) => notices.push(notice));
    wsClient.connect("token");
    const socket = FakeSocket.instances[0];
    socket.serverOpen();
    socket.serverSend(event(7));
    socket.serverSend({ type: "replay_window_exceeded", since_seq: 2, last_seq: 5_000, window: 5_000 });

    expect(notices).toEqual([{ sinceSeq: 2, lastSeq: 5_000, window: 5_000 }]);
    expect(wsClient.getLastSeq()).toBe(5_000);
    expect(wsClient.getReplayWindowNotice()).toEqual({ sinceSeq: 2, lastSeq: 5_000, window: 5_000 });
  });

  it("reports offline while the network is down and reconnects when it returns", () => {
    const online = vi.spyOn(navigator, "onLine", "get").mockReturnValue(true);
    wsClient.connect("token");
    FakeSocket.instances[0].serverOpen();

    online.mockReturnValue(false);
    window.dispatchEvent(new Event("offline"));
    expect(wsClient.getState()).toBe("offline");

    online.mockReturnValue(true);
    window.dispatchEvent(new Event("online"));
    expect(wsClient.getState()).toBe("reconnecting");
    expect(FakeSocket.instances).toHaveLength(2);
  });
});
