import type { QueryClient, QueryFunction, QueryKey } from "@tanstack/react-query";
import { readPrefetchSettings } from "./prefetchSettings";

/** How many prefetched queries may sit in the cache before the oldest is dropped. */
export const DEFAULT_PREFETCH_BUDGET = 20;

/** Dev-only counters exposed by the budget: intent prefetch hit rate and pressure. */
export interface PrefetchTelemetry {
  /** Intents for data already in the cache (no network). */
  hits: number;
  /** Intents that had to fetch. */
  misses: number;
  /** Queries dropped to stay inside the budget. */
  evictions: number;
  /** Serialized keys currently tracked by the budget. */
  activeKeys: string[];
}

export interface BudgetPrefetchOptions<T> {
  queryKey: QueryKey;
  queryFn: QueryFunction<T>;
  staleTime?: number;
}

function sameKey(a: QueryKey, b: QueryKey): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

/**
 * Small LRU over prefetched query keys. Intent prefetching is speculative, so
 * it must not grow the cache without bound while a user sweeps a long list.
 * Active queries are never removed; they simply stop counting against the
 * budget so a mounted screen cannot lose its data to a hover elsewhere.
 *
 * The user's persisted settings drive the budget size and can disable
 * prefetching entirely; they are re-read on every prefetch so a change applies
 * without reloading.
 */
export class PrefetchBudget {
  private keys: QueryKey[] = [];
  private max: number;
  private hits = 0;
  private misses = 0;
  private evictions = 0;
  private enabled = true;
  private listeners = new Set<() => void>();
  // Cached snapshot for useSyncExternalStore. Cleared on change and rebuilt on
  // read, so prefetching never serializes keys while nobody is watching.
  private telemetry: PrefetchTelemetry | null = null;

  constructor(
    private readonly client: QueryClient,
    max: number = DEFAULT_PREFETCH_BUDGET,
  ) {
    this.max = Math.max(1, max);
  }

  get limit(): number {
    return this.max;
  }

  get size(): number {
    return this.keys.length;
  }

  setMax(max: number): void {
    this.max = Math.max(1, max);
    // getPrefetchBudget() calls this on every lookup: stay silent unless the
    // limit actually dropped keys.
    const before = this.keys.length;
    this.evict();
    if (this.keys.length !== before) this.notify();
  }

  setEnabled(enabled: boolean): void {
    this.enabled = enabled;
  }

  /** Subscribes to telemetry changes; returns an unsubscribe function. */
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  /** Current snapshot; the reference only changes after a notification. */
  getTelemetry = (): PrefetchTelemetry =>
    (this.telemetry ??= {
      hits: this.hits,
      misses: this.misses,
      evictions: this.evictions,
      activeKeys: this.keys.map((key) => JSON.stringify(key)),
    });

  private notify(): void {
    this.telemetry = null;
    for (const listener of this.listeners) listener();
  }

  resetTelemetry(): void {
    this.hits = 0;
    this.misses = 0;
    this.evictions = 0;
    this.notify();
  }

  prefetch<T>(options: BudgetPrefetchOptions<T>): Promise<void> {
    if (!this.enabled) return Promise.resolve();

    if (this.client.getQueryData(options.queryKey) !== undefined) this.hits += 1;
    else this.misses += 1;

    const index = this.keys.findIndex((key) => sameKey(key, options.queryKey));
    if (index >= 0) this.keys.splice(index, 1);
    this.keys.push(options.queryKey);
    this.evict();
    this.notify();
    return this.client.prefetchQuery(options);
  }

  private evict(): void {
    while (this.keys.length > this.max) {
      const key = this.keys.shift();
      if (key === undefined) return;
      const query = this.client.getQueryCache().find({ queryKey: key, exact: true });
      if (query && query.getObserversCount() > 0) continue;
      this.client.removeQueries({ queryKey: key, exact: true });
      this.evictions += 1;
    }
  }
}

const budgets = new WeakMap<QueryClient, PrefetchBudget>();

/** One budget per query client, shared by every intent-prefetch surface. */
export function getPrefetchBudget(client: QueryClient, max?: number): PrefetchBudget {
  let budget = budgets.get(client);
  if (!budget) {
    budget = new PrefetchBudget(client, max);
    budgets.set(client, budget);
  }
  // User settings apply to the shared budget only, so code (and tests) that
  // constructs an explicit budget keeps full control of its limit.
  const settings = readPrefetchSettings();
  budget.setMax(max ?? settings.budget);
  budget.setEnabled(settings.enabled);
  return budget;
}
