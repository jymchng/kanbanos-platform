import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { usePanelFocus } from "./usePanelFocus";

const nodes: HTMLElement[] = [];
afterEach(() => {
  for (const node of nodes.splice(0)) node.remove();
});

describe("usePanelFocus", () => {
  it("focuses the first control on open and restores the trigger on close", () => {
    const trigger = document.createElement("button");
    const panel = document.createElement("div");
    const input = document.createElement("input");
    panel.append(input);
    document.body.append(trigger, panel);
    nodes.push(trigger, panel);

    const triggerRef = { current: trigger };
    const panelRef = { current: panel };
    const { rerender } = renderHook(
      ({ open }) => usePanelFocus(open, panelRef, triggerRef),
      { initialProps: { open: false } },
    );

    act(() => rerender({ open: true }));
    expect(document.activeElement).toBe(input);

    act(() => rerender({ open: false }));
    expect(document.activeElement).toBe(trigger);
  });

  it("focuses the panel itself when it has no controls", () => {
    const trigger = document.createElement("button");
    const panel = document.createElement("div");
    panel.tabIndex = -1;
    document.body.append(trigger, panel);
    nodes.push(trigger, panel);

    const { rerender } = renderHook(
      ({ open }) => usePanelFocus(open, { current: panel }, { current: trigger }),
      { initialProps: { open: false } },
    );
    act(() => rerender({ open: true }));
    expect(document.activeElement).toBe(panel);
  });
});
