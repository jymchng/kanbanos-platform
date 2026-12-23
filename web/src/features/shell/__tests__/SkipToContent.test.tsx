import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { MAIN_CONTENT_ID, SkipToContent } from "../SkipToContent";

describe("SkipToContent", () => {
  it("links to the shell main landmark", () => {
    render(<SkipToContent />);

    const link = screen.getByRole("link", { name: "Skip to main content" });
    expect(link.getAttribute("href")).toBe(`#${MAIN_CONTENT_ID}`);
  });

  it("stays visually hidden until focused", () => {
    render(<SkipToContent />);

    const link = screen.getByRole("link", { name: "Skip to main content" });
    expect(link.className).toContain("sr-only");
    expect(link.className).toContain("focus:not-sr-only");
  });
});
