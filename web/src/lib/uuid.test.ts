import { describe, expect, it } from "vitest";
import { isUuidShape, isUuidV4 } from "./uuid";

const v4 = "a1000000-0000-4000-8000-000000000001";
const v1 = "a1000000-0000-1000-8000-000000000001";

describe("uuid predicates", () => {
  it("v4 matches the server's strict id validation", () => {
    expect(isUuidV4(v4)).toBe(true);
    expect(isUuidV4(v1)).toBe(false);
    expect(isUuidV4(v4.toUpperCase())).toBe(false);
    expect(isUuidV4("not-a-uuid")).toBe(false);
  });

  it("shape accepts any version and case", () => {
    expect(isUuidShape(v4)).toBe(true);
    expect(isUuidShape(v1)).toBe(true);
    expect(isUuidShape(v4.toUpperCase())).toBe(true);
    expect(isUuidShape(" a1000000-0000-4000-8000-000000000001 ")).toBe(true);
    expect(isUuidShape("nope")).toBe(false);
  });
});
