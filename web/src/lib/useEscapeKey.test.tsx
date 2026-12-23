import { fireEvent, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useEscapeKey } from "./useEscapeKey";

describe("useEscapeKey", () => {
  it("runs only while active and only for Escape", () => {
    const onEscape = vi.fn();
    const { rerender } = renderHook(({ active }) => useEscapeKey(active, onEscape), {
      initialProps: { active: false },
    });

    fireEvent.keyDown(window, { key: "Escape" });
    expect(onEscape).not.toHaveBeenCalled();

    rerender({ active: true });
    fireEvent.keyDown(window, { key: "Enter" });
    expect(onEscape).not.toHaveBeenCalled();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(onEscape).toHaveBeenCalledTimes(1);

    rerender({ active: false });
    fireEvent.keyDown(window, { key: "Escape" });
    expect(onEscape).toHaveBeenCalledTimes(1);
  });

  it("respects preventDefault and the editable option", () => {
    const onEscape = vi.fn();
    renderHook(() => useEscapeKey(true, onEscape, { ignoreEditable: true }));

    const input = document.createElement("input");
    document.body.append(input);
    fireEvent.keyDown(input, { key: "Escape" });
    expect(onEscape).not.toHaveBeenCalled();

    fireEvent.keyDown(window, { key: "Escape" });
    expect(onEscape).toHaveBeenCalledTimes(1);

    const claimed = new KeyboardEvent("keydown", { key: "Escape", cancelable: true });
    claimed.preventDefault();
    window.dispatchEvent(claimed);
    expect(onEscape).toHaveBeenCalledTimes(1);
    input.remove();
  });
});
