import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { TaskComment } from "@/lib/api";
import { ToastProvider } from "@/components/feedback/Toast";
import { TaskThread } from "./TaskThread";
import { CommentPages, flattenCommentPages } from "./taskDetailHelpers";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return {
    ...actual,
    addTaskComment: vi.fn(),
    getSessionIdentity: vi.fn(() => null),
    resolveTaskComment: vi.fn(),
    unresolveTaskComment: vi.fn(),
  };
});

import { addTaskComment, resolveTaskComment } from "@/lib/api";

function comment(overrides: Partial<TaskComment> = {}): TaskComment {
  return {
    id: "c1",
    tenant_id: "t1",
    task_id: "task-1",
    parent_id: null,
    author_id: "u1",
    author_type: "human",
    body: "First comment",
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function Harness({ initial }: { initial: TaskComment[] }) {
  const { data } = useQuery<CommentPages>({
    queryKey: ["task-comments", "task-1"],
    queryFn: () => ({
      pages: [{ items: initial, nextCursor: null, hasMore: false, limit: 20 }],
      pageParams: [null],
    }),
    initialData: { pages: [{ items: initial, nextCursor: null, hasMore: false, limit: 20 }], pageParams: [null] },
    staleTime: Infinity,
  });
  return (
    <TaskThread
      taskId="task-1"
      comments={flattenCommentPages(data?.pages)}
      isLoading={false}
      onRetry={() => {}}
      nameOf={(identityId) => identityId}
      hasMore={false}
      isLoadingMore={false}
      onLoadMore={() => {}}
    />
  );}

function renderThread(initial: TaskComment[]) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const result = render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <Harness initial={initial} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { ...result, client };
}

describe("TaskThread optimistic updates", () => {
  beforeEach(() => {
    vi.mocked(addTaskComment).mockReset();
    vi.mocked(resolveTaskComment).mockReset();
  });

  it("shows a reply immediately and rolls it back when the API rejects it", async () => {
    const user = userEvent.setup();
    const pending = deferred<TaskComment>();
    vi.mocked(addTaskComment).mockReturnValue(pending.promise);
    renderThread([comment()]);

    await user.type(screen.getByPlaceholderText(/Write a comment/), "Optimistic reply");
    await user.click(screen.getByRole("button", { name: "Comment" }));

    expect(await screen.findByText("Optimistic reply", { selector: "p" })).toBeTruthy();

    pending.reject(new Error("network down"));
    await waitFor(() =>
      expect(screen.queryByText("Optimistic reply", { selector: "p" })).toBeNull(),
    );
    expect(await screen.findByText("Comment failed")).toBeTruthy();
  });

  it("resolves optimistically and rolls the badge back when the API rejects it", async () => {
    const user = userEvent.setup();
    const pending = deferred<TaskComment>();
    vi.mocked(resolveTaskComment).mockReturnValue(pending.promise);
    renderThread([comment({ body: "Needs a decision" })]);

    await user.click(screen.getByRole("button", { name: "Resolve" }));
    expect(await screen.findByText("resolved")).toBeTruthy();

    pending.reject(new Error("forbidden"));
    await waitFor(() => expect(screen.queryByText("resolved")).toBeNull());
    expect(screen.getByRole("button", { name: "Resolve" })).toBeTruthy();
  });

  it("keeps the reply once the API accepts it", async () => {
    const user = userEvent.setup();
    const saved = comment({
      id: "server-id",
      body: "Saved reply",
      created_at: "2026-02-01T00:00:00Z",
    });
    vi.mocked(addTaskComment).mockResolvedValue(saved);
    renderThread([comment()]);

    await user.type(screen.getByPlaceholderText(/Write a comment/), "Saved reply");
    await user.click(screen.getByRole("button", { name: "Comment" }));

    expect(await screen.findByText("Saved reply")).toBeTruthy();
    expect(screen.queryByText("Comment failed")).toBeNull();
  });
  it("cancels a reply with Escape but keeps the draft", async () => {
    const user = userEvent.setup();
    renderThread([comment({ author_id: "u2", body: "Parent" })]);

    await user.click(screen.getByRole("button", { name: /^Reply$/ }));
    const box = screen.getByPlaceholderText(/Reply to u2/);
    await user.type(box, "half written");
    await user.keyboard("{Escape}");

    expect(screen.queryByText(/Replying to/)).toBeNull();
    const draft = screen.getByPlaceholderText(/Write a comment/) as HTMLTextAreaElement;
    expect(draft.value).toBe("half written");
  });


  it("keeps the keyboard in the comment field after posting", async () => {
    const user = userEvent.setup();
    const request = deferred<TaskComment>();
    vi.mocked(addTaskComment).mockReturnValue(request.promise);
    renderThread([comment()]);

    const field = screen.getByPlaceholderText(/Write a comment/);
    await user.type(field, "Second");
    screen.getByRole("button", { name: "Comment" }).focus();
    await user.keyboard("{Enter}");
    expect(document.activeElement).toBe(field);
    request.resolve(comment({ id: "c2", body: "Second" }));
    await waitFor(() => expect((field as HTMLTextAreaElement).value).toBe(""));
    expect(document.activeElement).toBe(field);
  });
});
