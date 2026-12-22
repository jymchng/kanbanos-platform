import { useCallback, useEffect, useRef, useState } from "react";

/** How long a redo offer stays available after an undo. */
export const REDO_WINDOW_MS = 10_000;

export interface RedoOffer<T> {
  id: number;
  payload: T;
  expiresAt: number;
}

/**
 * Short-lived redo offer for one undone action set. It expires on a timer and
 * on a deadline check, and its id is consumed synchronously before the
 * callback runs, so a double click cannot reapply the same set twice.
 */
export function useRedoWindow<T>(onRedo: (payload: T) => void) {
  const [offer, setOffer] = useState<RedoOffer<T> | null>(null);
  const timer = useRef<number | null>(null);
  const consumed = useRef<number | null>(null);
  const nextId = useRef(0);

  const clearTimer = useCallback(() => {
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
      timer.current = null;
    }
  }, []);

  const dismiss = useCallback(() => {
    clearTimer();
    setOffer(null);
  }, [clearTimer]);

  const offerRedo = useCallback(
    (payload: T) => {
      clearTimer();
      const id = (nextId.current += 1);
      setOffer({ id, payload, expiresAt: Date.now() + REDO_WINDOW_MS });
      timer.current = window.setTimeout(() => {
        timer.current = null;
        setOffer((current) => (current?.id === id ? null : current));
      }, REDO_WINDOW_MS);
    },
    [clearTimer],
  );

  const redo = useCallback(() => {
    const current = offer;
    if (!current || consumed.current === current.id || Date.now() >= current.expiresAt) return;
    consumed.current = current.id;
    clearTimer();
    setOffer(null);
    onRedo(current.payload);
  }, [offer, clearTimer, onRedo]);

  useEffect(() => clearTimer, [clearTimer]);

  return { offer, offerRedo, redo, dismiss };
}
