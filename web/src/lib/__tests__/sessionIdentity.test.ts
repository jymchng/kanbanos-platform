import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  getSessionIdentity,
  invalidateSessionIdentity,
  SessionIdentity,
  setSessionIdentity,
} from "../api";

// Matches IDENTITY_KEY in api.ts; kept private there on purpose.
const STORAGE_KEY = "kanbanos_identity";

const identity = (id = "identity-1"): SessionIdentity => ({
  id,
  type: "human",
  username: "alice",
  display_name: "Alice Admin",
  tenant_id: "tenant-1",
  tenant_slug: "acme",
});

beforeEach(() => {
  window.localStorage.clear();
  invalidateSessionIdentity();
  vi.restoreAllMocks();
});

describe("getSessionIdentity caching", () => {
  it("returns a just-written identity without parsing again", () => {
    setSessionIdentity(identity());
    const parse = vi.spyOn(JSON, "parse");

    expect(getSessionIdentity()?.id).toBe("identity-1");
    expect(getSessionIdentity()?.id).toBe("identity-1");
    expect(parse).not.toHaveBeenCalled();
  });

  it("parses an externally written value once and reuses it", () => {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(identity("external")));
    const parse = vi.spyOn(JSON, "parse");

    expect(getSessionIdentity()?.id).toBe("external");
    expect(getSessionIdentity()?.id).toBe("external");
    expect(parse).toHaveBeenCalledTimes(1);
  });

  it("picks up a value changed by another tab", () => {
    expect(getSessionIdentity()).toBeNull();
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(identity("other-tab")));

    expect(getSessionIdentity()?.id).toBe("other-tab");
  });

  it("re-parses after an explicit invalidation", () => {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(identity()));
    expect(getSessionIdentity()?.id).toBe("identity-1");
    const parse = vi.spyOn(JSON, "parse");

    invalidateSessionIdentity();
    expect(getSessionIdentity()?.id).toBe("identity-1");
    expect(parse).toHaveBeenCalledTimes(1);
  });

  it("clears the cache when the identity is removed", () => {
    setSessionIdentity(identity());
    setSessionIdentity(null);

    expect(getSessionIdentity()).toBeNull();
    expect(window.localStorage.getItem(STORAGE_KEY)).toBeNull();
  });

  it("returns null for corrupt JSON and recovers on the next value", () => {
    window.localStorage.setItem(STORAGE_KEY, "{not json");
    expect(getSessionIdentity()).toBeNull();

    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(identity("recovered")));
    expect(getSessionIdentity()?.id).toBe("recovered");
  });
});
