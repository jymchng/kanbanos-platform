import { Profiler, ProfilerOnRenderCallback, ReactElement, ReactNode } from "react";
import { render } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import type { TaskComment, TaskHistoryEntry } from "@/lib/api";
import { ToastProvider } from "@/components/feedback/Toast";
import { resetCommentRenderCounts, totalCommentRenders } from "@/lib/renderStats";
import { TaskThread, CommentRow } from "../TaskThread";
import { TaskActivity, TimelineRow } from "../TaskActivity";
import { buildCommentThreads, buildTimeline, flattenThreadRows } from "../taskDetailHelpers";

const COMMENT_COUNT = 220;
const HISTORY_COUNT = 80;

const noop = () => {};

function nameOf(identityId: string): string {
  return `user-${identityId}`;
}

function makeComments(): TaskComment[] {
  return Array.from({ length: COMMENT_COUNT }, (_, index) => {
    const createdAt = new Date(Date.UTC(2026, 0, 1, 0, index)).toISOString();
    return {
      id: `c-${index + 1}`,
      tenant_id: "t1",
      task_id: "task-1",
      parent_id: null,
      author_id: "u1",
      author_type: "human",
      body: `Comment #${index + 1}: ${"discussion detail about the drawer performance work. ".repeat(4)}`,
      created_at: createdAt,
      updated_at: createdAt,
    };
  });
}

function makeHistory(): TaskHistoryEntry[] {
  return Array.from({ length: HISTORY_COUNT }, (_, index) => ({
    id: `h-${index + 1}`,
    transition_key: `transition-${index + 1}`,
    from_state: "backlog",
    to_state: "ready",
    actor_id: "u1",
    actor_type: "human",
    note: `History entry ${index + 1}`,
    at: new Date(Date.UTC(2026, 0, 2, 0, index)).toISOString(),
  }));
}

function withProviders(children: ReactNode, client: QueryClient): ReactElement {
  return (
    <QueryClientProvider client={client}>
      <ToastProvider>{children}</ToastProvider>
    </QueryClientProvider>
  );
}

/** Pre-optimization wiring: every row mounted, fresh callbacks every render. */
function LegacyThread({ comments }: { comments: TaskComment[] }) {
  const rows = flattenThreadRows(buildCommentThreads(comments), new Set());
  return (
    <div>
      {rows.map((row) => (
        <CommentRow
          key={row.comment.id}
          row={row}
          nameOf={nameOf}
          expanded={false}
          onToggleExpand={() => {}}
          onToggleResolve={() => {}}
          onReply={() => {}}
        />
      ))}
    </div>
  );
}

function LegacyTimeline({ history, comments }: { history: TaskHistoryEntry[]; comments: TaskComment[] }) {
  const entries = buildTimeline(history, comments);
  return (
    <div>
      {entries.map((entry, index) => (
        <TimelineRow key={entry.id} entry={entry} isLast={index === entries.length - 1} nameOf={nameOf} />
      ))}
    </div>
  );
}

function VirtualThread({ comments }: { comments: TaskComment[] }) {
  return (
    <TaskThread
      taskId="task-1"
      comments={comments}
      isLoading={false}
      onRetry={noop}
      nameOf={nameOf}
      hasMore={false}
      isLoadingMore={false}
      onLoadMore={noop}
    />
  );
}

function VirtualTimeline({ history, comments }: { history: TaskHistoryEntry[]; comments: TaskComment[] }) {
  return (
    <TaskActivity
      history={history}
      comments={comments}
      isLoading={false}
      onRetry={noop}
      nameOf={nameOf}
      hasMore={false}
      isLoadingMore={false}
      onLoadMore={noop}
    />
  );
}

function mountDuration(element: ReactElement): { duration: number; unmount: () => void } {
  let duration = 0;
  const onRender: ProfilerOnRenderCallback = (_id, phase, actualDuration) => {
    if (phase === "mount") duration = actualDuration;
  };
  const view = render(withProviders(<Profiler id="bench" onRender={onRender}>{element}</Profiler>, new QueryClient()));
  return { duration, unmount: view.unmount };
}

function mountedComments(): number {
  return document.querySelectorAll("[data-comment-id]").length;
}

function mountedTimelineRows(): number {
  return document.querySelectorAll("div.relative.flex.gap-3").length;
}

function medianMs(values: number[]): number {
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.floor(sorted.length / 2)];
}

/** Mounts three times, recording the median Profiler mount commit and the DOM row count. */
function measureMounts(element: () => ReactElement, countMounted: () => number): { ms: number; mounted: number } {
  const durations: number[] = [];
  let mounted = 0;
  for (let run = 0; run < 3; run += 1) {
    const view = mountDuration(element());
    mounted = countMounted();
    durations.push(view.duration);
    view.unmount();
  }
  return { ms: medianMs(durations), mounted };
}

describe("drawer performance on 220 comments and 80 history entries", () => {
  it("virtualizes the thread and memoizes rows", () => {
    const comments = makeComments();

    const legacy = measureMounts(() => <LegacyThread comments={comments} />, mountedComments);
    const virtual = measureMounts(() => <VirtualThread comments={comments} />, mountedComments);

    // eslint-disable-next-line no-console
    console.table([
      { scenario: "thread mount", legacyMs: legacy.ms, virtualMs: virtual.ms, legacyMounted: legacy.mounted, virtualMounted: virtual.mounted },
    ]);

    expect(legacy.mounted).toBe(COMMENT_COUNT);
    expect(virtual.mounted).toBeLessThan(20);
    expect(virtual.ms).toBeLessThan(legacy.ms);

    const reply: TaskComment = {
      ...comments[0],
      id: "new-reply",
      parent_id: comments[0].id,
      body: "A single new reply",
      created_at: "2026-02-01T00:00:00Z",
    };

    const virtualClient = new QueryClient();
    const virtualView = render(withProviders(<VirtualThread comments={comments} />, virtualClient));
    resetCommentRenderCounts();
    virtualView.rerender(withProviders(<VirtualThread comments={[...comments, reply]} />, virtualClient));
    const virtualRenders = totalCommentRenders();
    virtualView.unmount();

    const legacyClient = new QueryClient();
    const legacyView = render(withProviders(<LegacyThread comments={comments} />, legacyClient));
    resetCommentRenderCounts();
    legacyView.rerender(withProviders(<LegacyThread comments={[...comments, reply]} />, legacyClient));
    const legacyRenders = totalCommentRenders();
    legacyView.unmount();

    // eslint-disable-next-line no-console
    console.table([{ scenario: "one reply", legacyRenders, virtualRenders }]);
    expect(legacyRenders).toBe(COMMENT_COUNT + 1);
    expect(virtualRenders).toBeLessThanOrEqual(2);
  });

  it("virtualizes the activity timeline", () => {
    const history = makeHistory();
    const comments = makeComments();

    const legacy = measureMounts(
      () => <LegacyTimeline history={history} comments={comments} />,
      mountedTimelineRows,
    );
    const virtual = measureMounts(
      () => <VirtualTimeline history={history} comments={comments} />,
      mountedTimelineRows,
    );

    // eslint-disable-next-line no-console
    console.table([
      { scenario: "timeline mount", legacyMs: legacy.ms, virtualMs: virtual.ms, legacyMounted: legacy.mounted, virtualMounted: virtual.mounted },
    ]);

    expect(legacy.mounted).toBe(COMMENT_COUNT + HISTORY_COUNT);
    expect(virtual.mounted).toBeLessThan(20);
    expect(virtual.ms).toBeLessThan(legacy.ms);
  });
});
