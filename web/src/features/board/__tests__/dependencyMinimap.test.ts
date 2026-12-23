import { describe, expect, it } from "vitest";
import {
  contentToMinimap,
  minimapBox,
  minimapToContent,
  viewForMinimapPoint,
  viewportRect,
} from "../dependencyMinimap";

describe("dependencyMinimap", () => {
  const box = minimapBox(1000, 500, 200, 100);

  it("fits content into the minimap preserving aspect ratio", () => {
    expect(box.scale).toBeCloseTo(0.2);
    expect(box.offsetX).toBeCloseTo(0);
    expect(box.offsetY).toBeCloseTo(0);
    expect(contentToMinimap(500, 250, box)).toEqual({ x: 100, y: 50 });
  });

  it("normalizes a zero-sized container instead of producing negative offsets", () => {
    const tiny = minimapBox(100, 100, 0, 0);
    expect(tiny.width).toBe(1);
    expect(tiny.height).toBe(1);
    expect(tiny.scale).toBeGreaterThan(0);
    expect(tiny.offsetX).toBeGreaterThanOrEqual(0);
    expect(tiny.offsetY).toBeGreaterThanOrEqual(0);
  });

  it("clamps minimap points to the content", () => {
    expect(minimapToContent(-10, 600, box)).toEqual({ x: 0, y: 500 });
    expect(minimapToContent(150, 25, box)).toEqual({ x: 750, y: 125 });
  });

  it("maps the viewport into minimap coordinates", () => {
    const rect = viewportRect({ x: 0, y: 0, scale: 1 }, 200, 100, box);
    expect(rect.x).toBeCloseTo(0);
    expect(rect.y).toBeCloseTo(0);
    expect(rect.width).toBeCloseTo(40);
    expect(rect.height).toBeCloseTo(20);

    // A zoomed, panned viewport clips to the content bounds.
    const zoomed = viewportRect({ x: -100, y: -50, scale: 2 }, 200, 100, box);
    expect(zoomed.x).toBeCloseTo(10);
    expect(zoomed.y).toBeCloseTo(5);
    expect(zoomed.width).toBeCloseTo(20);
    expect(zoomed.height).toBeCloseTo(10);
  });

  it("centers the clicked content point in the viewport", () => {
    const next = viewForMinimapPoint(100, 50, 1, 200, 100, box);
    expect(next).toEqual({ x: -400, y: -200 });
  });
});
