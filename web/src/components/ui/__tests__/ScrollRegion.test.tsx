import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ScrollRegion } from "../ScrollRegion";

describe("ScrollRegion", () => {
  it("is a named, keyboard-focusable region with a focus ring", () => {
    render(
      <ScrollRegion label="Flow table">
        <table>
          <tbody>
            <tr>
              <td>1</td>
            </tr>
          </tbody>
        </table>
      </ScrollRegion>,
    );
    const region = screen.getByRole("region", { name: "Flow table" });
    expect(region.tabIndex).toBe(0);
    expect(region.className).toContain("focus-visible:ring-2");
    expect(region.querySelector("table")).toBeTruthy();
  });
});
