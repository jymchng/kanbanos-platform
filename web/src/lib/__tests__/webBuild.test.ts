import { beforeEach, expect, it, vi } from "vitest";

const OWN = "aaaaaaaaaaaa";
const NEW = "bbbbbbbbbbbb";

// The state lasts as long as the tab, so each test gets a tab of its own.
async function tab(meta: string | null = OWN) {
  vi.resetModules();
  document.head.innerHTML = meta === null ? "" : `<meta name="kanbanos-build" content="${meta}">`;
  return import("../webBuild");
}
const answer = (build?: string) => new Headers(build === undefined ? {} : { "X-KanbanOS-Web-Build": build });

beforeEach(() => vi.unstubAllGlobals());

it("says once that another build is served", async () => {
  const build = await tab();
  const listener = vi.fn();
  build.onOutdated(listener);
  build.noteServedBuild(answer(OWN));
  expect(build.isOutdated()).toBe(false);
  build.noteServedBuild(answer(NEW));
  build.noteServedBuild(answer("cccccccccccc"));
  build.noteServedBuild(answer(OWN));
  expect(build.isOutdated()).toBe(true);
  expect(listener).toHaveBeenCalledTimes(1);
});

it.each([
  ["the answer names no build", OWN, undefined],
  ["nginx.conf was not prepared", OWN, "__WEB_BUILD__"],
  ["the app runs from the development server", null, NEW],
])("stays quiet when %s", async (_, meta, served) => {
  const build = await tab(meta);
  build.noteServedBuild(answer(served));
  expect(build.isOutdated()).toBe(false);
});

it("notices with a request that is made anyway, also with one that fails", async () => {
  const build = await tab();
  const { getMe } = await import("../api");
  const fetched = vi.fn(async () => new Response("{}", { status: 502, headers: answer(NEW) }));
  vi.stubGlobal("fetch", fetched);
  await getMe().catch(() => undefined);
  expect(build.isOutdated()).toBe(true);
  expect(fetched).toHaveBeenCalledTimes(1);
});
