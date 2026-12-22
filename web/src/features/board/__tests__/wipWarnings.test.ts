import { afterEach, describe, expect, it } from "vitest";
import {
  DEFAULT_WIP_THRESHOLDS,
  readWipThresholds,
  wipLabel,
  wipState,
  writeWipThresholds,
} from "../wipWarnings";

afterEach(() => window.localStorage.clear());

describe("wipState", () => {
  it("reports no state without a limit", () => {
    expect(wipState(5, null)).toBe("none");
    expect(wipState(5, undefined)).toBe("none");
    expect(wipState(5, 0)).toBe("none");
  });

  it("marks ok, warning and breach around the limit", () => {
    expect(wipState(3, 5)).toBe("ok");
    expect(wipState(4, 5)).toBe("warning");
    expect(wipState(5, 5)).toBe("breach");
    expect(wipState(6, 5)).toBe("breach");
  });

  it("honors configured thresholds", () => {
    const relaxed = { ...DEFAULT_WIP_THRESHOLDS, warnRatio: 0.5 };
    expect(wipState(2, 5, relaxed)).toBe("ok");
    expect(wipState(3, 5, relaxed)).toBe("warning");
    const lenientBreach = { warnRatio: 0.8, breachRatio: 1.5 };
    expect(wipState(6, 5, lenientBreach)).toBe("warning");
    expect(wipState(8, 5, lenientBreach)).toBe("breach");
  });

  it("labels the header text", () => {
    expect(wipLabel(4, 5, "warning")).toBe("WIP 4/5 · near limit");
    expect(wipLabel(5, 5, "breach")).toBe("WIP 5/5 · breached");
    expect(wipLabel(2, 5, "ok")).toBe("WIP 2/5");
  });
});

describe("wip threshold persistence", () => {
  it("round-trips per board with sane clamping", () => {
    writeWipThresholds("board-1", { warnRatio: 0.9, breachRatio: 1 });
    expect(readWipThresholds("board-1")).toEqual({ warnRatio: 0.9, breachRatio: 1 });
    expect(readWipThresholds("board-2")).toEqual(DEFAULT_WIP_THRESHOLDS);

    window.localStorage.setItem("kanbanos_board_wip:board-3", JSON.stringify({ warnRatio: 2, breachRatio: 0.5 }));
    expect(readWipThresholds("board-3")).toEqual({ warnRatio: 1, breachRatio: 1 });
  });
});
