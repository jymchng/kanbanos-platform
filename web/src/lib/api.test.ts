import { afterEach, describe, expect, it, vi } from "vitest";
import { api, getIdentity, getTask, listIdentitiesByIds, updateTask } from "./api";
import { RATE_LIMIT_EVENT, type RateLimitNotice } from "./rateLimit";

function respondWith(body: unknown) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify(body), { status: 409 })),
  );
}

describe("API errors", () => {
  afterEach(() => vi.unstubAllGlobals());

  const error = { code: "concurrency_conflict", message: "task was modified concurrently", details: null };

  it.each([
    ["the server's data envelope", { data: { error } }],
    ["a top-level error", { error }],
  ])("reads the code and message from %s", async (_name, body) => {
    respondWith(body);
    const expected = { code: error.code, message: error.message, status: 409 };
    await expect(updateTask("t1", { title: "x" }, 1)).rejects.toMatchObject(expected);
    await expect(api.post("/agent/tasks/t1/claim", { expected_version: 1 })).rejects.toMatchObject(expected);
  });

  it("falls back to a generic error without an error body", async () => {
    respondWith(null);
    await expect(updateTask("t1", { title: "x" }, 1)).rejects.toMatchObject({ code: "internal_error", status: 409 });
  });

  it("sends one ids query parameter per identity", async () => {
    const fetchMock = vi.fn(
      async (_url: string, _init?: RequestInit) =>
        new Response(JSON.stringify({ data: [], meta: { total: 0, limit: 50, offset: 0 } }), { status: 200 }),
    );
    vi.stubGlobal("fetch", fetchMock);

    await listIdentitiesByIds(["a1000000-0000-4000-8000-000000000001", "a1000000-0000-4000-8000-000000000002"]);
    const url = String(fetchMock.mock.calls[0][0]);
    expect(url).toContain("ids=a1000000-0000-4000-8000-000000000001&ids=a1000000-0000-4000-8000-000000000002");
  });

  it("reads one identity out of the answer that has its memberships", async () => {
    const identity = { id: "a1", display_name: "Atlas" };
    vi.stubGlobal("fetch", vi.fn(async () =>
      new Response(JSON.stringify({ data: { identity, memberships: [] } }), { status: 200 })));
    await expect(getIdentity("a1")).resolves.toEqual(identity);
  });

  it("passes the abort signal to fetch and rejects with AbortError", async () => {    const controller = new AbortController();
    let seen: AbortSignal | undefined;
    vi.stubGlobal(
      "fetch",
      vi.fn((_url: string, init: RequestInit) => {
        seen = init.signal ?? undefined;
        return new Promise<Response>((_resolve, reject) => {
          init.signal?.addEventListener(
            "abort",
            () => reject(new DOMException("Aborted", "AbortError")),
            { once: true },
          );
        });
      }),
    );

    const pending = getTask("t1", controller.signal);
    controller.abort();

    await expect(pending).rejects.toMatchObject({ name: "AbortError" });
    expect(seen).toBe(controller.signal);
  });
});

describe("rate limiting", () => {
  afterEach(() => vi.unstubAllGlobals());

  const limited = (retryAfter = "0") =>
    new Response(JSON.stringify({ error: { code: "rate_limited", message: "slow down" } }), {
      status: 429,
      headers: { "Retry-After": retryAfter },
    });
  const ok = () => new Response(JSON.stringify({ data: { value: 1 } }), { status: 200 });
  const unavailable = () =>
    new Response(JSON.stringify({ error: { code: "unavailable", message: "maintenance" } }), {
      status: 503,
      headers: { "Retry-After": "0" },
    });

  function collectNotices(): { notices: RateLimitNotice[]; stop: () => void } {
    const notices: RateLimitNotice[] = [];
    const listener = (event: Event) => notices.push((event as CustomEvent<RateLimitNotice>).detail);
    window.addEventListener(RATE_LIMIT_EVENT, listener);
    return { notices, stop: () => window.removeEventListener(RATE_LIMIT_EVENT, listener) };
  }

  it("retries an idempotent request after 429", async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(limited()).mockResolvedValueOnce(ok());
    vi.stubGlobal("fetch", fetchMock);

    await expect(api.get("/thing")).resolves.toEqual({ data: { value: 1 } });
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(fetchMock.mock.calls[1][1]).toMatchObject({ method: "GET" });
  });

  it("retries an idempotent request after 503 without a rate-limit notice", async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(unavailable()).mockResolvedValueOnce(ok());
    vi.stubGlobal("fetch", fetchMock);
    const { notices, stop } = collectNotices();

    await expect(api.get("/thing")).resolves.toEqual({ data: { value: 1 } });
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(notices).toEqual([]);
    stop();
  });

  it("does not retry a non-idempotent request on 503", async () => {
    const fetchMock = vi.fn(async () => unavailable());
    vi.stubGlobal("fetch", fetchMock);

    await expect(api.post("/thing", { a: 1 })).rejects.toMatchObject({ status: 503 });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("gives up after the retry budget and reports the 429", async () => {
    const fetchMock = vi.fn(async () => limited());
    vi.stubGlobal("fetch", fetchMock);

    await expect(api.get("/thing")).rejects.toMatchObject({ status: 429, code: "rate_limited" });
    expect(fetchMock).toHaveBeenCalledTimes(3); // initial attempt + 2 retries
  });

  it.each([
    ["POST", () => api.post("/thing", { a: 1 })],
    ["PATCH", () => api.patch("/thing", { a: 1 })],
  ])("never retries a non-idempotent %s", async (_method, call) => {
    const fetchMock = vi.fn(async () => limited());
    vi.stubGlobal("fetch", fetchMock);

    await expect(call()).rejects.toMatchObject({ status: 429 });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("does not retry when Retry-After asks for a long wait", async () => {
    const fetchMock = vi.fn(async () => limited("3600"));
    vi.stubGlobal("fetch", fetchMock);
    const { notices, stop } = collectNotices();

    await expect(api.get("/thing")).rejects.toMatchObject({ status: 429 });
    stop();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(notices[0]).toMatchObject({ retried: false, retryAfterMs: 30_000 });
  });

  it("announces the retry for idempotent requests", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(limited("2")).mockResolvedValueOnce(ok()));
    const { notices, stop } = collectNotices();

    await api.get("/thing");
    stop();
    expect(notices[0]).toMatchObject({
      path: "/thing",
      method: "GET",
      attempt: 1,
      retryAfterMs: 2000,
      retried: true,
    });
  });

  it("announces a 429 it will not retry for writes", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => limited("2")));
    const { notices, stop } = collectNotices();

    await expect(api.post("/thing", {})).rejects.toMatchObject({ status: 429 });
    stop();
    expect(notices[0]).toMatchObject({ method: "POST", retried: false, retryAfterMs: 2000 });
  });
});
