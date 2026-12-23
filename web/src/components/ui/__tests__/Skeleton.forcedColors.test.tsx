import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Skeleton } from "../Skeleton";

describe("Skeleton in forced-colors mode", () => {
  it("keeps a border so the placeholder does not vanish into Canvas", () => {
    const { container } = render(<Skeleton className="h-4 w-10" />);
    const node = container.firstElementChild as HTMLElement;
    // Background colours are forced to Canvas, so without a border the block
    // is white-on-white in Windows High Contrast / forced-colors mode.
    expect(node.className).toContain("forced-colors:border");
  });
});
