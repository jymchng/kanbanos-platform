import { readFileSync } from "node:fs";
import { join } from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  type BoardCardFilterParams,
  type Card,
  setSessionIdentity,
  type TaskListParams,
} from "@/lib/api";
import { emptyFilters, matchesFilters } from "../boardFilters";
import examples from "../cardTextExamples.json";
import { emptyTaskListFilters } from "../taskListFilters";
import TaskListPage from "../TaskListPage";

vi.mock("@/features/task/TaskDrawer", () => ({ default: () => null }));

const spec = readFileSync(join(__dirname, "../../../../../api/openapi/openapi.yaml"), "utf8");

/** Query parameters that the specification lists for GET `path`. */
function documented(path: string): Set<string> {
  const entry = `\n${spec.split(`\n  ${path}:\n`)[1].split(/\n {2}\S/)[0]}`;
  const get = entry.split(/\n {4}get:/)[1].split(/\n {4}\w+:/)[0];
  const refs = [...get.matchAll(/#\/components\/parameters\/(\w+)/g)].map(([, name]) =>
    /\n {6}name: (\w+)/.exec(spec.split(`\n    ${name}:\n`)[1])?.[1] ?? `missing ${name}`,
  );
  return new Set([...refs, ...[...get.matchAll(/name: (\w+), in: query/g)].map(([, name]) => name)]);
}

const undocumented = (path: string, sent: Iterable<string>) => {
  const known = documented(path);
  return [...sent].filter((name) => !known.has(name));
};

describe("filters sent to the API", () => {
  // The compiler keeps these lists complete.
  const taskList: Record<keyof TaskListParams, true> = {
    workspace_id: true, board_id: true, node_id: true, type: true, state: true, priority: true, assignee: true,
    tag: true, q: true, find: true, unassigned: true, cancelled: true, include_cancelled_archived: true, blocked: true,
    component_id: true, affects_version_id: true, fix_version_id: true, triage_state: true, resolution: true,
    duplicate_of: true, milestone: true, due_before: true, due_after: true, voted_by: true, min_votes: true,
    sort: true, order: true, limit: true, offset: true,
  };
  const board: Record<keyof BoardCardFilterParams, true> = {
    q: true, type: true, priority: true, assignee: true, unassigned: true, tag: true, milestone: true,
    component_id: true, fix_version_id: true, cancelled: true,
  };

  it("has a parser that sees undocumented parameters", () => {
    expect(undocumented("/api/v1/tasks", ["sort", "limit", "component"])).toEqual(["component"]);
  });
  it("documents every task list parameter", () => {
    expect(undocumented("/api/v1/tasks", Object.keys(taskList))).toEqual([]);
  });
  it("documents every board filter", () => {
    expect(undocumented("/api/v1/boards/{boardId}/snapshot", Object.keys(board))).toEqual([]);
  });

  describe("task list page", () => {
    const urls: URL[] = [];
    beforeEach(() => {
      urls.length = 0;
      setSessionIdentity({ id: "u1", type: "human", username: "u", display_name: "U", tenant_id: "t1", tenant_slug: "t" });
      vi.stubGlobal("fetch", async (url: string) => {
        urls.push(new URL(url, "http://localhost"));
        return new Response(JSON.stringify({ data: [], meta: { total: 0, limit: 100, offset: 0 } }), {
          headers: { "Content-Type": "application/json" },
        });
      });
    });
    afterEach(() => {
      vi.unstubAllGlobals();
      setSessionIdentity(null);
    });

    it("sends each filter under a documented name", async () => {
      // Every filter of the page, by the parameter it becomes.
      const filters: Record<Exclude<keyof typeof emptyTaskListFilters, "group">, [value: string, parameter: string]> = {
        type: ["bug", "type"], state: ["ready", "state"], priority: ["high", "priority"], blocked: ["true", "blocked"],
        resolution: ["completed", "resolution"], sort: ["votes", "sort"], voted: ["1", "voted_by"],
        milestone: ["m1", "milestone"], component: ["c1", "component_id"], affects: ["v1", "affects_version_id"],
        fix: ["v2", "fix_version_id"], q: ["login", "q"],
      };
      const query = Object.entries(filters).map(([key, [value]]) => `${key}=${value}`).join("&");
      const router = createMemoryRouter([{ path: "/workspaces/:workspaceId/tasks", element: <TaskListPage /> }], {
        initialEntries: [`/workspaces/w1/tasks?${query}`],
      });
      render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <RouterProvider router={router} />
        </QueryClientProvider>,
      );
      await vi.waitFor(() => expect(urls.some((url) => url.pathname.endsWith("/tasks"))).toBe(true));
      await act(async () => {});
      const sent = [...urls.find((url) => url.pathname.endsWith("/tasks"))!.searchParams.keys()];
      expect(sent).toEqual(expect.arrayContaining(Object.values(filters).map(([, parameter]) => parameter)));
      expect(undocumented("/api/v1/tasks", sent)).toEqual([]);
    });
  });
});

// TestCardTextExamples runs the same table against the SQL of the server.
describe("card text examples", () => {
  it.each(examples)("$name", ({ card, find, miss }) => {
    const { cancelled, assignees, ...rest } = card;
    const shown = { ...rest, id: "c", version: 1, assignee_ids: assignees, ...(cancelled ? { cancelled_at: "2026-01-01T00:00:00Z" } : {}) } as Card;
    const matches = (text: string) => matchesFilters(shown, { ...emptyFilters(), text });
    expect(find.filter((text) => !matches(text))).toEqual([]);
    expect(miss.filter(matches)).toEqual([]);
  });
});
