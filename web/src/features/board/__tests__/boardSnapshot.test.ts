import { QueryClient } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import { BoardSnapshot } from "@/lib/api";
import { fetchBoardSnapshot, snapshotEtagKey } from "../boardSnapshot";
import { snapshotKey } from "../useRescheduleCard";

const snapshot = (total: number): BoardSnapshot =>
  ({ definition: { id: "b1" }, columns: [], total }) as unknown as BoardSnapshot;

function jsonResponse(body: unknown, status = 200, etag?: string): Response {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  if (etag) headers.ETag = etag;
  return new Response(status === 304 ? null : JSON.stringify({ data: body }), { status, headers });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("fetchBoardSnapshot", () => {
  it("stores the ETag and reuses the cached snapshot on 304", async () => {
    const client = new QueryClient();
    client.setQueryData(snapshotKey("b1"), snapshot(3));
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(snapshot(3), 200, '"v1"'))
      .mockResolvedValueOnce(jsonResponse(null, 304, '"v1"'));
    vi.stubGlobal("fetch", fetchMock);

    await expect(fetchBoardSnapshot(client, "b1")).resolves.toEqual(snapshot(3));
    expect(client.getQueryData(snapshotEtagKey("b1"))).toBe('"v1"');
    expect(fetchMock.mock.calls[0][1].headers["If-None-Match"]).toBeUndefined();

    await expect(fetchBoardSnapshot(client, "b1")).resolves.toEqual(snapshot(3));
    expect(fetchMock.mock.calls[1][1].headers["If-None-Match"]).toBe('"v1"');
  });

  it("replaces the cached snapshot when the board changed", async () => {
    const client = new QueryClient();
    client.setQueryData(snapshotKey("b1"), snapshot(3));
    client.setQueryData(snapshotEtagKey("b1"), '"v1"');
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(jsonResponse(snapshot(4), 200, '"v2"')),
    );

    await expect(fetchBoardSnapshot(client, "b1")).resolves.toEqual(snapshot(4));
    expect(client.getQueryData(snapshotEtagKey("b1"))).toBe('"v2"');
  });

  it("fetches the body when 304 arrives with nothing cached", async () => {
    const client = new QueryClient();
    client.setQueryData(snapshotEtagKey("b1"), '"v1"');
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(null, 304, '"v1"'))
      .mockResolvedValueOnce(jsonResponse(snapshot(3), 200, '"v1"'));
    vi.stubGlobal("fetch", fetchMock);

    await expect(fetchBoardSnapshot(client, "b1")).resolves.toEqual(snapshot(3));
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
