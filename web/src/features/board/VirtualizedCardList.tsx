import {
  CSSProperties,
  ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { cn } from "@/components/ui/cn";

export interface VirtualizedCardListProps<T> {
  items: T[];
  itemKey: (item: T) => string;
  renderItem: (item: T, index: number) => ReactNode;
  /** Height used before an item has been measured (and when measurement is unavailable). */
  estimateSize?: number;
  /** Vertical space between items, in pixels. */
  gap?: number;
  /** Extra items rendered above and below the viewport. */
  overscan?: number;
  /** Lists at or below this length render in full. */
  threshold?: number;
  /** Viewport height used when the element cannot be measured (jsdom, SSR). */
  fallbackViewportHeight?: number;
  className?: string;
  label?: string;
}

/** Largest index whose top offset is at or above `scrollTop`. */
function findStartIndex(offsets: number[], scrollTop: number): number {
  let low = 0;
  let high = Math.max(0, offsets.length - 2);
  while (low < high) {
    const mid = (low + high) >> 1;
    if (offsets[mid + 1] <= scrollTop) low = mid + 1;
    else high = mid;
  }
  return low;
}

interface MeasuredItemProps {
  itemKey: string;
  position: number;
  setSize: number;
  style: CSSProperties;
  onHeight: (key: string, height: number) => void;
  children: ReactNode;
}

function MeasuredItem({ itemKey, position, setSize, style, onHeight, children }: MeasuredItemProps) {
  const ref = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const node = ref.current;
    if (!node || typeof ResizeObserver === "undefined") return;
    const measure = () => onHeight(itemKey, node.offsetHeight || node.getBoundingClientRect().height);
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    measure();
    return () => observer.disconnect();
  }, [itemKey, onHeight]);

  return (
    <div
      ref={ref}
      data-virtual-key={itemKey}
      role="listitem"
      aria-posinset={position}
      aria-setsize={setSize}
      style={style}
    >
      {children}
    </div>
  );
}

/**
 * Windowed list for board columns. Only the items intersecting the scroll
 * viewport (plus overscan) are mounted, using measured heights and absolute
 * positioning so variable-height cards keep their exact layout. Focused items
 * stay mounted while scrolled away so keyboard navigation never loses focus.
 */
export function VirtualizedCardList<T>({
  items,
  itemKey,
  renderItem,
  estimateSize = 104,
  gap = 8,
  overscan = 4,
  threshold = 24,
  fallbackViewportHeight = 600,
  className,
  label,
}: VirtualizedCardListProps<T>) {
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const heightsRef = useRef<Map<string, number>>(new Map());
  const [heightsVersion, setHeightsVersion] = useState(0);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(fallbackViewportHeight);
  const [focusedKey, setFocusedKey] = useState<string | null>(null);

  const handleHeight = useCallback((key: string, height: number) => {
    if (!(height > 0)) return;
    if (heightsRef.current.get(key) === height) return;
    heightsRef.current.set(key, height);
    setHeightsVersion((version) => version + 1);
  }, []);

  const offsets = useMemo(() => {
    // heightsVersion is a deliberate dependency: it republishes the mutable
    // measurement cache.
    void heightsVersion;
    const prefix = new Array<number>(items.length + 1);
    prefix[0] = 0;
    for (let index = 0; index < items.length; index += 1) {
      const height = heightsRef.current.get(itemKey(items[index])) ?? estimateSize;
      prefix[index + 1] = prefix[index] + height + gap;
    }
    return prefix;
  }, [items, itemKey, estimateSize, gap, heightsVersion]);

  const indexByKey = useMemo(() => {
    const map = new Map<string, number>();
    items.forEach((item, index) => map.set(itemKey(item), index));
    return map;
  }, [items, itemKey]);

  const totalHeight = offsets[items.length] ?? 0;
  const effectiveScrollTop = Math.min(scrollTop, Math.max(0, totalHeight - viewportHeight));

  useEffect(() => {
    const node = scrollRef.current;
    if (!node) return;
    const update = () => setViewportHeight(node.clientHeight || fallbackViewportHeight);
    update();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(update);
    observer.observe(node);
    return () => observer.disconnect();
  }, [fallbackViewportHeight]);

  const indices = useMemo(() => {
    if (items.length === 0) return [] as number[];
    if (items.length <= threshold) return items.map((_, index) => index);
    const start = findStartIndex(offsets, effectiveScrollTop);
    const bottom = effectiveScrollTop + viewportHeight;
    let end = start;
    while (end < items.length && offsets[end] < bottom) end += 1;
    const first = Math.max(0, start - overscan);
    const last = Math.min(items.length, end + overscan);
    const result: number[] = [];
    for (let index = first; index < last; index += 1) result.push(index);
    // Keep the focused item mounted even when it scrolled out of the window.
    const pinned = focusedKey !== null ? indexByKey.get(focusedKey) : undefined;
    if (pinned !== undefined && (pinned < first || pinned >= last)) {
      result.push(pinned);
      result.sort((a, b) => a - b);
    }
    return result;
  }, [items, threshold, offsets, effectiveScrollTop, viewportHeight, overscan, focusedKey, indexByKey]);

  return (
    <div
      ref={scrollRef}
      role="list"
      aria-label={label}
      onScroll={(event) => setScrollTop(event.currentTarget.scrollTop)}
      onFocus={(event) => {
        const target = (event.target as HTMLElement).closest?.("[data-virtual-key]");
        const key = target?.getAttribute("data-virtual-key") ?? null;
        setFocusedKey((current) => (current === key ? current : key));
      }}
      onBlur={(event) => {
        if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
        setFocusedKey(null);
      }}
      className={cn("h-full overflow-y-auto", className)}
    >
      <div className="relative" style={{ height: totalHeight || undefined }}>
        {indices.map((index) => {
          const item = items[index];
          const key = itemKey(item);
          return (
            <MeasuredItem
              key={key}
              itemKey={key}
              position={index + 1}
              setSize={items.length}
              onHeight={handleHeight}
              style={{ position: "absolute", top: offsets[index], left: 0, right: 0 }}
            >
              {renderItem(item, index)}
            </MeasuredItem>
          );
        })}
      </div>
    </div>
  );
}
