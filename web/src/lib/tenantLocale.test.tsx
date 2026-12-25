import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { MemoryRouter, Outlet, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { BoardCard } from "@/features/board/BoardCard";
import { TimelineRow } from "@/features/task/TaskActivity";
import { CommentRow } from "@/features/task/TaskThread";
import { getTenant, type TaskComment } from "./api";
import { formatDate, formatNumber } from "./format";
import { getLocale, setLocale } from "./locale";
import { localizedPage } from "./localizedPage";
import { loadTenantLocale, useTenantLocaleSync } from "./tenantLocale";

vi.mock("./api", async (original) => ({
  ...(await original<typeof import("./api")>()),
  getTenant: vi.fn(),
  getToken: () => "token",
  getSessionIdentity: () => ({ tenant_id: "t1" }),
}));

const at = new Date(2026, 11, 25, 12).toISOString();
const noop = () => {};
const nameOf = (id: string) => id;
const nameById = new Map<string, string>();
const card = {
  id: "c1", number: 1, title: "Card", type_key: "task", state_key: "ready", version: 1, assignee_ids: [], due_date: at,
};
const entry = { id: "e1", kind: "transition" as const, at, title: "Moved" };
const row = {
  comment: { id: "m1", author_id: "u1", author_type: "human", body: "Hello", created_at: at } as TaskComment,
  depth: 0,
  hiddenReplies: 0,
};

/** A page with a draft and every memoized component that formats values. */
function PageContent() {
  const [draft, setDraft] = useState("");
  return (
    <>
      <input aria-label="Draft" value={draft} onChange={(e) => setDraft(e.target.value)} />
      <p data-testid="number">{formatNumber(1234.5)}</p>
      <div data-testid="card">
        <BoardCard
          card={card}
          nameById={nameById}
          dragging={false}
          onOpen={noop}
          onDragStart={noop}
          onDragEnd={noop}
          onKeyboardMove={noop}
          onCancel={noop}
          onQuickEdit={noop}
        />
      </div>
      <div data-testid="timeline"><TimelineRow entry={entry} isLast nameOf={nameOf} /></div>
      <div data-testid="comment">
        <CommentRow row={row} nameOf={nameOf} expanded={false} onToggleExpand={noop} onToggleResolve={noop} onReply={noop} />
      </div>
    </>
  );
}
const Page = localizedPage(async () => ({ default: PageContent }));

function Shell() {
  useTenantLocaleSync();
  return <Outlet />;
}

const renderApp = () =>
  render(
    <MemoryRouter>
      <Routes>
        <Route element={<Shell />}>
          <Route path="/" element={<Page />} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );

function deferredTenant() {
  let respond = (_: { id: string; config: { locale: string } }) => {};
  vi.mocked(getTenant).mockReturnValue(new Promise((resolve) => (respond = resolve)));
  return (locale: string) => respond({ id: "t1", config: { locale } });
}

beforeEach(() => setLocale("en-US"));
afterEach(() => {
  setLocale(null);
  vi.mocked(getTenant).mockReset();
});

it("applies the tenant's locale in place and keeps what was typed before it arrived", async () => {
  const respond = deferredTenant();
  renderApp();
  // The page is usable while the request is still open.
  const input = (await screen.findByLabelText("Draft")) as HTMLInputElement;
  fireEvent.change(input, { target: { value: "typed early" } });
  input.focus();
  expect(screen.getByTestId("number").textContent).toBe("1,234.5");
  expect(screen.getByTestId("card").textContent).toContain("12/25/2026");

  await act(async () => respond("de-DE"));

  expect(screen.getByTestId("number").textContent).toBe("1.234,5");
  expect(screen.getByTestId("card").textContent).toContain("25.12.2026");
  for (const id of ["timeline", "comment"]) {
    expect(screen.getByTestId(id).querySelector("[title^='25.12.2026']")).toBeTruthy();
  }
  expect(screen.getByLabelText("Draft")).toBe(input);
  expect(input.value).toBe("typed early");
  expect(document.activeElement).toBe(input);
  expect(window.localStorage.getItem("kanbanos_locale")).toBe("de-DE");
});

it("keeps the cached locale when the tenant cannot be read", async () => {
  vi.mocked(getTenant).mockRejectedValue(new Error("offline"));
  renderApp();
  expect((await screen.findByTestId("number")).textContent).toBe("1,234.5");
  expect(formatDate(at)).toBe("12/25/2026");
});

it("does not let a slow read overwrite a newer saved locale", async () => {
  const respond = deferredTenant();
  const pending = loadTenantLocale("t1");
  setLocale("fr-FR");
  respond("de-DE");
  expect(await pending).toBe(false);
  expect(getLocale()).toBe("fr-FR");
});
