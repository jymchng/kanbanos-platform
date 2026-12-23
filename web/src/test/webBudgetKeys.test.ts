import { describe, expect, it } from "vitest";
// @ts-expect-error -- plain JS helper shared with the build script
import { budgetKeyFor } from "../../scripts/budget-keys.mjs";

describe("budgetKeyFor", () => {
  it("drops the Vite content hash from shared chunk names", () => {
    expect(budgetKeyFor("_BoardPage-Lx5CTLai.js")).toBe("_BoardPage.js");
    expect(budgetKeyFor("_TaskDrawer-C6w7E2-B.js")).toBe("_TaskDrawer.js");
    expect(budgetKeyFor("index-D3f4Gh5j.js")).toBe("index.js");
  });

  it("keeps source-path entries and names without a hash", () => {
    expect(budgetKeyFor("src/features/board/BoardPage.tsx")).toBe("src/features/board/BoardPage.tsx");
    expect(budgetKeyFor("index.html")).toBe("index.html");
    expect(budgetKeyFor("__total__")).toBe("__total__");
  });
});
