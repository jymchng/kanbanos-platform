import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { contrastRatio, parseHexColor } from "@/lib/color";
import { EDGE_COLORS, GRAPH_NODE_STROKES } from "../DependencyGraphView";

// Each theme's page background: light paper and the dark reading room.
const LIGHT_PAGE = "#F1EBDD";
const DARK_PAGE = "#12100B";

const css = readFileSync("src/index.css", "utf8");
const themes = [
  { name: "light", block: css.slice(css.lastIndexOf("\n:root {")), page: LIGHT_PAGE },
  { name: "dark", block: css.slice(css.lastIndexOf("\n.dark {")), page: DARK_PAGE },
];

function valueIn(block: string, token: string): string | null {
  return block.match(new RegExp(`--${token}:\\s*(#[0-9a-f]{6})`, "i"))?.[1] ?? null;
}

function tokenOf(value: string): string {
  return value.match(/var\(--([a-z0-9-]+)\)/)?.[1] ?? "";
}

const allColors = { ...EDGE_COLORS, ...GRAPH_NODE_STROKES };

describe("dependency graph colours in both themes", () => {
  it("references CSS tokens rather than fixed hex values", () => {
    for (const value of Object.values(allColors)) expect(value).toMatch(/^var\(--[a-z0-9-]+\)$/);
  });

  for (const theme of themes) {
    it(`keeps every edge and node colour above 3:1 in the ${theme.name} theme`, () => {
      const page = parseHexColor(theme.page)!;
      for (const [name, value] of Object.entries(allColors)) {
        const token = tokenOf(value);
        const colour = valueIn(theme.block, token);
        expect(colour, `${name} (${token}) missing from the ${theme.name} theme`).toBeTruthy();
        expect(contrastRatio(parseHexColor(colour!)!, page), `${name} in ${theme.name}`).toBeGreaterThanOrEqual(3);
      }
    });
  }

  it("still separates the edge meanings by hue", () => {
    expect(new Set(Object.values(EDGE_COLORS)).size).toBe(Object.keys(EDGE_COLORS).length);
  });
});
