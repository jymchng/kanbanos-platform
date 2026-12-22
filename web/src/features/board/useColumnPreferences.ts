import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  clearColumnPreferences,
  defaultColumnPreferences,
  moveColumn,
  normalizeColumnPreferences,
  readColumnPreferences,
  toggleColumn,
  writeColumnPreferences,
  type ColumnPreferenceState,
  type ColumnPreferenceStorage,
} from "./columnPreferences";

function browserStorage(): ColumnPreferenceStorage | null {
  try {
    return typeof window !== "undefined" ? window.localStorage : null;
  } catch {
    return null;
  }
}

export interface ColumnPreferencesController {
  preferences: ColumnPreferenceState;
  toggle: (key: string) => void;
  move: (key: string, direction: -1 | 1) => void;
  reset: () => void;
}

/**
 * Loads column preferences for one identity and, when a saved view is
 * active, that view's override (falling back to the board defaults). Every
 * change is written back to localStorage. A changed board/identity/view/column
 * set reloads from storage; corrupt entries normalize to the board defaults.
 */
export function useColumnPreferences(
  boardId: string,
  identityId: string,
  viewId: string | null,
  columnKeys: string[],
): ColumnPreferencesController {
  const storage = useMemo(browserStorage, []);
  const signature = `${boardId}\u0000${identityId}\u0000${viewId ?? ""}\u0000${columnKeys.join("\u0000")}`;
  const loadedRef = useRef("");
  const [stored, setStored] = useState<ColumnPreferenceState | null>(null);

  useEffect(() => {
    if (!boardId || columnKeys.length === 0 || loadedRef.current === signature) return;
    loadedRef.current = signature;
    setStored(readColumnPreferences(storage, boardId, identityId, columnKeys, viewId));
  }, [signature, boardId, identityId, viewId, columnKeys, storage]);

  const preferences = useMemo(
    () => normalizeColumnPreferences(stored, columnKeys),
    [stored, columnKeys],
  );

  const apply = useCallback(
    (change: (current: ColumnPreferenceState) => ColumnPreferenceState) => {
      setStored((current) => {
        const next = change(normalizeColumnPreferences(current, columnKeys));
        writeColumnPreferences(storage, boardId, identityId, next, viewId);
        return next;
      });
    },
    [boardId, columnKeys, identityId, viewId, storage],
  );

  const reset = useCallback(() => {
    if (viewId) {
      // Drop only this view's override; the board defaults stay intact.
      clearColumnPreferences(storage, boardId, identityId, viewId);
      setStored(readColumnPreferences(storage, boardId, identityId, columnKeys, viewId));
    } else {
      const defaults = defaultColumnPreferences(columnKeys);
      writeColumnPreferences(storage, boardId, identityId, defaults, null);
      setStored(defaults);
    }
    loadedRef.current = signature;
  }, [boardId, columnKeys, identityId, signature, storage, viewId]);

  return {
    preferences,
    toggle: (key) => apply((current) => toggleColumn(current, key)),
    move: (key, direction) => apply((current) => moveColumn(current, key, direction)),
    reset,
  };
}
