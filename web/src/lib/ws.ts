// WebSocket client for /api/v1/ws. Connects with the JWT as a query param,
// supports type/id subscriptions, replays missed events since the last seen
// sequence number, and reconnects with capped, jittered exponential backoff.
//
// One instance serves a tab (module singleton): connect() is idempotent and a
// pending retry never turns into a second socket. Browsers cannot set headers
// on a WebSocket upgrade, so the resume cursor travels in the replay message
// instead of a Last-Event-ID header.

import type { Notification } from "./api";

export interface DomainEvent {
  id?: string;
  tenant_id?: string;
  workspace_id?: string | null;
  type: string;
  aggregate_type?: string;
  aggregate_id?: string;
  actor_type?: string;
  actor_id?: string;
  payload?: Record<string, unknown>;
  occurred_at?: string;
  seq?: number;
  /** The card or node is out of this person's sight from now on. */
  removed?: boolean;
}

export type SubscriptionType = "board" | "task" | "project" | "agent_execution" | "all";

/** connected: the socket is open; reconnecting: a retry is scheduled or in
 * flight; offline: the browser is offline or the server ended the session. */
export type ConnectionState = "connected" | "reconnecting" | "offline";

/** replay_window_exceeded: the resume cursor was too old for the server's
 * replay window, so events beyond `lastSeq` may be missing. */
export interface ReplayWindowNotice {
  sinceSeq: number;
  lastSeq: number;
  window: number;
}

type EventListener = (event: DomainEvent) => void;
type NotificationListener = (notification: Notification) => void;
type StatusListener = (state: ConnectionState) => void;
type ReplayWindowListener = (notice: ReplayWindowNotice) => void;

export const BASE_RETRY_DELAY_MS = 1_000;
export const MAX_RETRY_DELAY_MS = 30_000;
const PING_INTERVAL_MS = 25_000;
// The server ends a session whose credential expired or was revoked with
// 1008; retrying with the same token cannot succeed.
const TERMINAL_CLOSE_CODE = 1008;

/**
 * Delay before retry `attempt` (0-based): exponential with equal jitter,
 * capped at MAX_RETRY_DELAY_MS. The result is always between half the ceiling
 * and the ceiling, so retries never fire instantly and never exceed the cap.
 */
export function backoffDelay(attempt: number, random: () => number = Math.random): number {
  const ceiling = Math.min(MAX_RETRY_DELAY_MS, BASE_RETRY_DELAY_MS * 2 ** Math.max(0, Math.floor(attempt)));
  const half = ceiling / 2;
  return Math.round(half + random() * half);
}

class WsClient {
  private socket: WebSocket | null = null;
  private token: string | null = null;
  private subscriptionTypes: SubscriptionType[] = [];
  private subscriptionIds: string[] = [];
  private lastSeq: number | null = null;
  private reconnectAttempt = 0;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private pingTimer: ReturnType<typeof setInterval> | null = null;
  private eventListeners = new Set<EventListener>();
  private notificationListeners = new Set<NotificationListener>();
  private statusListeners = new Set<StatusListener>();
  private replayWindowListeners = new Set<ReplayWindowListener>();
  private manualClose = false;
  private state: ConnectionState = "offline";
  private replayNotice: ReplayWindowNotice | null = null;
  private networkListenersAttached = false;

  connect(token: string): void {
    if (!token) return;
    this.attachNetworkListeners();
    const sameSession = token === this.token;
    this.token = token;
    this.manualClose = false;
    // Already connected, connecting or waiting to retry: keep that one socket.
    if (sameSession && (this.socket || this.reconnectTimer)) return;
    this.closeSocket();
    this.clearReconnectTimer();
    this.open();
  }

  private open(): void {
    if (!this.token || this.manualClose) return;
    if (this.socket) return;
    this.clearReconnectTimer();
    this.setState(this.isOnline() ? "reconnecting" : "offline");
    const proto = window.location.protocol === "https:" ? "wss" : "ws";
    const url = `${proto}://${window.location.host}/api/v1/ws?token=${encodeURIComponent(this.token ?? "")}`;
    let socket: WebSocket;
    try {
      socket = new WebSocket(url);
    } catch {
      this.scheduleReconnect();
      return;
    }
    this.socket = socket;
    socket.onopen = () => {
      if (this.socket !== socket) return;
      this.reconnectAttempt = 0;
      this.setState("connected");
      this.afterOpen();
    };
    socket.onmessage = (message: MessageEvent) => {
      if (this.socket !== socket) return;
      this.handleMessage(message.data);
    };
    socket.onclose = (event: CloseEvent) => {
      // A replaced socket may report its close after the new one opened.
      if (this.socket !== socket) return;
      this.cleanupSocket();
      if (this.manualClose) return;
      if (!this.isOnline() || event.code === TERMINAL_CLOSE_CODE) {
        this.setState("offline");
        return;
      }
      this.scheduleReconnect();
    };
    socket.onerror = () => {
      try {
        socket.close();
      } catch {
        // already closed
      }
    };
  }

  private afterOpen(): void {
    if (this.subscriptionTypes.length > 0) {
      this.sendSubscribe();
    }
    // Resume from the last event this tab saw; the server replays everything
    // above it that matches the subscriptions. Live events wait behind it.
    if (this.lastSeq !== null) {
      this.send({ type: "replay", replay: { since_seq: this.lastSeq } });
    }
    this.pingTimer = setInterval(() => this.send({ type: "ping" }), PING_INTERVAL_MS);
  }

