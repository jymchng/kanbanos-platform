import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import type { TaskComment } from "@/lib/api";
import { TimelineRow } from "../TaskActivity";
import { buildTimeline, referencedIdentityIds } from "../taskDetailHelpers";
import { CommentRow } from "../TaskThread";

const comment: TaskComment = {
  id: "c1", tenant_id: "t1", task_id: "task-1", author_id: "system", author_type: "system", body: "Please check",
  automation: { rule_key: "rule_comment_state", rule_name: "Ask for a check" },
  created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
};
const nothing = () => {};
const row = (shown: TaskComment) => (
  <CommentRow
    row={{ comment: shown, depth: 0, hiddenReplies: 0 }} nameOf={(id) => `name of ${id}`} expanded={false}
    onToggleExpand={nothing} onToggleResolve={nothing} onReply={nothing}
  />
);

it("names the rule that wrote a comment, in the thread and in the activity", () => {
  const { container, unmount } = render(row(comment));
  expect(container.textContent).toContain("Ask for a check");
  expect(container.textContent).toContain("automation");
  expect(container.textContent).not.toContain("system");
  unmount();
  render(<TimelineRow entry={buildTimeline([], [comment])[0]} isLast nameOf={(id) => `name of ${id}`} />);
  expect(screen.getByText("Ask for a check")).toBeTruthy();
});

it("names the author of any other comment", () => {
  const { container } = render(row({ ...comment, automation: undefined }));
  expect(container.textContent).toContain("name of system");
});

it("does not look up a name for the system, which would fail for all names", () => {
  expect(referencedIdentityIds({ comments: [comment, { ...comment, id: "c2", author_id: "u1", author_type: "human" }] })).toEqual(["u1"]);
});
