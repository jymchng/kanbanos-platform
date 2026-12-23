import { describe, expect, it } from "vitest";
import { nextRenderBudget } from "./renderBudgetPolicy";

describe("nextRenderBudget", () => {
  it("records three times the measured time when there is no budget yet", () => {
    expect(nextRenderBudget(undefined, 10)).toBe(30);
  });

  it("never tightens a ceiling recorded on slower hardware", () => {
    expect(nextRenderBudget(318, 55)).toBe(318);
  });

  it("raises the ceiling when the measured time grows", () => {
    expect(nextRenderBudget(20, 55)).toBe(165);
  });

  it("never writes NaN for a corrupt budget or measurement", () => {
    expect(nextRenderBudget(Number.NaN, 10)).toBe(30);
    expect(nextRenderBudget(318, Number.NaN)).toBe(318);
    expect(nextRenderBudget(undefined, Number.POSITIVE_INFINITY)).toBe(0);
  });
});
