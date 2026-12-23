import type { ReactElement } from "react";
import { render } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { RoutingPinsPanel } from "../RoutingPinsPanel";
import { RoutingRulesPanel } from "../RoutingRulesPanel";
import { RoutingVersionsPanel } from "../RoutingVersionsPanel";

beforeEach(() => window.localStorage.clear());

/**
 * Re-rendering with the same value must not parse the rule set again, while a
 * changed value must.
 */
function expectParsedOncePerValue(renderValue: (value: string) => ReactElement) {
  const { rerender } = render(renderValue("[]"));
  const parse = vi.spyOn(JSON, "parse");
  try {
    rerender(renderValue("[]"));
    expect(parse).toHaveBeenCalledTimes(0);

    rerender(renderValue('[{"recipients":["agent-1"]}]'));
    expect(parse).toHaveBeenCalledTimes(1);
  } finally {
    parse.mockRestore();
  }
}

describe("routing panels memoize JSON parsing", () => {
  it("RoutingRulesPanel", () => {
    expectParsedOncePerValue((value) => <RoutingRulesPanel value={value} onChange={() => {}} />);
  });

  it("RoutingVersionsPanel", () => {
    expectParsedOncePerValue((value) => (
      <RoutingVersionsPanel value={value} onChange={() => {}} tenantId="tenant-1" rulesetKey="rules-1" />
    ));
  });

  it("RoutingPinsPanel", () => {
    expectParsedOncePerValue((value) => (
      <RoutingPinsPanel value={value} tenantId="tenant-1" rulesetKey="rules-1" />
    ));
  });
});
