import { readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import App from "@/App";
import { Dialog } from "@/components/ui/Dialog";
import { Drawer } from "@/components/ui/Drawer";
import { ToastProvider } from "@/components/feedback/Toast";
import { CreateTaskDialog } from "@/features/board/CreateTaskDialog";
import { setSessionIdentity, setToken } from "@/lib/api";
import {
  auditDom,
  newViolations,
  staleBaselineEntries,
  tokenContrastViolations,
  violationKey,
  type A11yViolation,
} from "./rules";

const BASELINE_PATH = resolve(process.cwd(), "src/test/a11y/a11y-baseline.json");

const identity = {
  id: "a1000000-0000-4000-8000-000000000001",
  tenant_id: "a0000000-0000-4000-8000-000000000001",
  type: "human",
  username: "alice",
  display_name: "Alice Admin",
  status: "active",
  tenant_slug: "acme",
};
const workspace = {
  id: "b0000000-0000-4000-8000-000000000001",
  tenant_id: identity.tenant_id,
  key: "acme",
  name: "Acme",
  description: "",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
};
const board = {
  id: "e0000000-0000-4000-8000-000000000001",
  tenant_id: identity.tenant_id,
  workspace_id: workspace.id,
  key: "delivery",
  name: "Delivery",
  description: "",
  workflow_key: "software_dev",
  columns: [
    { key: "backlog", label: "Backlog", state_keys: ["backlog"], position: 0 },
  ],
  allowed_views: ["kanban", "list", "calendar"],
  default_view: "kanban",
};
const snapshot = {
  definition: board,
  columns: [{ column: board.columns[0], cards: [], wip_usage: 0, wip_limit: null, over_limit: false }],
  total: 0,
  dependencies: [],
};

function page(items: unknown[] = []) {
  return Object.assign(items, { total: items.length, items, limit: 50, offset: 0 });
}

function bodyFor(url: string): unknown {
  const path = new URL(url, "http://localhost").pathname;
  if (path.includes("/auth/login")) return { token: "test-token", identity };
  if (path.endsWith("/me")) return { identity };
  if (path.includes("/boards/") && path.endsWith("/snapshot")) return snapshot;
  if (path.match(/\/boards\/[^/]+$/)) return board;
  if (path.match(/\/workspaces\/[^/]+$/)) return workspace;
  if (path.includes("/workspaces")) return page([workspace]);
  if (path.includes("/identities")) return page([identity]);
  if (path.includes("/task-types")) return page([]);
  if (path.includes("/views")) return page([]);
  if (path.includes("/notifications")) return page([]);
  if (path.includes("/automations")) return page([]);
  return page([]);
}

beforeEach(() => {
  window.localStorage.clear();
  window.localStorage.setItem("kanbanos_tour_done", "1");
  setToken("test-token");
  setSessionIdentity(identity as never);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) =>
      new Response(JSON.stringify({ data: bodyFor(String(input)) }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    ),
  );
  class WsStub {
    readyState = 0;
    onopen: (() => void) | null = null;
    onclose: (() => void) | null = null;
    onmessage: ((event: MessageEvent) => void) | null = null;
    onerror: (() => void) | null = null;
    constructor(_url?: string) {}
    close() {}
    send() {}
    addEventListener() {}
    removeEventListener() {}
  }
  vi.stubGlobal("WebSocket", WsStub);
});

const noop = () => {};

interface Scenario {
  name: string;
  kind: "route" | "dialog";
  entry?: string;
  element: () => React.ReactElement;
}

const routePaths = [
  "/login",
  "/workspaces/b0000000-0000-4000-8000-000000000001",
  "/workspaces/b0000000-0000-4000-8000-000000000001/hierarchy",
  "/workspaces/b0000000-0000-4000-8000-000000000001/boards/e0000000-0000-4000-8000-000000000001",
  "/workspaces/b0000000-0000-4000-8000-000000000001/tasks",
  "/workspaces/b0000000-0000-4000-8000-000000000001/triage",
  "/workspaces/b0000000-0000-4000-8000-000000000001/hierarchy-designer",
  "/workspaces/b0000000-0000-4000-8000-000000000001/workflow-designer",
  "/workspaces/b0000000-0000-4000-8000-000000000001/entity-designer",
  "/workspaces/b0000000-0000-4000-8000-000000000001/board-designer",
  "/workspaces/b0000000-0000-4000-8000-000000000001/agents",
  "/workspaces/b0000000-0000-4000-8000-000000000001/agents/presence",
  "/workspaces/b0000000-0000-4000-8000-000000000001/agent-dashboard",
  "/workspaces/b0000000-0000-4000-8000-000000000001/review-queue",
  "/workspaces/b0000000-0000-4000-8000-000000000001/automations",
  "/workspaces/b0000000-0000-4000-8000-000000000001/feature-flags",
  "/workspaces/b0000000-0000-4000-8000-000000000001/settings",
  "/agents",
  "/agents/messages",
  "/agents/events",
  "/notifications",
  "/notifications/settings",
];

