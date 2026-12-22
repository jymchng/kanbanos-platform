import { useEffect, useState } from "react";
import { cn } from "@/components/ui/cn";
import {
  ConnectionState,
  ReplayWindowNotice,
  wsClient,
} from "@/lib/ws";

interface StateMeta {
  short: string;
  long: string;
  dot: string;
  text: string;
}

const STATES: Record<ConnectionState, StateMeta> = {
  connected: {
    short: "Live",
    long: "Live updates connected",
    dot: "bg-emerald-400",
    text: "text-slate-400",
  },
  reconnecting: {
    short: "Reconnecting",
    long: "Reconnecting to live updates",
    dot: "animate-pulse bg-amber-400",
    text: "text-amber-300",
  },
  offline: {
    short: "Offline",
    long: "Live updates offline",
    dot: "bg-rose-500",
    text: "text-rose-300",
  },
};

export interface ConnectionStatusViewProps {
  state: ConnectionState;
  replayNotice?: ReplayWindowNotice | null;
  onReload?: () => void;
}

/**
 * Small, honest live-update indicator: a coloured dot plus a short label,
 * with the full sentence for screen readers. When the server says the resume
 * cursor was older than its replay window, it offers a reload instead of
 * pretending the board is up to date.
 */
export function ConnectionStatusView({ state, replayNotice, onReload }: ConnectionStatusViewProps) {
  const meta = STATES[state];
  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <span
        role="status"
        aria-live="polite"
        aria-atomic="true"
        data-testid="connection-status"
        className={cn(
          "flex items-center gap-1.5 rounded border border-slate-800 bg-slate-900/60 px-1.5 py-1",
          meta.text,
        )}
      >
        <span aria-hidden="true" className={cn("h-1.5 w-1.5 shrink-0 rounded-full", meta.dot)} />
        <span aria-hidden="true" className="hidden font-mono text-[10px] uppercase tracking-label sm:inline">
          {meta.short}
        </span>
        <span className="sr-only">{meta.long}</span>
      </span>
      {replayNotice ? (
        <button
          type="button"
          onClick={onReload}
          aria-label="Reload to catch up"
          className="rounded border border-amber-700/60 px-1.5 py-1 font-mono text-[10px] uppercase tracking-label text-amber-300 hover:bg-amber-950/40"
        >
          Reload<span className="hidden md:inline"> to catch up</span>
        </button>
      ) : null}
    </div>
  );
}

/** Indicator wired to the singleton socket client. */
export function ConnectionStatus() {
  const [state, setState] = useState<ConnectionState>(() => wsClient.getState());
  const [replayNotice, setReplayNotice] = useState<ReplayWindowNotice | null>(() =>
    wsClient.getReplayWindowNotice(),
  );

  useEffect(() => {
    const offStatus = wsClient.onStatus(setState);
    const offReplay = wsClient.onReplayWindowExceeded(setReplayNotice);
    return () => {
      offStatus();
      offReplay();
    };
  }, []);

  return (
    <ConnectionStatusView
      state={state}
      replayNotice={replayNotice}
      onReload={() => window.location.reload()}
    />
  );
}
