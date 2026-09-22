import { defaultRangeExtractor, useVirtualizer } from '@tanstack/react-virtual';
import {
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react';

interface SidebarVirtualListProps<T> {
  rows: readonly T[];
  scrollRef: RefObject<HTMLDivElement | null>;
  getKey(row: T): string;
  estimateSize(row: T): number;
  renderRow(row: T): ReactNode;
  gap?: number;
  protectedKeys?: readonly string[];
  overscan?: number;
  onRangeChange?(rows: readonly T[]): void;
}

/** Virtualizes measured rows against the Sidebar's single native scroll container. */
export function SidebarVirtualList<T>({
  rows,
  scrollRef,
  getKey,
  estimateSize,
  renderRow,
  gap = 0,
  protectedKeys = [],
  overscan = 10,
  onRangeChange,
}: SidebarVirtualListProps<T>) {
  const root = useRef<HTMLDivElement>(null);
  const [margin, setMargin] = useState(0);
  const [focusKey, setFocusKey] = useState<string>();
  const keys = rows.map(getKey);
  const protectedIndices = [...protectedKeys, ...(focusKey ? [focusKey] : [])]
    .map((key) => keys.indexOf(key))
    .filter((index) => index >= 0);
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    // New Workspace lists share the existing viewport offset instead of resetting it.
    initialOffset: () => scrollRef.current?.scrollTop ?? 0,
    // Nested disclosure measurements may notify during a React layout commit.
    useFlushSync: false,
    useAnimationFrameWithResizeObserver: true,
    getItemKey: (index) => keys[index]!,
    estimateSize: (index) => estimateSize(rows[index]!),
    gap,
    scrollMargin: margin,
    overscan,
    rangeExtractor: (range) => {
      const scroll = scrollRef.current;
      const distance = overscan * (rows[0] ? estimateSize(rows[0]) : 28);
      const outside = scroll && margin > scroll.scrollTop + scroll.clientHeight + distance;
      return [
        ...new Set([...(outside ? [] : defaultRangeExtractor(range)), ...protectedIndices]),
      ].sort((a, b) => a - b);
    },
  });
  const updateMargin = useCallback(() => {
    const element = root.current;
    const scroll = scrollRef.current;
    if (element && scroll)
      setMargin(
        element.getBoundingClientRect().top - scroll.getBoundingClientRect().top + scroll.scrollTop,
      );
  }, [scrollRef]);
  useLayoutEffect(updateMargin);
  useLayoutEffect(() => {
    if (focusKey && !root.current?.contains(document.activeElement)) setFocusKey(undefined);
  });
  useLayoutEffect(() => {
    const scroll = scrollRef.current;
    if (!scroll) return;
    const observer = new ResizeObserver(updateMargin);
    observer.observe(scroll);
    scroll.addEventListener('scroll', updateMargin, { passive: true });
    return () => {
      observer.disconnect();
      scroll.removeEventListener('scroll', updateMargin);
    };
  }, [scrollRef, updateMargin]);
  const visible = virtualizer.getVirtualItems();
  const rangeKey = visible.map((item) => item.key).join('|');
  useLayoutEffect(() => {
    onRangeChange?.(visible.map((item) => rows[item.index]!));
  }, [rangeKey, onRangeChange, rows]);

  // Retain a surviving identity through rank changes instead of preserving a stale pixel offset.
  const anchor = useRef<
    { key: string; index: number; offset: number; scrollTop: number } | undefined
  >(undefined);
  useLayoutEffect(() => {
    const scroll = scrollRef.current;
    const previous = anchor.current;
    if (scroll && previous && Math.abs(scroll.scrollTop - previous.scrollTop) <= 1 && rows.length) {
      const survivingIndex = keys.indexOf(previous.key);
      const index =
        survivingIndex >= 0 ? survivingIndex : Math.min(previous.index, rows.length - 1);
      const start = virtualizer.getOffsetForIndex(index, 'start')?.[0];
      if (start !== undefined && Math.abs(start - scroll.scrollTop - previous.offset) > 1)
        scroll.scrollTop = start - previous.offset;
    }
  }, [rows]);
  useLayoutEffect(() => {
    const scroll = scrollRef.current;
    const item = visible.find((candidate) => candidate.end > (scroll?.scrollTop ?? 0));
    anchor.current =
      scroll && item
        ? {
            key: String(item.key),
            index: item.index,
            offset: item.start - scroll.scrollTop,
            scrollTop: scroll.scrollTop,
          }
        : undefined;
  });
  return (
    <div
      ref={root}
      role="list"
      style={{ height: virtualizer.getTotalSize(), position: 'relative' }}
    >
      {visible.map((item) => (
        <div
          key={item.key}
          ref={virtualizer.measureElement}
          data-index={item.index}
          role="listitem"
          onFocusCapture={() => setFocusKey(String(item.key))}
          onBlurCapture={(event) => {
            if (!event.currentTarget.contains(event.relatedTarget)) setFocusKey(undefined);
          }}
          style={{
            position: 'absolute',
            top: 0,
            left: 0,
            width: '100%',
            transform: `translateY(${item.start - margin}px)`,
          }}
        >
          {renderRow(rows[item.index]!)}
        </div>
      ))}
    </div>
  );
}
