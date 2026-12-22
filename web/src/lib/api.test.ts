import { afterEach, describe, expect, it, vi } from "vitest";
import { api, updateTask } from "./api";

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
});
