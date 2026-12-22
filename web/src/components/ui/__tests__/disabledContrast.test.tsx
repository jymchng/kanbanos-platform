import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Button } from "../Button";
import { Input } from "../Input";
import { Select } from "../Select";
import { Textarea } from "../Textarea";

/**
 * Disabled controls used to be faded with opacity-50, which left primary and
 * danger buttons at 1.7-3.4:1. They now switch to a neutral, legible palette
 * instead. jsdom cannot measure the resulting colours, so guard the classes.
 */
describe("disabled controls stay legible", () => {
  it("uses a neutral palette for disabled buttons", () => {
    render(<Button disabled>Save draft</Button>);
    const button = screen.getByRole("button", { name: "Save draft" });
    expect(button.className).not.toContain("disabled:opacity-50");
    expect(button.className).toContain("disabled:bg-slate-900");
    expect(button.className).toContain("disabled:text-slate-500");
    expect(button.className).toContain("disabled:border-slate-700");
  });

  it("keeps disabled form text readable", () => {
    render(
      <>
        <Input disabled placeholder="Short note" />
        <Select disabled aria-label="Type" />
        <Textarea disabled aria-label="Reason" />
      </>,
    );
    for (const el of [screen.getByPlaceholderText("Short note"), screen.getByLabelText("Type"), screen.getByLabelText("Reason")]) {
      expect(el.className).not.toContain("disabled:opacity-50");
      expect(el.className).toContain("disabled:text-slate-500");
    }
  });
});