const scenarios: Scenario[] = [
  ...routePaths.map((entry) => ({
    name: `route:${entry}`,
    kind: "route" as const,
    entry,
    element: () => <App />,
  })),
  {
    name: "dialog:shared-dialog",
    kind: "dialog",
    element: () => (
      <Dialog open onClose={noop} title="Harness dialog">
        <button type="button">Inside</button>
        <input aria-label="Name" />
      </Dialog>
    ),
  },
  {
    name: "dialog:shared-drawer",
    kind: "dialog",
    element: () => (
      <Drawer open onClose={noop} title="Harness drawer">
        <button type="button">Inside</button>
        <input aria-label="Name" />
      </Drawer>
    ),
  },
  {
    name: "dialog:create-task",
    kind: "dialog",
    element: () => (
      <CreateTaskDialog
        open
        onClose={noop}
        workspaceId={workspace.id}
        defaultBoardId={board.id}
      />
    ),
  },
];

function providers(element: React.ReactElement, entry?: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const wrapped = (
    <QueryClientProvider client={client}>
      <ToastProvider>{element}</ToastProvider>
    </QueryClientProvider>
  );
  return entry ? <MemoryRouter initialEntries={[entry]}>{wrapped}</MemoryRouter> : wrapped;
}

async function settle(name: string) {
  try {
    await waitFor(
      () => {
        expect(screen.queryAllByRole("status", { name: "Loading" })).toHaveLength(0);
      },
      { timeout: 10000 },
    );
  } catch (error) {
    throw new Error(`${name}: ${(error as Error).message}`);
  }
}

async function focusViolations(scenario: string, dialog: HTMLElement, opener: HTMLElement): Promise<A11yViolation[]> {
  const out: A11yViolation[] = [];
  if (!dialog.contains(document.activeElement)) {
    out.push({ scenario, rule: "focus-initial", target: "dialog", detail: "focus did not move into the dialog" });
  }
  const focusable = [
    ...dialog.querySelectorAll<HTMLElement>(
      "a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex='-1'])",
    ),
  ];
  if (focusable.length > 1) {
    focusable[focusable.length - 1].focus();
    fireEvent.keyDown(document, { key: "Tab" });
    if (document.activeElement !== focusable[0]) {
      out.push({ scenario, rule: "focus-trap", target: "dialog", detail: "Tab from the last control did not wrap to the first" });
    }
  }
  if (document.activeElement !== opener) {
    // The restore happens on unmount; callers check it after unmount.
  }
  return out;
}

describe("accessibility regression harness", () => {
  it("records a deterministic baseline and fails only on new violations", async () => {
    const violations: A11yViolation[] = [];
    for (const scenario of scenarios) {
      const opener = document.createElement("button");
      opener.textContent = "Open";
      document.body.append(opener);
      opener.focus();
      const view = render(providers(scenario.element(), scenario.entry));
      await settle(scenario.name);
      if (scenario.kind === "dialog") {
        const dialog = screen.getByRole("dialog");
        violations.push(...(await focusViolations(scenario.name, dialog, opener)));
      }
      violations.push(
        ...auditDom(scenario.name, scenario.kind === "route" ? view.container : document.body, {
          requireLandmark: scenario.kind === "route",
        }),
      );
      view.unmount();
      if (scenario.kind === "dialog" && document.activeElement !== opener) {
        violations.push({
          scenario: scenario.name, rule: "focus-restore", target: "dialog",
          detail: "focus did not return to the opener",
        });
      }
      opener.remove();
    }

    const css = readFileSync(resolve(process.cwd(), "src/index.css"), "utf8");
    violations.push(...tokenContrastViolations(css));
    const unique = [...new Map(violations.map((v) => [violationKey(v), v])).values()].sort((a, b) =>
      violationKey(a).localeCompare(violationKey(b)),
    );
    const keys = unique.map(violationKey);

    if (process.env.UPDATE_A11Y_BASELINE === "1") {
      writeFileSync(BASELINE_PATH, `${JSON.stringify(keys, null, 2)}\n`);
      return;
    }
    const recorded = JSON.parse(readFileSync(BASELINE_PATH, "utf8")) as string[];
    expect(newViolations(unique, recorded)).toEqual([]);
    // A fixed violation must leave the baseline, or it silently suppresses a
    // future regression of the same kind.
    expect(staleBaselineEntries(unique, recorded)).toEqual([]);
  }, 120000);
});
