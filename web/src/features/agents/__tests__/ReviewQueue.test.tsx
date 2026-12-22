import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactElement } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ToastProvider } from "@/components/feedback/Toast";
import type { ReviewItem } from "../reviewHelpers";
import { ReviewQueue } from "../ReviewQueue";

const mocks = vi.hoisted(() => ({
  getTaskTransitions: vi.fn(),
  recordReviewVerdict: vi.fn(),
  transitionTask: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks };
});

const items: ReviewItem[] = [
  {
    id: "t1",
    number: 1,
    title: "Fix login redirect",
    stateKey: "review",
    priority: "high",
    assigneeIds: [],
    origin: "board",
    requestedFromMe: true,
  },
  {
    id: "t2",
    number: 2,
    title: "Add coverage",
    stateKey: "testing",
    priority: "low",
    assigneeIds: [],
    origin: "task-list",
  },
  {
    id: "t3",
    number: 3,
    title: "Ship docs",
    stateKey: "review",
    priority: "medium",
    assigneeIds: [],
    origin: "board",
    requestedFromMe: true,
  },
];

function renderQueue(
  queueItems: ReviewItem[] = items,
  options: { identityId?: string; initialEntries?: string[]; onOpenTask?: (taskId: string) => void } = {},
) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const element: ReactElement = (
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <MemoryRouter initialEntries={options.initialEntries ?? ["/review-queue"]}>
          <ReviewQueue
            items={queueItems}
            identityId={options.identityId ?? "user-1"}
            nameOf={(id) => id}
            onOpenTask={options.onOpenTask ?? (() => {})}
          />
        </MemoryRouter>
      </ToastProvider>
    </QueryClientProvider>
  );
  return render(element);
}

const rows = () => screen.getAllByRole("listitem");
const press = (key: string) => fireEvent.keyDown(document.body, { key });

function makeItems(count: number): ReviewItem[] {
  return Array.from({ length: count }, (_, index) => {
    const number = index + 1;
    return {
      id: `t${number}`,
      number,
      title: `Task ${number}`,
      stateKey: index % 3 === 0 ? "review" : "testing",
      priority: ["low", "medium", "high"][index % 3],
      assigneeIds: [],
      origin: "board" as const,
    };
  });
}

function scrollerOf(container: HTMLElement): HTMLElement {
  const node = container.querySelector<HTMLElement>('[class*="overflow-y-auto"]');
  if (!node) throw new Error("review queue scroll container not found");
  return node;
}

const activeLabel = () => (document.activeElement as HTMLElement | null)?.getAttribute("aria-label") ?? "";

