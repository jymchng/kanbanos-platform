// Integration test between the WebSocket client and a protocol-faithful
// server: the server keeps a card-event log, remembers each connection's
// cursor and replays everything above the cursor after a reconnect. The
// client only has to resubscribe and ask for the replay; if it stops doing
// that, events committed while the socket was down are lost and this test
// fails.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { backoffDelay, wsClient } from "./ws";

interface CardEvent {
  seq: number;
  type: string;
  aggregate_type: string;
  aggregate_id: string;
}

interface ClientMessage {
  type: string;
  types?: string[];
  ids?: string[];
  replay?: { since_seq: number };
  [key: string]: unknown;
}

/** The card-event log plus every connection the client opened. */
class FakeHub {
  events: CardEvent[] = [];
  sockets: FakeSocket[] = [];
  /** Runs once a replay has started, before its backlog is sent. */
  onReplayStarted?: (socket: FakeSocket) => void;
  private head = 0;

  /** Appends a card event and pushes it to subscribed connections. */
  publish(type: string, cardId: string): CardEvent {
    const event: CardEvent = {
      seq: ++this.head,
      type,
      aggregate_type: "task",
      aggregate_id: cardId,
    };
    this.events.push(event);
    for (const socket of this.sockets) {
      if (socket.readyState === FakeSocket.OPEN) socket.onLive(event);
    }
    return event;
  }

  /** Replays the tenant log above sinceSeq, in sequence order. */
  replay(socket: FakeSocket, sinceSeq: number): void {
    socket.beginReplay(sinceSeq);
    this.onReplayStarted?.(socket);
    for (const event of this.events) {
      if (event.seq > sinceSeq) socket.deliver(event);
    }
    socket.endReplay();
  }
}

/** Minimal browser WebSocket driven by FakeHub as the server. */
class FakeSocket {
  static OPEN = 1;
  static instances: FakeSocket[] = [];

