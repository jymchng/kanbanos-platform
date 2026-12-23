import { describe, expect, it } from "vitest";
import type { ReviewRequestRecord, Task, TaskComment, TaskHandoff } from "@/lib/api";
import {
  appendCommentToPages,
  buildCommentThreads,
  CommentPages,
  flattenCommentPages,
  flattenCommentTrees,
  flattenThreadRows,
  referencedIdentityIds,
  updateCommentPages,
} from "./taskDetailHelpers";

function comment(overrides: Partial<TaskComment> = {}): TaskComment {
  return {
    id: "c1",
    tenant_id: "t1",
    task_id: "task-1",
    parent_id: null,
    author_id: "u1",
    author_type: "human",
    body: "hello",
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

describe("flattenCommentTrees", () => {
  it("walks nested replies and keeps chronological order", () => {
    const tree = [
      comment({ id: "root", replies: [comment({ id: "reply", parent_id: "root" })] }),
      comment({ id: "second" }),
    ];
    expect(flattenCommentTrees(tree).map((item) => item.id)).toEqual(["root", "reply", "second"]);
  });

  it("does not visit a comment twice", () => {
    const shared = comment({ id: "shared" });
    const tree = [comment({ id: "a", replies: [shared] }), comment({ id: "b", replies: [shared] })];
    expect(flattenCommentTrees(tree).map((item) => item.id)).toEqual(["a", "shared", "b"]);
  });
});

describe("flattenCommentPages", () => {
  it("merges pages, de-duplicates and sorts oldest first", () => {
    const pages = [
      { items: [comment({ id: "b", created_at: "2026-01-02T00:00:00Z" })] },
      {
        items: [
          comment({ id: "a", created_at: "2026-01-01T00:00:00Z" }),
          comment({ id: "b", created_at: "2026-01-02T00:00:00Z" }),
        ],
      },
    ];
    expect(flattenCommentPages(pages).map((item) => item.id)).toEqual(["a", "b"]);
    expect(flattenCommentPages(undefined)).toEqual([]);
  });
});

describe("flattenThreadRows", () => {
  const comments = [
    comment({ id: "root" }),
    comment({ id: "reply", parent_id: "root" }),
    comment({ id: "nested", parent_id: "reply" }),
  ];

  it("lists the whole tree when nothing is resolved", () => {
    const rows = flattenThreadRows(buildCommentThreads(comments), new Set());
    expect(rows.map((row) => [row.comment.id, row.depth, row.hiddenReplies])).toEqual([
      ["root", 0, 0],
      ["reply", 1, 0],
      ["nested", 2, 0],
    ]);
  });

  it("collapses the subtree of a resolved comment until expanded", () => {
    const resolved = [...comments.slice(0, 1), { ...comments[1], resolved_at: "2026-01-03T00:00:00Z" }, comments[2]];
    const collapsed = flattenThreadRows(buildCommentThreads(resolved), new Set());
    expect(collapsed.map((row) => [row.comment.id, row.hiddenReplies])).toEqual([
      ["root", 0],
      ["reply", 1],
    ]);
    const expanded = flattenThreadRows(buildCommentThreads(resolved), new Set(["reply"]));
    expect(expanded.map((row) => row.comment.id)).toEqual(["root", "reply", "nested"]);
  });
});

describe("comment page cache helpers", () => {
  const pages: CommentPages = {
    pages: [
      { items: [comment({ id: "a" }), comment({ id: "b" })], nextCursor: null, hasMore: false, limit: 20 },
    ],
    pageParams: [null],
  };

  it("updates matching comments and keeps unrelated pages identical", () => {
    const next = updateCommentPages(pages, (item) => (item.id === "a" ? { ...item, body: "edited" } : item));
    expect(next?.pages[0].items[0].body).toBe("edited");
    expect(next?.pages[0].items[1]).toBe(pages.pages[0].items[1]);
  });

  it("returns the same object when nothing changes", () => {
    expect(updateCommentPages(pages, (item) => item)).toBe(pages);
  });

  it("can remove an optimistic comment", () => {
    const next = updateCommentPages(pages, (item) => (item.id === "b" ? null : item));
    expect(next?.pages[0].items.map((item) => item.id)).toEqual(["a"]);
  });

  it("appends to the newest page", () => {
    const next = appendCommentToPages(pages, comment({ id: "c" }));
    expect(next.pages[0].items.map((item) => item.id)).toEqual(["a", "b", "c"]);
  });

  it("creates a page when the cache is empty", () => {
    const next = appendCommentToPages(undefined, comment({ id: "c" }));
    expect(next.pages).toHaveLength(1);
    expect(next.pages[0].items.map((item) => item.id)).toEqual(["c"]);
  });
});

describe("referencedIdentityIds", () => {
  it("collects task, comment, review and handoff identities once, sorted", () => {
    const ids = referencedIdentityIds({
      task: { id: "t1", assignee_ids: ["b", "a"], reporter_id: "c", creator_id: "a" } as Task,
      comments: [
        comment({
          author_id: "d", resolved_by: "e", mentions: ["f"],
          replies: [comment({ id: "c2", author_id: "g" })],
        }),
      ],
      reviews: [{ reviewer_id: "h", requested_by: "i" } as ReviewRequestRecord],
      handoffs: [{ from_identity_id: "j", to_identity_id: "k", created_by: "l" } as TaskHandoff],
    });
    expect(ids).toEqual(["a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"]);
  });

  it("returns an empty list when nothing references an identity", () => {
    expect(referencedIdentityIds({})).toEqual([]);
  });
});
