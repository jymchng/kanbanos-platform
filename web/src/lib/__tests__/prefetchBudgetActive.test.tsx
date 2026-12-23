import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { PrefetchBudget } from "../prefetchBudget";

function useActiveQuery() {
  return useQuery({ queryKey: ["active"], queryFn: async () => "active", staleTime: Infinity });
}

describe("PrefetchBudget active query protection", () => {
  it("never evicts a query that still has observers", async () => {
    const client = new QueryClient();
    const budget = new PrefetchBudget(client, 1);
    await budget.prefetch({ queryKey: ["active"], queryFn: async () => "active" });

    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useActiveQuery(), { wrapper });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));

    // Overflow the 1-key budget twice: the observed query must survive.
    await budget.prefetch({ queryKey: ["prefetched-1"], queryFn: async () => 1 });
    await budget.prefetch({ queryKey: ["prefetched-2"], queryFn: async () => 2 });

    expect(client.getQueryData(["active"])).toBe("active");
    expect(client.getQueryData(["prefetched-1"])).toBeUndefined();
    expect(client.getQueryData(["prefetched-2"])).toBe(2);
  });
});
