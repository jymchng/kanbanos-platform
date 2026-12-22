import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const css = readFileSync("src/index.css", "utf8");
const block = css.slice(css.indexOf("@media (prefers-reduced-motion: reduce)"));

describe("prefers-reduced-motion", () => {
  it("has a reduced-motion block that stops decorative animation and transitions", () => {
    expect(block).not.toBe("");
    expect(block).toContain("animation-duration: 0.01ms !important");
    expect(block).toContain("animation-iteration-count: 1 !important");
    expect(block).toContain("transition-duration: 0.01ms !important");
  });

  it("keeps the loading spinner turning so an in-flight request is still visible", () => {
    expect(block).toMatch(/\.animate-spin\s*\{[^}]*animation-iteration-count:\s*infinite/);
  });
});
