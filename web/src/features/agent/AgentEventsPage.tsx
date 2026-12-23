/**
 * AgentEventsPage — live agent event stream.
 *
 * Identity-scoped subscriptions (GET/POST /agent/subscriptions) feed a live
 * Server-Sent Events connection (GET /agent/events/stream) with an automatic
 * poll fallback (GET /agent/events). Pause disconnects; resume replays from
 * the last consumed sequence. Selecting an event opens its delivery detail
 * with the payload and an acknowledge action (POST /agent/events/{id}/ack).
 */
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, getToken } from "@/lib/api";
import {
  Badge,
  Button,
  Card,
  Drawer,
  EmptyState,
  Input,
  Select,
  Spinner,
} from "@/components/ui";

interface Subscription {
  id: string;
  name: string;
  event_types: string[];
  board_id?: string | null;
  task_id?: string | null;
  cursor: number;
  status: "active" | "paused";
  created_at: string;
  updated_at: string;
  expires_at?: string | null;
  pending_deliveries: number;
  lag_events: number;
}

interface Delivery {
  id: string;
  subscription_id: string;
  tenant_id: string;
  event_seq: number;
  event_id: string;
  event_type: string;
  aggregate_type: string;
  aggregate_id: string;
  actor_type: string;
  actor_id: string;
  payload?: unknown;
  occurred_at: string;
  delivered_at: string;
  acked_at?: string | null;
}

interface EventPage {
  subscription_id: string;
  events: Delivery[];
  next_cursor: number;
  has_more: boolean;
}

type StreamStatus = "idle" | "connecting" | "live" | "polling" | "paused" | "error";

const MAX_EVENTS = 200;

function unwrap<T>(res: unknown): T {
  if (res !== null && typeof res === "object" && "data" in (res as Record<string, unknown>)) {
    return (res as { data: T }).data;
  }
  return res as T;
}

function errText(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (e && typeof e === "object" && "message" in e) return String((e as { message: unknown }).message);
  return String(e);
}

function shortId(value: string): string {
  return value.length > 8 ? value.slice(0, 8) : value;
}