describe("ReviewQueue", () => {
  beforeEach(() => {
    localStorage.clear();
    mocks.getTaskTransitions.mockReset().mockResolvedValue([]);
    mocks.recordReviewVerdict.mockReset().mockResolvedValue({});
    mocks.transitionTask.mockReset();
  });

  it("renders the rows, the shortcut legend and focuses the first row", async () => {
    renderQueue();
    expect(rows()).toHaveLength(3);
    expect(screen.getByText("bulk verdict")).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
  });

  it("moves the roving focus with j/k and clamps at the ends", async () => {
    renderQueue();
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    press("k");
    expect(document.activeElement).toBe(rows()[0]);
    press("j");
    await waitFor(() => expect(document.activeElement).toBe(rows()[1]));
    press("j");
    await waitFor(() => expect(document.activeElement).toBe(rows()[2]));
    press("j");
    expect(document.activeElement).toBe(rows()[2]);
    press("k");
    await waitFor(() => expect(document.activeElement).toBe(rows()[1]));
  });

  it("focuses the filter input with /", () => {
    renderQueue();
    press("/");
    expect(document.activeElement).toBe(screen.getByLabelText("Filter review queue"));
  });

  it("applies the requested-from-me quick filter", async () => {
    renderQueue();
    fireEvent.click(screen.getByRole("button", { name: /requested from me/i }));
    await waitFor(() => expect(rows()).toHaveLength(2));
    expect(screen.queryByText("Add coverage")).toBeNull();
  });

  it("persists saved filters per identity across remounts", async () => {
    const first = renderQueue();
    const input = screen.getByLabelText("Filter review queue");
    fireEvent.change(input, { target: { value: "login" } });
    fireEvent.click(screen.getByRole("button", { name: "Save filter" }));
    fireEvent.change(screen.getByLabelText("Filter name"), { target: { value: "Login filter" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.getByRole("option", { name: "Login filter" })).toBeTruthy());
    first.unmount();

    renderQueue();
    await waitFor(() =>
      expect((screen.getByLabelText("Filter review queue") as HTMLInputElement).value).toBe("login"),
    );
    expect(screen.getByRole("option", { name: "Login filter" })).toBeTruthy();
  });

  it("focuses and highlights a deep-linked item", async () => {
    renderQueue(items, { initialEntries: ["/review-queue?task=t2"] });
    await waitFor(() => expect(document.activeElement).toBe(rows()[1]));
    expect(rows()[1].className).toContain("border-l-2");
  });

  it("selects all visible rows and clears them again", async () => {
    renderQueue();
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    const selectAll = screen.getByLabelText("Select all 3 visible review items") as HTMLInputElement;
    fireEvent.click(selectAll);
    expect(screen.getByText("3 selected")).toBeTruthy();
    fireEvent.click(selectAll);
    expect(screen.queryByText("3 selected")).toBeNull();
  });

  it("shows the indeterminate state for a partial selection", async () => {
    renderQueue();
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    press("x");
    const selectAll = screen.getByLabelText("Select all 3 visible review items") as HTMLInputElement;
    await waitFor(() => expect(selectAll.indeterminate).toBe(true));
    expect(selectAll.checked).toBe(false);
  });

  it("opens request-changes, requires a summary and returns focus on close", async () => {
    renderQueue();
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    press("r");
    const dialog = await screen.findByRole("dialog");
    const submit = within(dialog).getByRole("button", { name: "Request changes" }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "Please add tests" } });
    expect(submit.disabled).toBe(false);

    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
  });

  it("applies a bulk verdict with one shared summary and clears the selection", async () => {
    renderQueue();
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    press("x");
    press("j");
    press("x");
    expect(screen.getByText("2 selected")).toBeTruthy();

    press("b");
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "Shared summary" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply to 2" }));

    await waitFor(() => expect(mocks.recordReviewVerdict).toHaveBeenCalledTimes(2));
    expect(mocks.recordReviewVerdict).toHaveBeenCalledWith("t1", "approve", "Shared summary");
    expect(mocks.recordReviewVerdict).toHaveBeenCalledWith("t2", "approve", "Shared summary");
    await waitFor(() => expect(screen.queryByText("2 selected")).toBeNull());
    await waitFor(() => expect(screen.getByText(/2 verdicts recorded/)).toBeTruthy());
  });

  it("virtualizes 500 queue items so the mounted DOM stays bounded", async () => {
    const many = makeItems(500);
    const started = performance.now();
    const view = renderQueue(many);
    const renderMs = performance.now() - started;
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    expect(rows()[0].getAttribute("aria-setsize")).toBe("500");
    expect(rows()[0].getAttribute("aria-posinset")).toBe("1");

    // eslint-disable-next-line no-console
    console.table([
      { scenario: "500 review items", mountedRows: rows().length, renderMs: Math.round(renderMs) },
    ]);

    expect(rows().length).toBeLessThan(30);
    expect(screen.getByText("500 of 500")).toBeTruthy();

    const scroller = scrollerOf(view.container);
    scroller.scrollTop = 72 * 200;
    fireEvent.scroll(scroller);
    await waitFor(() => expect(screen.getByText("Task 201")).toBeTruthy());
    const row201 = rows().find((row) => row.getAttribute("aria-label")?.includes("Task 201"));
    expect(row201?.getAttribute("aria-posinset")).toBe("201");
    expect(rows().length).toBeLessThan(30);
  });

  it("refocuses the row when a move lands on the already-focused index", async () => {
    const user = userEvent.setup();
    renderQueue(makeItems(1));
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));

    const search = screen.getByLabelText("Filter review queue");
    await user.click(search);
    expect(document.activeElement).toBe(search);

    // A one-item queue clamps j back to the same index; focus must still move
    // from the search field to the row.
    press("j");
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
  });

  it("keeps the selection when the virtualized queue scrolls", async () => {
    const view = renderQueue(makeItems(500));
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    press("x");
    expect(screen.getByText("1 selected")).toBeTruthy();

    const scroller = scrollerOf(view.container);
    scroller.scrollTop = 72 * 200;
    fireEvent.scroll(scroller);
    await waitFor(() => expect(screen.getByText("Task 201")).toBeTruthy());
    expect(screen.getByText("1 selected")).toBeTruthy();

    fireEvent.click(screen.getByLabelText("Select #201 Task 201"));
    expect(screen.getByText("2 selected")).toBeTruthy();
  });

  it("keeps keyboard navigation working across the rendered window", async () => {
    renderQueue(makeItems(500));
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    for (let step = 1; step <= 12; step += 1) {
      press("j");
      await waitFor(() => expect(activeLabel()).toContain(`Task ${step + 1}`));
    }
    expect(rows().length).toBeLessThan(30);
    press("k");
    await waitFor(() => expect(activeLabel()).toContain("Task 12"));
  });

  it("focuses a deep link far down the virtualized queue", async () => {
    renderQueue(makeItems(500), { initialEntries: ["/review-queue?task=t250"] });
    await waitFor(() => expect(activeLabel()).toContain("Task 250"));
    expect(rows().length).toBeLessThan(30);
  });

  it("keeps row controls at a 24px minimum target", async () => {
    renderQueue();
    const checkbox = await screen.findByRole("checkbox", { name: "Select #1 Fix login redirect" });
    expect(checkbox.parentElement?.className).toContain("h-6");
    expect(checkbox.parentElement?.className).toContain("w-6");
    const title = screen.getByRole("button", { name: "Fix login redirect" });
    expect(title.className).toContain("min-h-6");
  });

  it("keeps failed bulk items selected and reports the partial failure", async () => {
    mocks.recordReviewVerdict.mockImplementation((taskId: string) =>
      taskId === "t1" ? Promise.resolve({}) : Promise.reject(new Error("forbidden by policy")),
    );
    renderQueue();
    await waitFor(() => expect(document.activeElement).toBe(rows()[0]));
    press("x");
    press("j");
    press("x");
    press("b");
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "Shared summary" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply to 2" }));

    await waitFor(() => expect(within(dialog).getByText("forbidden by policy")).toBeTruthy());
    expect(screen.getByText("1 selected")).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "Retry 1 failed" })).toBeTruthy();
  });
});
