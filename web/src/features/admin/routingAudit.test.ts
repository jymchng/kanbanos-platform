import { describe, expect, it } from "vitest";
import type { AutomationRoutingSnapshot } from "@/lib/api";
import { pageBounds, reorderRouting, routingDiff } from "./routingAudit";

const snapshot = (overrides: Partial<AutomationRoutingSnapshot> = {}): AutomationRoutingSnapshot => ({
  alert_routing: [],
  alert_fallback_recipients: [],
  ...overrides,
});

describe("routingDiff", () => {
  it("renders only the changed fields", () => {
    const before = snapshot({ alert_routing: [{ recipients: ["a"] }], alert_fallback_recipients: ["f"] });
    const after = snapshot({ alert_routing: [{ recipients: ["b"] }], alert_fallback_recipients: ["f"] });
    expect(routingDiff(before, after)).toEqual([
      {
        field: "alert_routing",
        label: "Routing",
        before: '[{"recipients":["a"]}]',
        after: '[{"recipients":["b"]}]',
      },
    ]);
  });

  it("returns nothing for an unchanged snapshot and treats nil as empty", () => {
    expect(routingDiff(snapshot(), snapshot())).toEqual([]);
    const nilSnapshot = { alert_routing: null, alert_fallback_recipients: null } as unknown as AutomationRoutingSnapshot;
    expect(routingDiff(nilSnapshot, snapshot())).toEqual([]);
  });
});

describe("pageBounds", () => {
  it("clamps the page and reports previous/next", () => {
    expect(pageBounds(25, 10, 0)).toEqual({ offset: 0, hasPrevious: false, hasNext: true });
    expect(pageBounds(25, 10, 2)).toEqual({ offset: 20, hasPrevious: true, hasNext: false });
    expect(pageBounds(25, 10, 9)).toEqual({ offset: 20, hasPrevious: true, hasNext: false });
    expect(pageBounds(0, 10, 0)).toEqual({ offset: 0, hasPrevious: false, hasNext: false });
  });
});

describe("reorderRouting", () => {
  it("moves a rule and keeps valid JSON", () => {
    const text = JSON.stringify([{ id: "a" }, { id: "b" }, { id: "c" }]);
    const reordered = reorderRouting(text, 0, 2);
    expect(JSON.parse(reordered)).toEqual([{ id: "b" }, { id: "c" }, { id: "a" }]);
  });

  it("leaves invalid JSON or out-of-range moves untouched", () => {
    expect(reorderRouting("not json", 0, 1)).toBe("not json");
    expect(reorderRouting("[]", 0, 2)).toBe("[]");
  });
});
