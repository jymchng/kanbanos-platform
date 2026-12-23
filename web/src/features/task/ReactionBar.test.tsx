import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ReactionBar } from "./ReactionBar";
import type { TaskReaction } from "@/lib/api";

const reaction = (emoji: string, identity = "u1", target = "task-1"): TaskReaction => ({
  id: `${emoji}-${identity}`,
  task_id: "task-1",
  target_type: "task",
  target_id: target,
  emoji,
  identity_id: identity,
  created_at: "2026-01-01T00:00:00Z",
});

describe("ReactionBar", () => {
  it("counts only the target's reactions and toggles the clicked emoji", async () => {
    const user = userEvent.setup();
    const onToggle = vi.fn();
    render(
      <ReactionBar
        reactions={[reaction("👍"), reaction("👍", "u2"), reaction("🎉", "u2", "comment-9")]}
        targetType="task"
        targetId="task-1"
        onToggle={onToggle}
      />,
    );
    expect(screen.getByRole("button", { name: "Add 👍 reaction" }).textContent).toContain("2");
    expect(screen.getByRole("button", { name: "Add 🎉 reaction" }).textContent).not.toContain("1");

    await user.click(screen.getByRole("button", { name: "Add 👍 reaction" }));
    expect(onToggle).toHaveBeenCalledWith("task", "task-1", "👍");
  });

  it("marks the current identity's reaction as pressed", () => {
    window.localStorage.setItem(
      "kanbanos_identity",
      JSON.stringify({ id: "u1", type: "human", username: "me", display_name: "Me", tenant_id: "t1", tenant_slug: "t" }),
    );
    render(
      <ReactionBar reactions={[reaction("❤️")]} targetType="task" targetId="task-1" onToggle={() => {}} />,
    );
    expect(screen.getByRole("button", { name: "Remove ❤️ reaction" }).getAttribute("aria-pressed")).toBe("true");
    window.localStorage.clear();
  });
});