  private send(payload: Record<string, unknown>): void {
    if (this.socket && this.socket.readyState === WebSocket.OPEN) {
      this.socket.send(JSON.stringify(payload));
    }
  }

  private sendSubscribe(): void {
    const message: Record<string, unknown> = { type: "subscribe", types: this.subscriptionTypes };
    if (this.subscriptionIds.length > 0) message.ids = this.subscriptionIds;
    this.send(message);
  }

  private handleMessage(raw: unknown): void {
    if (typeof raw !== "string") return;
    let parsed: unknown;
    try {
      parsed = JSON.parse(raw);
    } catch {
      return;
    }
    if (!parsed || typeof parsed !== "object") return;
    const message = parsed as Record<string, unknown>;
    if (message.type === "event") {
      const event = (message.event ?? {}) as DomainEvent;
      if (typeof message.seq === "number") {
        this.lastSeq = message.seq;
        event.seq = message.seq;
      }
      if (message.removed === true) event.removed = true;
      for (const listener of this.eventListeners) {
        try {
          listener(event);
        } catch {
          // one failing listener must not break the rest
        }
      }
      return;
    }
    if (message.type === "replay_window_exceeded") {
      const notice: ReplayWindowNotice = {
        sinceSeq: typeof message.since_seq === "number" ? message.since_seq : 0,
        lastSeq: typeof message.last_seq === "number" ? message.last_seq : (this.lastSeq ?? 0),
        window: typeof message.window === "number" ? message.window : 0,
      };
      // Keep the furthest cursor the server confirmed: resuming from it is
      // safe, but the UI may be stale until it reloads.
      this.lastSeq = Math.max(this.lastSeq ?? 0, notice.lastSeq);
      this.replayNotice = notice;
      for (const listener of this.replayWindowListeners) {
        try {
          listener(notice);
        } catch {
          // ignore listener errors
        }
      }
      return;
    }
    if (message.type === "notification") {
      const notification = message.payload as Notification;
      for (const listener of this.notificationListeners) {
        try {
          listener(notification);
        } catch {
          // ignore listener errors
        }
      }
    }
  }

  subscribe(types: SubscriptionType[], ids: string[] = []): void {
    this.subscriptionTypes = types;
    this.subscriptionIds = ids;
    if (this.socket?.readyState === WebSocket.OPEN) this.sendSubscribe();
  }

  unsubscribe(): void {
    this.subscriptionTypes = [];
    this.subscriptionIds = [];
    this.send({ type: "unsubscribe" });
  }

  onEvent(listener: EventListener): () => void {
    this.eventListeners.add(listener);
    return () => {
      this.eventListeners.delete(listener);
    };
  }

  onNotification(listener: NotificationListener): () => void {
    this.notificationListeners.add(listener);
    return () => {
      this.notificationListeners.delete(listener);
    };
  }

  /** Subscribes to connection state changes and reports the current state now. */
  onStatus(listener: StatusListener): () => void {
    this.statusListeners.add(listener);
    listener(this.state);
    return () => {
      this.statusListeners.delete(listener);
    };
  }

  /** Subscribes to replay-window notices; a pending notice is delivered now. */
  onReplayWindowExceeded(listener: ReplayWindowListener): () => void {
    this.replayWindowListeners.add(listener);
    if (this.replayNotice) listener(this.replayNotice);
    return () => {
      this.replayWindowListeners.delete(listener);
    };
  }

  getState(): ConnectionState {
    return this.state;
  }

  getReplayWindowNotice(): ReplayWindowNotice | null {
    return this.replayNotice;
  }

  /** The last event sequence this tab saw; the resume cursor. */
  getLastSeq(): number | null {
    return this.lastSeq;
  }

  private setState(next: ConnectionState): void {
    if (this.state === next) return;
    this.state = next;
    for (const listener of this.statusListeners) {
      try {
        listener(next);
      } catch {
        // ignore listener errors
      }
    }
  }

  private isOnline(): boolean {
    return typeof navigator === "undefined" || navigator.onLine !== false;
  }

  private attachNetworkListeners(): void {
    if (this.networkListenersAttached || typeof window === "undefined") return;
    this.networkListenersAttached = true;
    window.addEventListener("online", this.handleOnline);
    window.addEventListener("offline", this.handleOffline);
  }

  private handleOnline = (): void => {
    if (this.manualClose || !this.token) return;
    this.clearReconnectTimer();
    this.reconnectAttempt = 0;
    if (!this.socket) this.open();
  };

  private handleOffline = (): void => {
    this.clearReconnectTimer();
    // The socket may still look open for a while after the network is gone.
    this.closeSocket();
    this.setState("offline");
  };

  private scheduleReconnect(): void {
    if (this.reconnectTimer || this.manualClose || !this.token) return;
    if (!this.isOnline()) {
      this.setState("offline");
      return;
    }
    this.setState("reconnecting");
    const delay = backoffDelay(this.reconnectAttempt);
    this.reconnectAttempt += 1;
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      this.open();
    }, delay);
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  private closeSocket(): void {
    if (!this.socket) return;
    const socket = this.socket;
    this.socket = null;
    try {
      socket.close();
    } catch {
      // already closed
    }
  }

  private cleanupSocket(): void {
    if (this.pingTimer) {
      clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
    this.socket = null;
  }

  disconnect(): void {
    this.manualClose = true;
    this.clearReconnectTimer();
    this.closeSocket();
    this.cleanupSocket();
    this.reconnectAttempt = 0;
    this.lastSeq = null;
    this.replayNotice = null;
    this.setState("offline");
  }
}

export const wsClient = new WsClient();
