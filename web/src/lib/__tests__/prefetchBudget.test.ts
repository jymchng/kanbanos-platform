import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import { getPrefetchBudget, PrefetchBudget } from "../prefetchBudget";

const key = (n: number) => ["prefetched", n];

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
});
