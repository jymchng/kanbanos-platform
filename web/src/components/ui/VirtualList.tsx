import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { cn } from "./cn";

/**
 * Computes the visible slice for a list of measured row offsets. Rows have
 * variable heights, so the start is found with a binary search and the end by
 * walking forward until the viewport is covered. Pure so it is unit-testable
 * without a DOM.
 */
export function windowForOffsets(
  offsets: number[],
  scrollTop: number,
  viewportHeight: number,
  overscan: number,
): { start: number; end: number } {
  if (offsets.length === 0) return { start: 0, end: 0 };
  let lo = 0;
  let hi = offsets.length - 1;
  let first = 0;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (offsets[mid] <= scrollTop) {
      first = mid;
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }
  const bottom = scrollTop + Math.max(viewportHeight, 0);
  let last = first;
  while (last < offsets.length && offsets[last] < bottom) last += 1;
  return {
    start: Math.max(0, first - overscan),
    end: Math.min(offsets.length, last + overscan),
  };
}

export interface VirtualListProps<T> {
  items: T[];
  getKey: (item: T, index: number) => string;
  renderItem: (item: T, index: number) => React.ReactNode;
  /** Row height used before a row has been measured. */
  estimateSize?: number;
  overscan?: number;
  className?: string;
  /** Called when the viewport nears the end; guard against concurrent loads in the caller. */
  onEndReached?: () => void;
  hasMore?: boolean;
  footer?: React.ReactNode;
  /**
   * Index that must stay mounted and visible, such as the keyboard-focused row.
   * It is rendered even when it falls outside the current window, and the list
   * scrolls it into view when the index changes.
   */
  activeIndex?: number;
}

function MeasuredItem({
  itemKey,
  onMeasure,
  children,
}: {
  itemKey: string;
  onMeasure: (key: string, height: number) => void;
  children: React.ReactNode;
}) {
  const ref = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    const element = ref.current;
    if (!element) return;
    const report = () => {
      const height = element.getBoundingClientRect().height || element.offsetHeight;
      if (height > 0) onMeasure(itemKey, height);
    };
    report();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(report);
    observer.observe(element);
    return () => observer.disconnect();
  }, [itemKey, onMeasure]);
  return <div ref={ref}>{children}</div>;
}

/**
 * Small dependency-free windowing list: only the rows intersecting the
 * viewport (plus an overscan) are mounted, while a spacer keeps the scrollbar
 * honest. Row heights are measured as they render, so variable-height
 * comments and timeline entries work without a fixed row size.
 */
export function VirtualList<T>({
  items,
  getKey,
  renderItem,
  estimateSize = 72,
  overscan = 4,
  className,
  onEndReached,
  hasMore = false,
  footer,
  activeIndex,
}: VirtualListProps<T>) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const heightsRef = useRef(new Map<string, number>());
  const autoRequestedFor = useRef(-1);
  // Auto-scroll only follows a new active row, not a re-measure while the
  // user is reading somewhere else.
  const lastActiveIndex = useRef<number | undefined>(undefined);
  const programmaticScrollTop = useRef(0);
  const userScrolledSinceActive = useRef(false);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(400);
  const [measureVersion, setMeasureVersion] = useState(0);

  useEffect(() => {
    const element = containerRef.current;
    if (!element) return;
    setViewportHeight(element.clientHeight || 400);
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => setViewportHeight(element.clientHeight || 400));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  const measure = useCallback((key: string, height: number) => {
    const previous = heightsRef.current.get(key);
    if (previous !== undefined && Math.abs(previous - height) < 1) return;
    heightsRef.current.set(key, height);
    setMeasureVersion((version) => version + 1);
  }, []);

  const { offsets, total } = useMemo(() => {
    const next = new Array<number>(items.length);
    let accumulated = 0;
    for (let index = 0; index < items.length; index += 1) {
      next[index] = accumulated;
      accumulated += heightsRef.current.get(getKey(items[index], index)) ?? estimateSize;
    }
    return { offsets: next, total: accumulated };
    // measureVersion invalidates the height cache lookup on purpose.
  }, [items, getKey, estimateSize, measureVersion]);

  const { start, end } = useMemo(
    () => windowForOffsets(offsets, scrollTop, viewportHeight, overscan),
    [offsets, scrollTop, viewportHeight, overscan],
  );

  // The active row stays mounted even when it is outside the window, so
  // keyboard focus can move to it before the scroll position catches up.
  const renderIndices = useMemo(() => {
    const indices: number[] = [];
    for (let index = start; index < end; index += 1) indices.push(index);
    if (
      activeIndex !== undefined &&
      activeIndex >= 0 &&
      activeIndex < items.length &&
      (activeIndex < start || activeIndex >= end)
    ) {
      indices.push(activeIndex);
      indices.sort((a, b) => a - b);
    }
    return indices;
  }, [start, end, activeIndex, items.length]);

  // Keep the active row in view. This runs after the row has mounted, so a
  // keyboard move never focuses an unmounted row. A re-measure does not pull
  // the list back once the user has scrolled away from the active row.
  useEffect(() => {
    if (activeIndex === undefined) {
      lastActiveIndex.current = undefined;
      return;
    }
    const element = containerRef.current;
    if (!element || activeIndex < 0 || activeIndex >= items.length) return;
    if (lastActiveIndex.current !== activeIndex) {
      lastActiveIndex.current = activeIndex;
      userScrolledSinceActive.current = false;
    } else if (userScrolledSinceActive.current) {
      return;
    }
    const top = offsets[activeIndex] ?? 0;
    const height = heightsRef.current.get(getKey(items[activeIndex], activeIndex)) ?? estimateSize;
    const viewport = element.clientHeight || viewportHeight;
    const viewTop = element.scrollTop;
    const viewBottom = viewTop + viewport;
    if (top >= viewTop && top + height <= viewBottom) return;
    const next = Math.max(0, top - Math.max(0, (viewport - height) / 2));
    element.scrollTop = next;
    programmaticScrollTop.current = element.scrollTop;
    setScrollTop(element.scrollTop);
  }, [activeIndex, offsets, items, getKey, estimateSize, viewportHeight]);

  const handleScroll = useCallback(
    (event: React.UIEvent<HTMLDivElement>) => {
      const element = event.currentTarget;
      if (element.scrollTop !== programmaticScrollTop.current) {
        userScrolledSinceActive.current = true;
      }
      setScrollTop(element.scrollTop);
      if (hasMore && onEndReached && element.scrollTop + element.clientHeight >= element.scrollHeight - 240) {
        onEndReached();
      }
    },
    [hasMore, onEndReached],
  );

  // Fill the viewport when the first page is shorter than it; one request per
  // item count so a stalled page cannot loop forever.
  useEffect(() => {
    if (!hasMore || !onEndReached || total > viewportHeight) return;
    if (autoRequestedFor.current === items.length) return;
    autoRequestedFor.current = items.length;
    onEndReached();
  }, [hasMore, onEndReached, total, viewportHeight, items.length]);

  return (
    <div ref={containerRef} onScroll={handleScroll} className={cn("overflow-y-auto", className)}>
      <div style={{ height: total, position: "relative" }}>
        {renderIndices.map((index) => {
          const item = items[index];
          const key = getKey(item, index);
          return (
            <div key={key} style={{ position: "absolute", top: offsets[index], left: 0, right: 0 }}>
              <MeasuredItem itemKey={key} onMeasure={measure}>
                {renderItem(item, index)}
              </MeasuredItem>
            </div>
          );
        })}
      </div>
      {footer}
    </div>
  );
}
