import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

/** Signals of the requests started by the probe, keyed by the requested id. */
const signals = new Map<string, AbortSignal>();

/** Milliseconds until the answer; other ids stay in flight until aborted. */
const DELAYS: Record<string, number> = { old: 150, new: 10 };

/**
 * Resolves old-id requests slowly and new-id requests quickly. An aborted
 * request rejects like fetch does, so a stale response can never resolve.
 */
function delayedRequest(id: string, signal: AbortSignal): Promise<string> {
  signals.set(id, signal);
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => resolve(`data-${id}`), DELAYS[id] ?? 60_000);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        reject(new DOMException("Aborted", "AbortError"));
      },
      { once: true },
    );
  });
}

function Probe({ taskId }: { taskId: string }) {
  const query = useQuery({
    queryKey: ["probe-task", taskId],
    queryFn: ({ signal }) => delayedRequest(taskId, signal),
  });
  return (
    <>
      <span data-testid="value">{query.data ?? "loading"}</span>
      <span data-testid="error">{query.error ? (query.error as Error).name : ""}</span>
    </>
  );
}

function renderProbe(taskId: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const tree = (id: string) => (
    <QueryClientProvider client={client}>
      <Probe taskId={id} />
    </QueryClientProvider>
  );
  const view = render(tree(taskId));
  return { ...view, rerenderProbe: (id: string) => view.rerender(tree(id)) };
}

describe("aborting board/task requests", () => {
  it("aborts the superseded request so its late response cannot overwrite the new one", async () => {
    signals.clear();
    const view = renderProbe("old");
    await waitFor(() => expect(signals.has("old")).toBe(true));

    view.rerenderProbe("new");
    await screen.findByText("data-new");
    await waitFor(() => expect(signals.get("old")?.aborted).toBe(true));

    // Give the old request more than its original delay: it must stay ignored.
    await new Promise((resolve) => setTimeout(resolve, 220));
    expect(screen.getByTestId("value").textContent).toBe("data-new");
    expect(screen.getByTestId("error").textContent).toBe("");
  });

  it("aborts in-flight requests on unmount", async () => {
    signals.clear();
    const view = renderProbe("unmount-me");
    await waitFor(() => expect(signals.has("unmount-me")).toBe(true));

    view.unmount();
    await waitFor(() => expect(signals.get("unmount-me")?.aborted).toBe(true));
  });
});
