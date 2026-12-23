import { act, fireEvent, render, renderHook, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useListPrefetch } from "../useListPrefetch";

function List({ prefetch }: { prefetch: (id: string) => void }) {
  const intent = useListPrefetch(prefetch);
  return (
    <ul {...intent} aria-label="rows">
      <li data-prefetch-id="a">
        <span>Row A</span>
      </li>
      <li data-prefetch-id="b">
        <span>Row B</span>
      </li>
    </ul>
  );
}

function setOnline(online: boolean) {
  Object.defineProperty(navigator, "onLine", { configurable: true, value: online });
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => {
  vi.useRealTimers();
  setOnline(true);
});

describe("useListPrefetch", () => {
  it("prefetches the hovered row once after the dwell time", () => {
    const prefetch = vi.fn();
    render(<List prefetch={prefetch} />);

    fireEvent.mouseOver(screen.getByText("Row A"));
    act(() => vi.advanceTimersByTime(200));

    expect(prefetch).toHaveBeenCalledTimes(1);
    expect(prefetch).toHaveBeenCalledWith("a");
  });

  it("cancels when the pointer leaves the row", () => {
    const prefetch = vi.fn();
    render(<List prefetch={prefetch} />);

    fireEvent.mouseOver(screen.getByText("Row A"));
    act(() => vi.advanceTimersByTime(60));
    fireEvent.mouseOut(screen.getByText("Row A"), { relatedTarget: document.body });
    act(() => vi.advanceTimersByTime(300));

    expect(prefetch).not.toHaveBeenCalled();
  });

  it("only prefetches the row the pointer settles on", () => {
    const prefetch = vi.fn();
    render(<List prefetch={prefetch} />);

    fireEvent.mouseOver(screen.getByText("Row A"));
    act(() => vi.advanceTimersByTime(60));
    fireEvent.mouseOver(screen.getByText("Row B"));
    act(() => vi.advanceTimersByTime(200));

    expect(prefetch).toHaveBeenCalledTimes(1);
    expect(prefetch).toHaveBeenCalledWith("b");
  });

  it("does nothing while offline", () => {
    setOnline(false);
    const prefetch = vi.fn();
    render(<List prefetch={prefetch} />);

    fireEvent.mouseOver(screen.getByText("Row A"));
    act(() => vi.advanceTimersByTime(600));

    expect(prefetch).not.toHaveBeenCalled();
  });

  it("prefetches on focus and cancels on blur", () => {
    const prefetch = vi.fn();
    render(<List prefetch={prefetch} />);

    fireEvent.focus(screen.getByText("Row A"));
    act(() => vi.advanceTimersByTime(200));
    expect(prefetch).toHaveBeenCalledWith("a");

    fireEvent.focus(screen.getByText("Row B"));
    fireEvent.blur(screen.getByText("Row B"), { relatedTarget: document.body });
    act(() => vi.advanceTimersByTime(200));
    expect(prefetch).toHaveBeenCalledTimes(1);
  });

  it("keeps handler identity across an unrelated rerender", () => {
    const { result, rerender } = renderHook(() => useListPrefetch(vi.fn()));
    const first = result.current;
    rerender();
    expect(result.current).toBe(first);
  });
});
