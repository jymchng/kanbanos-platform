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

  it("uses logical placement and suppresses the native search cancel", () => {
    render(
      <div dir="rtl">
        <SearchInput value="bug" onChange={() => {}} aria-label="Search" />
      </div>,
    );
    const input = screen.getByLabelText("Search");
    const clear = screen.getByRole("button", { name: "Clear search" });
    expect(input.getAttribute("type")).toBe("search");
    expect(input.className).toContain("pe-7");
    expect(input.className).toContain("[&::-webkit-search-cancel-button]:hidden");
    expect(clear.className).toContain("end-1");
    expect(clear.className).not.toContain("right-1");
  });

  it("clears on Escape only when there is text", () => {
    const onChange = vi.fn();
    const onClear = vi.fn();
    const { rerender } = render(
      <SearchInput value="bug" onChange={onChange} onClear={onClear} aria-label="Search" />,
    );
    fireEvent.keyDown(screen.getByLabelText("Search"), { key: "Escape" });
    expect(onChange).toHaveBeenCalledWith("");
    expect(onClear).toHaveBeenCalledTimes(1);

    onChange.mockClear();
    onClear.mockClear();
    rerender(<SearchInput value="" onChange={onChange} onClear={onClear} aria-label="Search" />);
    fireEvent.keyDown(screen.getByLabelText("Search"), { key: "Escape" });
    expect(onChange).not.toHaveBeenCalled();
    expect(onClear).not.toHaveBeenCalled();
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
