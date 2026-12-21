import { useCallback, useRef, useState } from "react";
import type { ToastKind } from "@/components/ui/Toast";

export interface QueuedToast {
  id: number;
  kind: ToastKind;
  message: string;
}

const MAX_QUEUED = 10;
const DUPLICATE_WINDOW_MS = 1_000;

/**
 * Serializes board notifications into a small queue instead of replacing the
 * visible toast on every event. Rapid duplicates (a websocket burst or a
 * repeated error) collapse into one entry, and a burst of pushes produces a
 * single state update thanks to React's automatic batching.
 */
export function useToastQueue() {
  const [queue, setQueue] = useState<QueuedToast[]>([]);
  const nextId = useRef(1);
  const lastPush = useRef<{ message: string; at: number } | null>(null);

  const pushToast = useCallback((kind: ToastKind, message: string) => {
    const now = Date.now();
    const previous = lastPush.current;
    if (previous && previous.message === message && now - previous.at < DUPLICATE_WINDOW_MS) return;
    lastPush.current = { message, at: now };
    const item = { id: nextId.current, kind, message };
    nextId.current += 1;
    setQueue((current) => [...current.slice(-(MAX_QUEUED - 1)), item]);
  }, []);

  const dismissToast = useCallback(() => {
    setQueue((current) => current.slice(1));
  }, []);

  return { toast: queue[0] ?? null, pushToast, dismissToast };
}
