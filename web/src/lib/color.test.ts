import { describe, expect, it } from "vitest";
import { contrastRatio, parseHexColor, readableChip, readableTextColor, relativeLuminance, rgbToHex } from "./color";

describe("parseHexColor", () => {
  it("accepts #rgb and #rrggbb", () => {
    expect(parseHexColor("#f59e0b")).toEqual({ r: 245, g: 158, b: 11 });
    expect(parseHexColor("#fff")).toEqual({ r: 255, g: 255, b: 255 });
    expect(parseHexColor("22c55e")).toEqual({ r: 34, g: 197, b: 94 });
  });

  it("rejects anything else", () => {
    expect(parseHexColor("rebeccapurple")).toBeNull();
    expect(parseHexColor("#12")).toBeNull();
    expect(parseHexColor(null)).toBeNull();
  });
});

describe("relativeLuminance", () => {
  it("is 0 for black and 1 for white", () => {
    expect(relativeLuminance({ r: 0, g: 0, b: 0 })).toBe(0);
    expect(relativeLuminance({ r: 255, g: 255, b: 255 })).toBe(1);
  });
});

describe("readableTextColor", () => {
  it("uses ink on bright column colours", () => {
    expect(readableTextColor("#f59e0b")).toBe("#1B1811");
    expect(readableTextColor("#22c55e")).toBe("#1B1811");
    expect(readableTextColor("#06b6d4")).toBe("#1B1811");
  });

  it("keeps paper text on the default oxblood and other dark colours", () => {
    expect(readableTextColor("#8e2a22")).toBe("#FFFDF6");
    expect(readableTextColor("#1b1811")).toBe("#FFFDF6");
  });

  it("falls back to paper text for unknown values", () => {
    expect(readableTextColor(undefined)).toBe("#FFFDF6");
    expect(readableTextColor("not-a-colour")).toBe("#FFFDF6");
  });
});

describe("readableChip", () => {
  it("reaches 4.5:1 for every configured column colour", () => {
    // The palette shipped by the default board template plus the mid-tone
    // violet that neither ink nor paper could read on.
    for (const colour of ["#f59e0b", "#22c55e", "#06b6d4", "#94a3b8", "#0ea5e9", "#8b5cf6", "#8e2a22"]) {
      const chip = readableChip(colour);
      const ratio = contrastRatio(parseHexColor(chip.backgroundColor)!, parseHexColor(chip.color)!);
      expect(ratio).toBeGreaterThanOrEqual(4.5);
    }
  });

  it("leaves already-readable colours unchanged", () => {
    expect(readableChip("#8e2a22")).toEqual({ backgroundColor: "#8E2A22", color: "#FFFDF6" });
  });

  it("falls back to the default oxblood for unknown values", () => {
    expect(readableChip(undefined)).toEqual({ backgroundColor: "#8E2A22", color: "#FFFDF6" });
  });
});

describe("readableChip contrast guarantee", () => {
  it("returns an AA pair for every sampled tenant colour", () => {
    const failures: string[] = [];
    for (let r = 0; r <= 255; r += 17) {
      for (let g = 0; g <= 255; g += 17) {
        for (let b = 0; b <= 255; b += 17) {
          const background = rgbToHex({ r, g, b });
          const chip = readableChip(background);
          const ratio = contrastRatio(parseHexColor(chip.backgroundColor)!, parseHexColor(chip.color)!);
          if (ratio < 4.5) failures.push(`${background} -> ${chip.backgroundColor}/${chip.color} = ${ratio.toFixed(2)}`);
        }
      }
    }
    expect(failures.slice(0, 10)).toEqual([]);
  });
});
