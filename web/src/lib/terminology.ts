// Tenant-configurable terminology. Defaults are overridden by a naming
// configuration persisted in localStorage after login (best effort).

import { useEffect, useState } from "react";

export interface Terminology {
  task: string;
  board: string;
  project: string;
  assignee: string;
  status: string;
}

export const DEFAULT_TERMINOLOGY: Terminology = {
  task: "Task",
  board: "Board",
  project: "Project",
  assignee: "Assignee",
  status: "Stage",
};

const STORAGE_KEY = "kanbanos_terminology";

export function readStoredTerminology(): Terminology {
  const merged = { ...DEFAULT_TERMINOLOGY };
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return merged;
    const parsed = JSON.parse(raw) as Partial<Terminology>;
    for (const key of Object.keys(DEFAULT_TERMINOLOGY) as (keyof Terminology)[]) {
      const value = parsed[key];
      if (typeof value === "string" && value.trim()) merged[key] = value.trim();
    }
  } catch {
    // malformed stored config falls back to defaults
  }
  return merged;
}

export function storeTerminology(overrides: Partial<Terminology> | null): void {
  try {
    if (!overrides) {
      window.localStorage.removeItem(STORAGE_KEY);
      return;
    }
    const merged = { ...readStoredTerminology(), ...overrides };
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(merged));
  } catch {
    // storage unavailable
  }
}

export function useTerminology(): Terminology {
  const [terminology, setTerminology] = useState<Terminology>(readStoredTerminology);
  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (!event.key || event.key === STORAGE_KEY) setTerminology(readStoredTerminology());
    };
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, []);
  return terminology;
}
