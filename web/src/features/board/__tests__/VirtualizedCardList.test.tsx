import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { VirtualizedCardList } from "../VirtualizedCardList";

const items = Array.from({ length: 100 }, (_, index) => String(index));

function renderList(threshold = 5) {
  return render(
    <div style={{ height: 400 }}>
      <VirtualizedCardList
        items={items}
        itemKey={(item) => item}
        renderItem={(item) => (
          <button type="button" data-testid={`item-${item}`}>
            {item}
          </button>
        )}
        estimateSize={100}
        gap={0}
        overscan={4}
        threshold={threshold}
        fallbackViewportHeight={400}
        label="cards"
      />
    </div>,
  );
}

function mountedKeys(container: HTMLElement): string[] {
  return Array.from(container.querySelectorAll<HTMLElement>("[data-virtual-key]"))
    .map((element) => element.getAttribute("data-virtual-key") ?? "")
    .sort((a, b) => Number(a) - Number(b));
}

describe("VirtualizedCardList", () => {
  it("mounts only the visible window plus overscan", () => {
    const { container } = renderList();
    const mounted = mountedKeys(container);
    expect(mounted.length).toBeLessThan(12);
    expect(mounted).toContain("0");
    expect(mounted).not.toContain("99");
  });

  it("renders short lists in full", () => {
    const { container } = render(
      <VirtualizedCardList
        items={["a", "b", "c"]}
        itemKey={(item) => item}
        renderItem={(item) => <span>{item}</span>}
        threshold={5}
        fallbackViewportHeight={400}
      />,
    );
    expect(container.querySelectorAll("[data-virtual-key]").length).toBe(3);
  });

  it("moves the window on scroll", () => {
    const { container } = renderList();
    const list = screen.getByRole("list");
    fireEvent.scroll(list, { target: { scrollTop: 5000 } });

    const mounted = mountedKeys(container);
    expect(mounted).not.toContain("0");
    expect(mounted.some((key) => Number(key) >= 49 && Number(key) <= 58)).toBe(true);
  });

  it("keeps a focused card mounted when it scrolls out of the window", () => {
    const { container } = renderList();
    const first = screen.getByTestId("item-0");
    act(() => first.focus());
    expect(document.activeElement).toBe(first);

    fireEvent.scroll(screen.getByRole("list"), { target: { scrollTop: 5000 } });

    expect(mountedKeys(container)).toContain("0");
    expect(document.activeElement).toBe(first);
  });

  it("exposes list semantics for the mounted window", () => {
    renderList();
    const list = screen.getByRole("list", { name: "cards" });
    const firstItem = list.querySelector<HTMLElement>('[role="listitem"]');
    expect(firstItem?.getAttribute("aria-setsize")).toBe("100");
    expect(firstItem?.getAttribute("aria-posinset")).toBe("1");
  });
});
