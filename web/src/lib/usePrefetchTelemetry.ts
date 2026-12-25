import { useMemo, useSyncExternalStore } from "react";
import type { QueryClient } from "@tanstack/react-query";
import { getPrefetchBudget, PrefetchTelemetry } from "./prefetchBudget";

/**
 * Live view of the shared prefetch budget's counters. The snapshot object is
 * cached by the budget, so useSyncExternalStore only re-renders on real
 * changes.
 */
export function usePrefetchTelemetry(client: QueryClient): PrefetchTelemetry {
  const budget = useMemo(() => getPrefetchBudget(client), [client]);
  return useSyncExternalStore(budget.subscribe, budget.getTelemetry, budget.getTelemetry);
}
