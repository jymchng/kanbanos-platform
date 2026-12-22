import type { QueryClient, QueryFunction, QueryKey } from "@tanstack/react-query";

/** How many prefetched queries may sit in the cache before the oldest is dropped. */
export const DEFAULT_PREFETCH_BUDGET = 20;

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
 */
export class PrefetchBudget {
  private keys: QueryKey[] = [];

  constructor(
    private readonly client: QueryClient,
    readonly max: number = DEFAULT_PREFETCH_BUDGET,
  ) {}

  get size(): number {
    return this.keys.length;
  }

  prefetch<T>(options: BudgetPrefetchOptions<T>): Promise<void> {
    const index = this.keys.findIndex((key) => sameKey(key, options.queryKey));
    if (index >= 0) this.keys.splice(index, 1);
    this.keys.push(options.queryKey);
    this.evict();
    return this.client.prefetchQuery(options);
  }

  private evict(): void {
    while (this.keys.length > this.max) {
      const key = this.keys.shift();
      if (key === undefined) return;
      const query = this.client.getQueryCache().find({ queryKey: key, exact: true });
      if (query && query.getObserversCount() > 0) continue;
      this.client.removeQueries({ queryKey: key, exact: true });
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
  return budget;
}
