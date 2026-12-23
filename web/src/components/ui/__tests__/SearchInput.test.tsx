import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { SearchInput } from "../SearchInput";

describe("SearchInput", () => {
  it("shows no clear button when empty", () => {
    render(<SearchInput value="" onChange={() => {}} aria-label="Search" />);
    expect(screen.getByLabelText("Search")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Clear search" })).toBeNull();
  });

  it("forwards typing", () => {
    const onChange = vi.fn();
    render(<SearchInput value="" onChange={onChange} aria-label="Search" />);
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: "bug" } });
    expect(onChange).toHaveBeenCalledWith("bug");
  });

  it("clears the value and runs the clear callback", () => {
    const onChange = vi.fn();
    const onClear = vi.fn();
    render(<SearchInput value="bug" onChange={onChange} onClear={onClear} aria-label="Search" />);
    fireEvent.click(screen.getByRole("button", { name: "Clear search" }));
    expect(onChange).toHaveBeenCalledWith("");
    expect(onClear).toHaveBeenCalledTimes(1);
  });
});