function timeOf(iso?: string | null): string {
  if (!iso) return "–";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function dateOf(iso?: string | null): string {
  if (!iso) return "–";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString();
}

function typeVariant(type: string): "indigo" | "blue" | "green" | "purple" | "amber" | "slate" {
  if (type.startsWith("task.")) return "indigo";
  if (type.startsWith("comment.")) return "blue";
  if (type === "agent.presence") return "green";
  if (type.startsWith("board.")) return "purple";
  if (type.startsWith("agent.execution")) return "amber";
  return "slate";
}

function statusVariant(status: StreamStatus): "green" | "amber" | "red" | "slate" | "blue" {
  switch (status) {
    case "live":
      return "green";
    case "polling":
    case "connecting":
      return "amber";
    case "error":
      return "red";
    case "paused":
      return "blue";
    default:
      return "slate";
  }
}

function Banner({ kind, text, id }: { kind: "error" | "notice"; text: string; id?: string }) {
  return (
    <div
      id={id}
      role={kind === "error" ? "alert" : "status"}
      className={
        "rounded border px-3 py-2 text-sm " +
        (kind === "error"
          ? "border-red-800 bg-red-950/60 text-red-200"
          : "border-emerald-800 bg-emerald-950/60 text-emerald-200")
      }
    >
      {text}
    </div>
  );
}

function Fact({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <div className="text-[11px] text-slate-500">{label}</div>
      <div className="truncate font-mono text-xs text-slate-200" title={value}>
        {value}
      </div>
    </div>
  );
}

export default function AgentEventsPage() {
  const [subs, setSubs] = useState<Subscription[]>([]);
  const [selectedId, setSelectedId] = useState("");
  const [events, setEvents] = useState<Delivery[]>([]);
  const [running, setRunning] = useState(true);
  const [status, setStatus] = useState<StreamStatus>("idle");
  const [selected, setSelected] = useState<Delivery | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [newName, setNewName] = useState("");
  const [newTypes, setNewTypes] = useState("task.*, board.activity");
  const [creating, setCreating] = useState(false);

  const cursorRef = useRef(-1);
  const [cursor, setCursor] = useState(-1);

  const selectedSub = useMemo(
    () => subs.find((s) => s.id === selectedId) ?? null,
    [subs, selectedId],
  );

  const loadSubs = useCallback(async (): Promise<Subscription[]> => {
    const list = unwrap<Subscription[]>(await api.get("/agent/subscriptions?limit=100")) ?? [];
    setSubs(list);
    return list;
  }, []);

  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const list = await loadSubs();
        if (alive && list.length > 0) setSelectedId(list[0].id);
      } catch (e) {
        if (alive) setError(errText(e));
      } finally {
        if (alive) setLoading(false);
      }
    })();
    return () => {
      alive = false;
    };
  }, [loadSubs]);

  const pushEvents = useCallback((incoming: Delivery[]) => {
    if (incoming.length === 0) return;
    setEvents((prev) => {
      const seen = new Set(prev.map((d) => d.id));
      const fresh = incoming.filter((d) => !seen.has(d.id));
      return [...fresh, ...prev].slice(0, MAX_EVENTS);
    });
    const last = incoming[incoming.length - 1];
    cursorRef.current = Math.max(cursorRef.current, last.event_seq);
    setCursor(cursorRef.current);
  }, []);

  // Reset replay position when switching subscriptions.
  useEffect(() => {
    setEvents([]);
    setSelected(null);
    cursorRef.current = -1;
    setCursor(-1);
  }, [selectedId]);

  // Live stream with poll fallback.
  useEffect(() => {
    if (!selectedId || !running) {
      setStatus(running ? "idle" : "paused");
      return;
    }
    const token = getToken();
    if (!token) {
      setStatus("error");
      setError("Not signed in.");
      return;
    }
    const ctrl = new AbortController();
    let stopped = false;
    setStatus("connecting");

    const poll = async () => {
      setStatus("polling");
      while (!stopped) {
        try {
          const query = new URLSearchParams({ subscription_id: selectedId, limit: "50" });
          if (cursorRef.current >= 0) query.set("cursor", String(cursorRef.current));
          const page = unwrap<EventPage>(await api.get(`/agent/events?${query.toString()}`));
          if (stopped) return;
          pushEvents(page?.events ?? []);
          setStatus("polling");
        } catch (e) {
          if (stopped) return;
          setStatus("error");
          setError(errText(e));
        }
        await new Promise((resolve) => setTimeout(resolve, 3000));
      }
    };

    const handleChunk = (chunk: string) => {
      let eventName = "";
      const dataLines: string[] = [];
      for (const line of chunk.split("\n")) {
        if (line.startsWith(":")) continue;
        if (line.startsWith("event:")) eventName = line.slice(6).trim();
        else if (line.startsWith("data:")) dataLines.push(line.slice(5).trim());
      }
      if (dataLines.length === 0) return;
      if (eventName === "error") {
        setStatus("error");
        setError(dataLines.join("\n"));
        return;
      }
      try {
        const delivery = JSON.parse(dataLines.join("\n")) as Delivery;
        pushEvents([delivery]);
      } catch {
        // Ignore malformed frames; the next poll replays from the cursor.
      }
    };

    const run = async () => {
      try {
        const query = new URLSearchParams({ subscription_id: selectedId });
        if (cursorRef.current >= 0) query.set("cursor", String(cursorRef.current));
        const response = await fetch(`/api/v1/agent/events/stream?${query.toString()}`, {
          headers: { Authorization: `Bearer ${token}` },
          signal: ctrl.signal,
        });
        if (!response.ok || !response.body) {
          throw new Error(`stream unavailable (${response.status})`);
        }
        setStatus("live");
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        while (!stopped) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          let boundary = buffer.indexOf("\n\n");
          while (boundary >= 0) {
            handleChunk(buffer.slice(0, boundary));
            buffer = buffer.slice(boundary + 2);
            boundary = buffer.indexOf("\n\n");
          }
        }
        if (!stopped) await poll();
      } catch (e) {
        if (stopped || ctrl.signal.aborted) return;
        setError(errText(e));
        await poll();
      }
    };
    void run();

    return () => {
      stopped = true;
      ctrl.abort();
    };
  }, [selectedId, running, pushEvents]);

  const createSubscription = async () => {
    setCreating(true);
    setError(null);
    setNotice(null);
    try {
      const eventTypes = newTypes
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      const sub = unwrap<Subscription>(
        await api.post("/agent/subscriptions", {
          name: newName.trim() || "agent stream",
          event_types: eventTypes,
        }),
      );
      setNewName("");
      await loadSubs();
      setSelectedId(sub.id);
      setNotice(`Subscribed to ${eventTypes.length > 0 ? eventTypes.join(", ") : "all events"} (expires ${dateOf(sub.expires_at)}).`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setCreating(false);
    }
  };

  const toggleSubscription = async () => {
    if (!selectedSub) return;
    setError(null);
    try {
      const next = selectedSub.status === "active" ? "paused" : "active";
      const updated = unwrap<Subscription>(
        await api.patch(`/agent/subscriptions/${selectedSub.id}`, { status: next }),
      );
      setSubs((prev) => prev.map((s) => (s.id === updated.id ? updated : s)));
      setNotice(`Subscription ${next === "active" ? "resumed" : "paused"}.`);
    } catch (e) {
      setError(errText(e));
    }
  };

  const ackSelected = async () => {
    if (!selected) return;
    setError(null);
    try {
      const acked = unwrap<Delivery>(await api.post(`/agent/events/${selected.id}/ack`));
      setSelected(acked);
      setEvents((prev) => prev.map((d) => (d.id === acked.id ? { ...d, acked_at: acked.acked_at } : d)));
      await loadSubs();
      setNotice(`Acknowledged event #${acked.event_seq}.`);
    } catch (e) {
      setError(errText(e));
    }
  };

  if (loading) {
    return (
      <div className="flex items-center gap-2 p-6 text-sm text-slate-400">
        <Spinner label="" /> Loading event subscriptions...
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <div>
          <h1 className="text-lg font-semibold text-slate-100">Event Stream</h1>
          <p className="text-sm text-slate-400">
            Subscribe to platform events and follow the deliveries for this identity.
          </p>
        </div>
        <div className="ml-auto flex w-full flex-wrap items-center gap-2 sm:w-auto">
          <label htmlFor="subscription-select" className="text-sm text-slate-400">
            Subscription
          </label>
          <Select
            id="subscription-select"
            className="min-w-0 flex-1 sm:w-64 sm:flex-none"
            value={selectedId}
            onChange={(e) => setSelectedId(e.target.value)}
            disabled={subs.length === 0}
          >
            {subs.length === 0 ? <option value="">No subscriptions yet</option> : null}
            {subs.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name || shortId(s.id)} ({s.status})
              </option>
            ))}
          </Select>
          <Button
            variant={running ? "secondary" : "default"}
            onClick={() => setRunning((r) => !r)}
            aria-pressed={!running}
            disabled={!selectedId}
          >
            {running ? "Pause" : "Resume"}
          </Button>
        </div>
      </div>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      {selectedSub ? (
        <Card className="p-4">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold text-slate-100">{selectedSub.name || "Untitled subscription"}</h2>
            <Badge variant={selectedSub.status === "active" ? "green" : "blue"}>{selectedSub.status}</Badge>
            <Badge variant={statusVariant(status)}>{status}</Badge>
            <span className="text-xs text-slate-500" aria-live="polite">
              {running ? "following deliveries" : "paused — resume replays from the last cursor"}
            </span>
            <Button className="ml-auto" size="sm" variant="ghost" onClick={() => void toggleSubscription()}>
              {selectedSub.status === "active" ? "Pause subscription" : "Activate subscription"}
            </Button>
          </div>
          <div className="mt-3 grid grid-cols-2 gap-3 md:grid-cols-4 xl:grid-cols-6">
            <Fact label="Cursor" value={String(cursor >= 0 ? cursor : selectedSub.cursor)} />
            <Fact label="Pending" value={String(selectedSub.pending_deliveries)} />
            <Fact label="Lag" value={String(selectedSub.lag_events)} />
            <Fact label="Filters" value={selectedSub.event_types.length > 0 ? selectedSub.event_types.join(", ") : "all events"} />
            <Fact label="Board" value={selectedSub.board_id ? shortId(selectedSub.board_id) : "any"} />
            <Fact label="Expires" value={dateOf(selectedSub.expires_at)} />
          </div>
        </Card>
      ) : null}

      <div className="grid grid-cols-1 gap-4 xl:grid-cols-[1fr_340px]">
        <Card className="min-w-0 p-0">
          <div className="flex items-center justify-between border-b border-slate-800 px-4 py-2.5">
            <h2 className="text-sm font-semibold text-slate-100">Deliveries ({events.length})</h2>
            <span className="text-xs text-slate-500">
              retained for 7 days · newest first · max {MAX_EVENTS} on screen
            </span>
          </div>
          {!selectedId ? (
            <div className="p-4">
              <EmptyState
                title="No subscription selected"
                description="Create a subscription on the right to start receiving events."
              />
            </div>
          ) : events.length === 0 ? (
            <div className="p-4">
              <EmptyState
                title={running ? "Waiting for matching events" : "Stream paused"}
                description={
                  running
                    ? "Deliveries appear here as the worker consumes the outbox. Try transitioning a task in another tab."
                    : "Resume to replay everything since the last consumed sequence."
                }
              />
            </div>
          ) : (
            <ul className="divide-y divide-slate-800">
              {events.map((delivery) => (
                <li key={delivery.id}>
                  <button
                    type="button"
                    onClick={() => setSelected(delivery)}
                    className="flex w-full items-center gap-3 px-4 py-2 text-left hover:bg-slate-800/50 focus:outline-none focus-visible:bg-slate-800/70"
                  >
                    <span className="w-14 shrink-0 font-mono text-xs text-slate-500">#{delivery.event_seq}</span>
                    <Badge variant={typeVariant(delivery.event_type)} className="normal-case tracking-normal">
                      {delivery.event_type}
                    </Badge>
                    <span className="min-w-0 flex-1 truncate text-sm text-slate-300">
                      {delivery.aggregate_type} {shortId(delivery.aggregate_id)}
                    </span>
                    {delivery.acked_at ? (
                      <Badge variant="green">acked</Badge>
                    ) : (
                      <Badge variant="amber">pending</Badge>
                    )}
                    <span className="shrink-0 text-xs text-slate-500">{timeOf(delivery.occurred_at)}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card className="p-4">
          <h2 className="text-sm font-semibold text-slate-100">New subscription</h2>
          <p className="mt-1 text-xs text-slate-500">
            Owned by your identity, starts at the latest event, expires after 7 days.
          </p>
          <div className="mt-3 space-y-2">
            <label htmlFor="sub-name" className="block text-xs text-slate-400">
              Name
            </label>
            <Input
              id="sub-name"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder="task watcher"
            />
            <label htmlFor="sub-types" className="block text-xs text-slate-400">
              Event types (comma separated, empty = all)
            </label>
            <Input
              id="sub-types"
              value={newTypes}
              onChange={(e) => setNewTypes(e.target.value)}
              placeholder="task.created, task.transitioned, board.activity"
            />
            <p className="text-[11px] leading-relaxed text-slate-500">
              Supports exact names, <code className="text-slate-400">task.*</code> wildcards and the aliases{" "}
              <code className="text-slate-400">board.activity</code>,{" "}
              <code className="text-slate-400">task.reviewed</code>,{" "}
              <code className="text-slate-400">task.commented</code>.
            </p>
            <Button className="w-full" onClick={() => void createSubscription()} disabled={creating}>
              {creating ? "Creating..." : "Subscribe"}
            </Button>
          </div>
        </Card>
      </div>

      <Drawer
        open={selected !== null}
        onClose={() => setSelected(null)}
        title={selected ? `Event #${selected.event_seq} · ${selected.event_type}` : "Event"}
        widthClassName="max-w-xl"
        footer={
          selected ? (
            <div className="flex items-center justify-between">
              <span className="text-xs text-slate-500">
                {selected.acked_at ? `acknowledged ${dateOf(selected.acked_at)}` : "not acknowledged"}
              </span>
              <Button onClick={() => void ackSelected()} disabled={!!selected.acked_at}>
                Acknowledge
              </Button>
            </div>
          ) : null
        }
      >
        {selected ? (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3 rounded border border-slate-800 bg-slate-950/60 p-3">
              <Fact label="Delivery" value={selected.id} />
              <Fact label="Event" value={selected.event_id} />
              <Fact label="Aggregate" value={`${selected.aggregate_type} ${selected.aggregate_id}`} />
              <Fact label="Actor" value={`${selected.actor_type} ${shortId(selected.actor_id)}`} />
              <Fact label="Occurred" value={dateOf(selected.occurred_at)} />
              <Fact label="Delivered" value={dateOf(selected.delivered_at)} />
            </div>
            <div>
              <h3 className="mb-1 text-xs font-semibold text-slate-400">Payload</h3>
              <pre className="max-h-[50vh] overflow-auto rounded border border-slate-800 bg-slate-950 p-3 font-mono text-xs text-slate-300">
                {JSON.stringify(selected.payload ?? {}, null, 2)}
              </pre>
            </div>
          </div>
        ) : null}
      </Drawer>
    </div>
  );
}
