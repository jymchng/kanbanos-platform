// Render-time smoke budget. This is deliberately a generous ceiling, not a
// benchmark: it catches an accidental order-of-magnitude render regression
// while staying stable on slow CI machines.
//
// Intentional update: UPDATE_RENDER_BUDGET=1 npm run budget:render:update

import { readFileSync, writeFileSync } from "node:fs";
import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { ColumnWithCards } from "@/lib/api";
import { BoardListView } from "@/features/board/BoardListView";
import { CommandPalette } from "@/features/shell/CommandPalette";
import { nextRenderBudget } from "./renderBudgetPolicy";
import type { CommandItem } from "@/features/shell/commandPalette";

const BUDGET_KEY = "boardListView100Cards";
const budgetPath = "performance-budget.json";

function columns(): ColumnWithCards[] {
  return Array.from({ length: 5 }, (_, columnIndex) => ({
    column: {
      key: `state-${columnIndex}`,
      label: `State ${columnIndex}`,
      state_keys: [`state-${columnIndex}`],
    },
    cards: Array.from({ length: 20 }, (_, cardIndex) => ({
      id: `card-${columnIndex}-${cardIndex}`,
      number: columnIndex * 20 + cardIndex + 1,
      title: `Card ${columnIndex}-${cardIndex}`,
      type_key: "task",
      state_key: `state-${columnIndex}`,
      priority: "medium",
      assignee_ids: ["user-1"],
      tags: ["web"],
      version: 1,
    })),
    wip_usage: 20,
    wip_limit: null,
    over_limit: false,
  }));
}

function medianRenderMs(): number {
  const runs: number[] = [];
  for (let run = 0; run < 3; run++) {
    const start = performance.now();
    const { unmount } = render(
      <BoardListView
        columns={columns()}
        assigneeNames={new Map([["user-1", "User One"]])}
        filtersActive={false}
        onOpenCard={() => {}}
        onClearFilters={() => {}}
      />,
    );
    runs.push(performance.now() - start);
    unmount();
  }
  runs.sort((a, b) => a - b);
  return runs[1];
}

describe("render-time budget", () => {
  it("renders 100 board list rows inside the recorded budget", () => {
    const budget = JSON.parse(readFileSync(budgetPath, "utf8")) as {
      render?: Record<string, number>;
    };
    const measured = medianRenderMs();
    if (process.env.UPDATE_RENDER_BUDGET === "1") {
      const next = {
        ...budget,
        // 3x headroom keeps this a smoke ceiling on slow CI, not a benchmark.
        render: { ...(budget.render ?? {}), [BUDGET_KEY]: nextRenderBudget(budget.render?.[BUDGET_KEY], measured) },
      };
      writeFileSync(budgetPath, `${JSON.stringify(next, null, 2)}\n`);
      return;
    }
    const limit = budget.render?.[BUDGET_KEY];
    expect(limit, "no render budget recorded; run npm run budget:render:update").toBeTypeOf("number");
    expect(
      measured,
      `BoardListView rendered 100 rows in ${measured.toFixed(1)}ms, budget ${limit}ms`,
    ).toBeLessThanOrEqual(limit as number);
  });

  it("renders a 200-command palette inside the recorded budget", () => {
    const budget = JSON.parse(readFileSync(budgetPath, "utf8")) as {
      render?: Record<string, number>;
    };
    const key = "commandPalette200Items";
    const items: CommandItem[] = Array.from({ length: 200 }, (_, index) => ({
      id: `cmd-${index}`,
      label: `Command ${index}`,
      group: `Group ${index % 5}`,
      keywords: ["audit"],
      run: () => {},
    }));
    const runs: number[] = [];
    for (let run = 0; run < 3; run++) {
      const start = performance.now();
      const { unmount } = render(<CommandPalette open onClose={() => {}} items={items} />);
      runs.push(performance.now() - start);
      unmount();
    }
    runs.sort((a, b) => a - b);
    const measured = runs[1];
    if (process.env.UPDATE_RENDER_BUDGET === "1") {
      const next = {
        ...budget,
        render: { ...(budget.render ?? {}), [key]: nextRenderBudget(budget.render?.[key], measured) },
      };
      writeFileSync(budgetPath, `${JSON.stringify(next, null, 2)}\n`);
      return;
    }
    const limit = budget.render?.[key];
    expect(limit, "no render budget recorded; run npm run budget:render:update").toBeTypeOf("number");
    expect(
      measured,
      `CommandPalette rendered 200 commands in ${measured.toFixed(1)}ms, budget ${limit}ms`,
    ).toBeLessThanOrEqual(limit as number);
  });
});
