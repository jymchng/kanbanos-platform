import { useCallback, useEffect, useRef, useState } from "react";
import type { BulkUndoOutcome, BulkUndoStep } from "./bulkActions";

/** How long the undo offer stays available. */
export const BULK_UNDO_WINDOW_MS = 10_000;

export interface BulkUndoOffer {
  id: number;
  steps: BulkUndoStep[];
  expiresAt: number;
}

/**
 * Owns the short-lived undo offer. The offer is cleared synchronously (and an
 * id marked consumed) before the callback runs, so a double click can never
 * undo the same bulk action twice; expiry also drops it.
 */
export function useBulkUndo(onUndo: (steps: BulkUndoStep[]) => void) {
  const [offer, setOffer] = useState<BulkUndoOffer | null>(null);
  const [outcomes, setOutcomes] = useState<BulkUndoOutcome[]>([]);
  const timer = useRef<number | null>(null);
  const nextId = useRef(0);
  const consumed = useRef<number | null>(null);

  const clearTimer = useCallback(() => {
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
      timer.current = null;
    }
  }, []);

  const dismiss = useCallback(() => {
    clearTimer();
    setOffer(null);
    setOutcomes([]);
  }, [clearTimer]);

  const offerUndo = useCallback(
    (steps: BulkUndoStep[]) => {
      if (steps.length === 0) return;
      clearTimer();
      const id = (nextId.current += 1);
      setOffer({ id, steps, expiresAt: Date.now() + BULK_UNDO_WINDOW_MS });
      timer.current = window.setTimeout(() => {
        timer.current = null;
        setOffer((current) => (current?.id === id ? null : current));
      }, BULK_UNDO_WINDOW_MS);
    },
    [clearTimer],
  );

  const undo = useCallback(() => {
    const current = offer;
    if (!current || consumed.current === current.id || Date.now() >= current.expiresAt) return;
    consumed.current = current.id;
    clearTimer();
    setOffer(null);
    onUndo(current.steps);
  }, [offer, clearTimer, onUndo]);

  useEffect(() => clearTimer, [clearTimer]);

  return { offer, outcomes, setOutcomes, offerUndo, undo, dismiss };
}
