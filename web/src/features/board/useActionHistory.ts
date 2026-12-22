import { useCallback, useEffect, useState } from "react";
import {
  ActionHistoryEntry,
  HistoryCardRef,
  makeHistoryEntry,
  nextHistoryExpiry,
  pruneActionHistory,
  pushActionHistory,
  recordHistoryConflicts,
} from "./actionHistory";

/**
 * Board-local history of reversible actions. It clears when the board changes
 * and schedules one timer for the earliest expiry, so stale entries disappear
 * even while the user stays on the page.
 */
export function useActionHistory(boardId: string) {
  const [entries, setEntries] = useState<ActionHistoryEntry[]>([]);

  useEffect(() => {
    setEntries([]);
  }, [boardId]);

  useEffect(() => {
    const expiry = nextHistoryExpiry(entries);
    if (expiry === null) return;
    const delay = Math.max(0, expiry - Date.now()) + 1;
    const timer = window.setTimeout(() => {
      setEntries((current) => pruneActionHistory(current, Date.now()));
    }, delay);
    return () => window.clearTimeout(timer);
  }, [entries]);

  const push = useCallback((kind: ActionHistoryEntry["kind"], label: string, cards: HistoryCardRef[] = []) => {
    const now = Date.now();
    setEntries((current) =>
      pushActionHistory(pruneActionHistory(current, now), makeHistoryEntry(kind, label, cards, now)),
    );
  }, []);

  const recordConflicts = useCallback((kind: ActionHistoryEntry["kind"], conflicts: number) => {
    setEntries((current) => recordHistoryConflicts(current, kind, conflicts));
  }, []);

  const remove = useCallback((entryId: string) => {
    setEntries((current) => current.filter((entry) => entry.id !== entryId));
  }, []);

  const clear = useCallback(() => setEntries([]), []);

  return { entries, push, recordConflicts, remove, clear };
}
