import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { BOARD_COLUMN_WIDTH_CLASS } from "@/features/board/BoardColumn";

const css = readFileSync("src/index.css", "utf8");
const print = css.slice(css.indexOf("@media print"));

describe("print stylesheet", () => {
  it("hides navigation chrome and interactive controls", () => {
    expect(print).toMatch(/aside,\s*header,/);
    expect(print).toMatch(/button,\s*input,\s*select,\s*textarea/);
  });

  it("lets content flow past the viewport-height shell", () => {
    expect(print).toMatch(/#root > div \{[^}]*height: auto/s);
    expect(print).toMatch(/main \{[^}]*overflow: visible/s);
    expect(print).toMatch(/main \{[^}]*height: auto/s);
  });

  it("prints in ink on white and wraps tables and long text", () => {
    expect(print).toMatch(/background: #fff/);
    expect(print).toMatch(/main \* \{[^}]*background: transparent[^}]*color: #000/s);
    expect(print).toMatch(/table \{[^}]*min-width: 0/s);
    expect(print).toMatch(/th,\s*td,\s*th \*,\s*td \*/);
    expect(print).toMatch(/overflow-wrap: anywhere/);
  });

  it("prints the dark theme as black ink on white", () => {
    expect(print).toMatch(/\.dark \{\s*color-scheme: light/s);
    expect(print).toMatch(/body \{\s*color: #000 !important/s);
    expect(print).toMatch(/main,\s*main \*/);
  });

  it("stacks board columns instead of printing them side by side", () => {
    expect(BOARD_COLUMN_WIDTH_CLASS).toContain("print:w-full");
  });
});
