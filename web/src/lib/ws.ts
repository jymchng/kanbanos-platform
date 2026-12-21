// WebSocket client for /api/v1/ws. Connects with the JWT as a query param,
// supports type/id subscriptions, replays missed events since the last seen
// sequence number, and reconnects with exponential backoff.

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
}

export type SubscriptionType = "board" | "task" | "project" | "agent_execution" | "all";

type EventListener = (event: DomainEvent) => void;
type NotificationListener = (notification: Notification) => void;
type StatusListener = (connected: boolean) => void;

const BASE_RETRY_DELAY_MS = 1_000;
const MAX_RETRY_DELAY_MS = 30_000;
const PING_INTERVAL_MS = 25_000;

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
  private manualClose = false;

  connect(token: string): void {
    if (!token || this.socket) return;
    this.token = token;
    this.manualClose = false;
    this.open();
  }

  private open(): void {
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
      this.reconnectAttempt = 0;
      this.afterOpen();
    };
    socket.onmessage = (message: MessageEvent) => this.handleMessage(message.data);
    socket.onclose = () => {
      this.cleanup();
      if (!this.manualClose) this.scheduleReconnect();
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
    if (this.lastSeq !== null) {
      this.send({ type: "replay", replay: { since_seq: this.lastSeq } });
    }
    this.pingTimer = setInterval(() => this.send({ type: "ping" }), PING_INTERVAL_MS);
    for (const listener of this.statusListeners) listener(true);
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
      for (const listener of this.eventListeners) {
        try {
          listener(event);
        } catch {
          // one failing listener must not break the rest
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

  onStatus(listener: StatusListener): () => void {
    this.statusListeners.add(listener);
    return () => {
      this.statusListeners.delete(listener);
    };
  }

  private scheduleReconnect(): void {
    if (this.reconnectTimer) return;
    const delay = Math.min(MAX_RETRY_DELAY_MS, BASE_RETRY_DELAY_MS * 2 ** this.reconnectAttempt);
    this.reconnectAttempt += 1;
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      if (!this.manualClose && this.token) this.open();
    }, delay);
  }

  private cleanup(): void {
    if (this.pingTimer) {
      clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
    this.socket = null;
    for (const listener of this.statusListeners) listener(false);
  }

  disconnect(): void {
    this.manualClose = true;
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.socket) {
      try {
        this.socket.close();
      } catch {
        // already closed
      }
    }
    this.cleanup();
  }
}

export const wsClient = new WsClient();
