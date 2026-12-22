import { fireEvent, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useHistoryShortcuts } from "../useHistoryShortcuts";

afterEach(() => {
  document.body.innerHTML = "";
});

function setup() {
  const onUndo = vi.fn();
  const onRedo = vi.fn();
  renderHook(() => useHistoryShortcuts({ onUndo, onRedo }));
  return { onUndo, onRedo };
}

describe("useHistoryShortcuts", () => {
  it("dispatches Ctrl/Cmd+Z to undo and Shift to redo", () => {
    const { onUndo, onRedo } = setup();

    fireEvent.keyDown(window, { key: "z", ctrlKey: true });
    expect(onUndo).toHaveBeenCalledTimes(1);
    expect(onRedo).not.toHaveBeenCalled();

    fireEvent.keyDown(window, { key: "Z", metaKey: true, shiftKey: true });
    expect(onRedo).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: "z", metaKey: true });
    expect(onUndo).toHaveBeenCalledTimes(2);
  });

  it("stays out of focused inputs and modified or repeated events", () => {
    const { onUndo, onRedo } = setup();
    const input = document.createElement("input");
    document.body.appendChild(input);

    fireEvent.keyDown(input, { key: "z", ctrlKey: true });
    fireEvent.keyDown(window, { key: "z", ctrlKey: true, altKey: true });
    fireEvent.keyDown(window, { key: "z", ctrlKey: true, repeat: true });
    fireEvent.keyDown(window, { key: "z" });
    expect(onUndo).not.toHaveBeenCalled();
    expect(onRedo).not.toHaveBeenCalled();
  });
});
