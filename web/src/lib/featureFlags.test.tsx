import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { FeatureFlag } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, listFeatureFlags: vi.fn() };
});

import { listFeatureFlags } from "@/lib/api";
import { FeatureGate, resolveFeatureFlag } from "./featureFlags";

const flag = (key: string, enabled: boolean): FeatureFlag => ({
  key,
  description: key,
  mode: enabled ? "on" : "off",
  percentage: 0,
  enabled,
  default: false,
  configured: true,
});

function page(flags: FeatureFlag[]) {
  return Object.assign([...flags], {
    items: flags,
    total: flags.length,
    limit: 50,
    offset: 0,
  });
}

function renderGate(children: ReactNode, name = "demo.flag") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <FeatureGate flag={name}>{children}</FeatureGate>
    </QueryClientProvider>,
  );
}

describe("FeatureGate", () => {
  beforeEach(() => vi.mocked(listFeatureFlags).mockReset());

  it("renders children when the flag is enabled", async () => {
    vi.mocked(listFeatureFlags).mockResolvedValue(page([flag("demo.flag", true)]) as never);
    renderGate(<span>enabled feature</span>);
    expect(await screen.findByText("enabled feature")).toBeTruthy();
  });

  it("hides children cleanly when the flag is disabled", async () => {
    vi.mocked(listFeatureFlags).mockResolvedValue(page([flag("demo.flag", false)]) as never);
    const view = renderGate(<span>hidden feature</span>);
    await waitFor(() => expect(listFeatureFlags).toHaveBeenCalled());
    expect(screen.queryByText("hidden feature")).toBeNull();
    expect(view.container.textContent).toBe("");
  });

  it("treats an unknown flag as disabled", async () => {
    vi.mocked(listFeatureFlags).mockResolvedValue(page([]) as never);
    renderGate(<span>unknown feature</span>);
    await waitFor(() => expect(listFeatureFlags).toHaveBeenCalled());
    expect(screen.queryByText("unknown feature")).toBeNull();
  });

  it("resolves a flag from a loaded list", () => {
    expect(resolveFeatureFlag([flag("a", true)], "a")?.enabled).toBe(true);
    expect(resolveFeatureFlag([flag("a", true)], "b")).toBeUndefined();
    expect(resolveFeatureFlag(undefined, "a")).toBeUndefined();
  });
});
