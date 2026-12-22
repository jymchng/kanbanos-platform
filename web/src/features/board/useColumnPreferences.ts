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
 * Loads the board's column preferences for one identity and keeps every
 * change in localStorage. A changed board/identity/column set reloads from
 * storage; corrupt entries are normalized to the board defaults.
 */
export function useColumnPreferences(
  boardId: string,
  identityId: string,
  columnKeys: string[],
): ColumnPreferencesController {
  const storage = useMemo(browserStorage, []);
  const signature = `${boardId}\u0000${identityId}\u0000${columnKeys.join("\u0000")}`;
  const loadedRef = useRef("");
  const [stored, setStored] = useState<ColumnPreferenceState | null>(null);

  useEffect(() => {
    if (!boardId || columnKeys.length === 0 || loadedRef.current === signature) return;
    loadedRef.current = signature;
    setStored(readColumnPreferences(storage, boardId, identityId, columnKeys));
  }, [signature, boardId, identityId, columnKeys, storage]);

  const preferences = useMemo(
    () => normalizeColumnPreferences(stored, columnKeys),
    [stored, columnKeys],
  );

  const apply = useCallback(
    (change: (current: ColumnPreferenceState) => ColumnPreferenceState) => {
      setStored((current) => {
        const next = change(normalizeColumnPreferences(current, columnKeys));
        writeColumnPreferences(storage, boardId, identityId, next);
        return next;
      });
    },
    [boardId, columnKeys, identityId, storage],
  );

  const reset = useCallback(() => {
    clearColumnPreferences(storage, boardId, identityId);
    setStored(defaultColumnPreferences(columnKeys));
    loadedRef.current = signature;
  }, [boardId, columnKeys, identityId, signature, storage]);

  return {
    preferences,
    toggle: (key) => apply((current) => toggleColumn(current, key)),
    move: (key, direction) => apply((current) => moveColumn(current, key, direction)),
    reset,
  };
}
