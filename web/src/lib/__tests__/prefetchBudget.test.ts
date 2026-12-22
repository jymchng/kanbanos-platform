import { QueryClient } from "@tanstack/react-query";
import { beforeEach, describe, expect, it } from "vitest";
import { getPrefetchBudget, PrefetchBudget } from "../prefetchBudget";
import { writePrefetchSettings } from "../prefetchSettings";

const key = (n: number) => ["prefetched", n];

beforeEach(() => {
  window.localStorage.clear();
});

function makeBudget(max: number) {
  const client = new QueryClient();
  const budget = new PrefetchBudget(client, max);
  const prefetch = (n: number) =>
    budget.prefetch({ queryKey: key(n), queryFn: async () => n });
  return { client, budget, prefetch };
}

describe("PrefetchBudget", () => {
  it("evicts the oldest prefetched query once over budget", async () => {
    const { client, budget, prefetch } = makeBudget(2);
    await prefetch(1);
    await prefetch(2);
    await prefetch(3);

    expect(client.getQueryData(key(1))).toBeUndefined();
    expect(client.getQueryData(key(2))).toBe(2);
    expect(client.getQueryData(key(3))).toBe(3);
    expect(budget.size).toBe(2);
  });

  it("refreshes recency when a key is prefetched again", async () => {
    const { client, prefetch } = makeBudget(2);
    await prefetch(1);
    await prefetch(2);
    await prefetch(1);
    await prefetch(3);

    expect(client.getQueryData(key(1))).toBe(1);
    expect(client.getQueryData(key(2))).toBeUndefined();
    expect(client.getQueryData(key(3))).toBe(3);
  });

  it("shares one budget per query client", () => {
    const client = new QueryClient();
    expect(getPrefetchBudget(client)).toBe(getPrefetchBudget(client));
  });

  it("records hits, misses, evictions and active keys", async () => {
    const { budget, prefetch } = makeBudget(2);
    await prefetch(1); // miss
    await prefetch(1); // hit, already cached
    await prefetch(2); // miss
    await prefetch(3); // miss, evicts 1

    expect(budget.getTelemetry()).toMatchObject({ hits: 1, misses: 3, evictions: 1 });
    expect(budget.getTelemetry().activeKeys).toEqual([JSON.stringify(key(2)), JSON.stringify(key(3))]);
  });

  it("evicts immediately when the budget shrinks", async () => {
    const { client, budget, prefetch } = makeBudget(3);
    await prefetch(1);
    await prefetch(2);
    await prefetch(3);

    budget.setMax(1);

    expect(client.getQueryData(key(1))).toBeUndefined();
    expect(client.getQueryData(key(2))).toBeUndefined();
    expect(client.getQueryData(key(3))).toBe(3);
    expect(budget.limit).toBe(1);
  });

  it("honours the persisted budget and disable switch", async () => {
    const client = new QueryClient();
    writePrefetchSettings({ budget: 1, enabled: true });
    const budget = getPrefetchBudget(client);
    await budget.prefetch({ queryKey: key(1), queryFn: async () => 1 });
    await budget.prefetch({ queryKey: key(2), queryFn: async () => 2 });
    expect(client.getQueryData(key(1))).toBeUndefined();

    writePrefetchSettings({ enabled: false });
    await getPrefetchBudget(client).prefetch({ queryKey: key(3), queryFn: async () => 3 });
    expect(client.getQueryData(key(3))).toBeUndefined();
  });
});