  readyState = 0;
  sent: ClientMessage[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((message: { data: string }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: (() => void) | null = null;

  private types: string[] = [];
  private ids: string[] = [];
  private cursor = 0;
  private replaying = false;
  private held: CardEvent[] = [];

  constructor(
    private hub: FakeHub,
    public url: string,
  ) {
    FakeSocket.instances.push(this);
    hub.sockets.push(this);
  }

  // -- client side ---------------------------------------------------------

  send(data: string): void {
    const message = JSON.parse(data) as ClientMessage;
    this.sent.push(message);
    switch (message.type) {
      case "subscribe":
        this.types = message.types ?? [];
        this.ids = message.ids ?? [];
        this.serverSend({ type: "subscribed", subscriptions: this.types.length });
        break;
      case "replay":
        if (message.replay) this.hub.replay(this, message.replay.since_seq);
        break;
      case "ping":
        this.serverSend({ type: "pong" });
        break;
    }
  }

  close(): void {
    if (this.readyState === 3) return;
    this.readyState = 3;
    this.onclose?.({ code: 1000 });
  }

  // -- server side ---------------------------------------------------------

  serverOpen(): void {
    this.readyState = FakeSocket.OPEN;
    this.onopen?.();
  }

  serverClose(code = 1006): void {
    this.readyState = 3;
    this.onclose?.({ code });
  }

  serverSend(message: unknown): void {
    this.onmessage?.({ data: JSON.stringify(message) });
  }

  /** Live fan-out: events wait while a replay is running, then flush. */
  onLive(event: CardEvent): void {
    if (this.replaying) {
      this.held.push(event);
      return;
    }
    this.deliver(event);
  }

  beginReplay(sinceSeq: number): void {
    this.replaying = true;
    // A fresh connection starts at the cursor it asked for; never move it
    // backwards if a live event already arrived.
    this.cursor = Math.max(this.cursor, sinceSeq);
  }

  endReplay(): void {
    this.replaying = false;
    const held = this.held;
    this.held = [];
    for (const event of held) this.deliver(event);
  }

  /** Sends an event once per connection, like the server's seq window. */
  deliver(event: CardEvent): void {
    if (event.seq <= this.cursor) return;
    if (!this.matches(event)) return;
    this.cursor = event.seq;
    this.serverSend({ type: "event", seq: event.seq, event });
  }

  private matches(event: CardEvent): boolean {
    return this.types.some((type) => {
      if (type === "all") return true;
      if (type === "board") return event.aggregate_type === "board" || event.type.startsWith("task.");
      if (type === "task") return event.aggregate_type === "task" && (this.ids.includes("*") || this.ids.includes(event.aggregate_id));
      return false;
    });
  }
}

describe("WebSocket reconnect integration", () => {
  let hub: FakeHub;

  beforeEach(() => {
    hub = new FakeHub();
    FakeSocket.instances = [];
    vi.stubGlobal(
      "WebSocket",
      class extends FakeSocket {
        constructor(url: string) {
          super(hub, url);
        }
      },
    );
  });

  afterEach(() => {
    wsClient.disconnect();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it("resumes from the cursor after a drop with no missed or duplicated card events", async () => {
    vi.useFakeTimers();
    vi.spyOn(Math, "random").mockReturnValue(0);

    const received: number[] = [];
    wsClient.onEvent((event) => {
      if (typeof event.seq === "number") received.push(event.seq);
    });

    wsClient.connect("token");
    const first = FakeSocket.instances[0];
    first.serverOpen();
    wsClient.subscribe(["board"], ["board-1"]);

    // Two card events arrive live.
    hub.publish("task.created", "card-1");
    hub.publish("task.transitioned", "card-1");
    expect(received).toEqual([1, 2]);

    // The connection drops, and three card events commit while it is down.
    first.serverClose();
    expect(wsClient.getState()).toBe("reconnecting");
    hub.publish("task.updated", "card-1");
    hub.publish("task.commented", "card-1");
    hub.publish("task.transitioned", "card-1");
    expect(received).toEqual([1, 2]);

    // Reconnect: the client must resubscribe and replay from seq 2.
    await vi.advanceTimersByTimeAsync(backoffDelay(0, () => 0));
    const second = FakeSocket.instances[1];
    expect(second).toBeDefined();
    second.serverOpen();
    expect(second.sent).toEqual([
      { type: "subscribe", types: ["board"], ids: ["board-1"] },
      { type: "replay", replay: { since_seq: 2 } },
    ]);

    // The backlog is replayed exactly once, in order.
    expect(received).toEqual([1, 2, 3, 4, 5]);
    expect(new Set(received).size).toBe(received.length);

    // Live delivery continues from the new cursor without repeating seq 5.
    hub.publish("task.updated", "card-1");
    expect(received).toEqual([1, 2, 3, 4, 5, 6]);
    expect(new Set(received).size).toBe(received.length);
  });

  it("orders events that arrive while replaying and drops the overlap", async () => {
    vi.useFakeTimers();
    vi.spyOn(Math, "random").mockReturnValue(0);

    const received: number[] = [];
    wsClient.onEvent((event) => {
      if (typeof event.seq === "number") received.push(event.seq);
    });

    wsClient.connect("token");
    const first = FakeSocket.instances[0];
    first.serverOpen();
    wsClient.subscribe(["board"], ["board-1"]);
    hub.publish("task.created", "card-1"); // 1
    hub.publish("task.updated", "card-1"); // 2

    first.serverClose();
    hub.publish("task.updated", "card-1"); // 3, committed while down

    // While the replay is served, the tail also pushes event 3 live: the
    // server holds it behind the replay, and the cursor makes the second copy
    // a no-op instead of a duplicate.
    hub.onReplayStarted = (socket) => socket.onLive(hub.events[2]);

    await vi.advanceTimersByTimeAsync(backoffDelay(0, () => 0));
    const second = FakeSocket.instances[1];
    second.serverOpen();

    const replay = second.sent.find((message) => message.type === "replay");
    expect(replay?.replay?.since_seq).toBe(2);
    expect(received).toEqual([1, 2, 3]);
    expect(new Set(received).size).toBe(received.length);

    // Live delivery continues from the cursor.
    hub.publish("task.commented", "card-1");
    expect(received).toEqual([1, 2, 3, 4]);
    expect(new Set(received).size).toBe(received.length);
  });
});
