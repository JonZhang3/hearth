import { defaultRangeExtractor, useVirtualizer } from '@tanstack/react-virtual';
import {
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react';
import { EASE_STANDARD_CSS, MOTION_MS } from '@hearth/ui/lib/ease';

export type ReservedSlot = 'hold' | 'collapse';

/** How long a `collapse` slot takes to close; owners release the slot after this. */
export const RESERVED_SLOT_COLLAPSE_MS = MOTION_MS.emphasis;
const LAYOUT_SHIFT_MS = MOTION_MS.emphasis;

interface SidebarVirtualListProps<T> {
  rows: readonly T[];
  scrollRef: RefObject<HTMLDivElement | null>;
  getKey(row: T): string;
  /** Contiguous rows sharing a drag boundary, including offscreen descendants. */
  getGroupKey?(row: T): string;
  estimateSize(row: T): number;
  renderRow(row: T): ReactNode;
  /** Explicit navigation to an item that may not be mounted yet. */
  scrollTarget?: { key: string; nonce: number };
  gap?: number;
  protectedKeys?: readonly string[];
  overscan?: number;
  onRangeChange?(rows: readonly T[]): void;
  /** Eases surviving rows into place, for example while a departing row leaves its gap. */
  animateLayout?: boolean;
  /**
   * Keeps an empty slot where a removed key used to be; `collapse` eases it to zero height.
   * Keys still present in `rows` are unaffected.
   */
  reservedSlots?: ReadonlyMap<string, ReservedSlot>;
  /** Lets trailing fallback rows yield to held departure slots without growing the list. */
  canYieldToReservedSlot?(row: T): boolean;
  /**
   * Shown when `rows` is empty and no held slot still occupies the space, so a departing last
   * row hands its space to the empty state instead of stacking on top of it.
   */
  empty?: ReactNode;
}

interface DisplayEntry<T> {
  key: string;
  row?: T;
  size: number;
  slot?: ReservedSlot;
  replacesRow?: boolean;
  /** Rows already visible when departure began must never yield to its slot. */
  originalKeys?: ReadonlySet<string>;
}

const NO_SLOTS: ReadonlyMap<string, ReservedSlot> = new Map();

/** Re-inserts reserved removed keys after their nearest surviving predecessor. */
function withReservedSlots<T>(
  entries: DisplayEntry<T>[],
  previous: readonly DisplayEntry<T>[],
  slots: ReadonlyMap<string, ReservedSlot>,
  canYield?: (row: T) => boolean,
): DisplayEntry<T>[] {
  if (!slots.size) return entries;
  // With no surviving rows the empty state takes over the space, so closing slots are dropped.
  const emptied = entries.length === 0;
  const present = new Set(entries.map((entry) => entry.key));
  const rowBudget = Math.max(
    entries.length,
    previous.filter((entry) => entry.slot !== 'collapse').length,
  );
  const replacementIndex = (originalKeys: ReadonlySet<string>) =>
    entries.findLastIndex(
      (candidate) =>
        candidate.row !== undefined &&
        !slots.has(candidate.key) &&
        !originalKeys.has(candidate.key) &&
        canYield?.(candidate.row),
    );
  previous.forEach((entry, index) => {
    const slot = slots.get(entry.key);
    if (!slot || present.has(entry.key) || (emptied && slot === 'collapse')) return;
    const originalKeys =
      entry.originalKeys ??
      new Set(previous.filter((item) => item.row !== undefined).map((item) => item.key));
    // Once the ghost ends, a fallback can take over directly; surviving rows still animate.
    if (slot === 'collapse' && entry.replacesRow && replacementIndex(originalKeys) >= 0) return;
    let insertAt = 0;
    for (let before = index - 1; before >= 0; before--) {
      const position = entries.findIndex((candidate) => candidate.key === previous[before]!.key);
      if (position >= 0) {
        insertAt = position + 1;
        break;
      }
    }
    const held: DisplayEntry<T> = {
      key: entry.key,
      size: entry.size,
      slot,
      replacesRow: entry.replacesRow,
      originalKeys,
    };
    entries.splice(insertAt, 0, held);
    if (slot === 'hold' && entries.length > rowBudget) {
      const replacement = replacementIndex(originalKeys);
      if (replacement >= 0) {
        const [replaced] = entries.splice(replacement, 1);
        present.delete(replaced!.key);
        held.replacesRow = true;
      }
    }
    present.add(entry.key);
  });
  return entries;
}

/** Virtualizes measured rows against the Sidebar's single native scroll container. */
export function SidebarVirtualList<T>({
  rows,
  scrollRef,
  getKey,
  getGroupKey,
  estimateSize,
  renderRow,
  scrollTarget,
  gap = 0,
  protectedKeys = [],
  overscan = 10,
  onRangeChange,
  animateLayout = false,
  reservedSlots = NO_SLOTS,
  canYieldToReservedSlot,
  empty,
}: SidebarVirtualListProps<T>) {
  const root = useRef<HTMLDivElement>(null);
  const [margin, setMargin] = useState(0);
  const [focusKey, setFocusKey] = useState<string>();
  const previousDisplay = useRef<readonly DisplayEntry<T>[]>([]);
  const display = withReservedSlots(
    rows.map((row) => ({ key: getKey(row), row, size: estimateSize(row) })),
    previousDisplay.current,
    reservedSlots,
    canYieldToReservedSlot,
  );
  previousDisplay.current = display;
  const keys = display.map((entry) => entry.key);
  const protectedIndices = [...protectedKeys, ...(focusKey ? [focusKey] : [])]
    .map((key) => keys.indexOf(key))
    .filter((index) => index >= 0);
  const groups = new Map<string, { first: number; last: number }>();
  display.forEach((entry, index) => {
    const key = entry.row !== undefined ? getGroupKey?.(entry.row) : undefined;
    if (key === undefined) return;
    const group = groups.get(key);
    if (group) group.last = index;
    else groups.set(key, { first: index, last: index });
  });
  const virtualizer = useVirtualizer({
    count: display.length,
    getScrollElement: () => scrollRef.current,
    // New Workspace lists share the existing viewport offset instead of resetting it.
    initialOffset: () => scrollRef.current?.scrollTop ?? 0,
    // Nested disclosure measurements may notify during a React layout commit.
    useFlushSync: false,
    useAnimationFrameWithResizeObserver: true,
    getItemKey: (index) => keys[index]!,
    estimateSize: (index) => display[index]!.size,
    gap,
    scrollMargin: margin,
    overscan,
    rangeExtractor: (range) => {
      const scroll = scrollRef.current;
      const distance = overscan * (display[0]?.size ?? 28);
      const outside = scroll && margin > scroll.scrollTop + scroll.clientHeight + distance;
      const indices = [...(outside ? [] : defaultRangeExtractor(range)), ...protectedIndices];
      // Keep the group header registered as a drop target while any descendant is visible.
      for (const group of groups.values())
        if (indices.some((index) => index >= group.first && index <= group.last))
          indices.push(group.first);
      return [...new Set(indices)].sort((a, b) => a - b);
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
  const renderEntry = (entry: DisplayEntry<T>): ReactNode =>
    entry.row !== undefined ? (
      renderRow(entry.row)
    ) : (
      <div
        aria-hidden
        style={{
          height: entry.slot === 'collapse' ? 0 : entry.size,
          // Reduced motion closes the slot at once instead of sliding the rows below it.
          transition: animateLayout
            ? `height ${RESERVED_SLOT_COLLAPSE_MS}ms ${EASE_STANDARD_CSS}`
            : undefined,
        }}
      />
    );
  const scrolledRequest = useRef<number | undefined>(undefined);
  useLayoutEffect(() => {
    if (!scrollTarget || scrolledRequest.current === scrollTarget.nonce) return;
    const index = keys.indexOf(scrollTarget.key);
    if (index < 0) return;
    const frame = requestAnimationFrame(() => {
      virtualizer.scrollToIndex(index, { align: 'start' });
      scrolledRequest.current = scrollTarget.nonce;
    });
    return () => cancelAnimationFrame(frame);
  }, [scrollTarget?.nonce, margin]);

  const visible = virtualizer.getVirtualItems();
  const rangeKey = visible.map((item) => item.key).join('|');
  useLayoutEffect(() => {
    onRangeChange?.(
      visible.flatMap((item) => {
        const row = display[item.index]?.row;
        return row === undefined ? [] : [row];
      }),
    );
  }, [rangeKey, onRangeChange, rows]);

  // Pin a reading position only inside a clipped list. Fully visible or offscreen lists must not
  // move the shared viewport when new entries arrive above their previous first row.
  const anchor = useRef<
    { key: string; index: number; offset: number; scrollTop: number } | undefined
  >(undefined);
  useLayoutEffect(() => {
    const scroll = scrollRef.current;
    const previous = anchor.current;
    if (
      scroll &&
      previous &&
      scroll.scrollTop > margin + 1 &&
      Math.abs(scroll.scrollTop - previous.scrollTop) <= 1 &&
      display.length
    ) {
      const survivingIndex = keys.indexOf(previous.key);
      const index =
        survivingIndex >= 0 ? survivingIndex : Math.min(previous.index, display.length - 1);
      const start = virtualizer.getOffsetForIndex(index, 'start')?.[0];
      if (start !== undefined && Math.abs(start - scroll.scrollTop - previous.offset) > 1)
        scroll.scrollTop = start - previous.offset;
    }
  }, [rows]);
  useLayoutEffect(() => {
    const scroll = scrollRef.current;
    const item =
      scroll &&
      visible.find(
        (candidate) =>
          candidate.end > scroll.scrollTop &&
          candidate.start < scroll.scrollTop + scroll.clientHeight,
      );
    anchor.current =
      scroll && scroll.scrollTop > margin + 1 && item
        ? {
            key: String(item.key),
            index: item.index,
            offset: item.start - scroll.scrollTop,
            scrollTop: scroll.scrollTop,
          }
        : undefined;
  });
  // A held slot keeps a departing last row's space until the empty state replaces it.
  const showEmpty = display.length === 0;
  return (
    <>
      {showEmpty ? empty : null}
      <div
        ref={root}
        data-sidebar-virtual-list
        role="list"
        style={{ height: virtualizer.getTotalSize(), position: 'relative' }}
      >
        {[...groups].map(([key, group]) => {
          const first = virtualizer.measurementsCache[group.first];
          const last = virtualizer.measurementsCache[group.last];
          return first && last ? (
            <div
              key={key}
              data-sidebar-group={key}
              aria-hidden="true"
              className="pointer-events-none absolute left-0 w-full"
              style={{ top: first.start - margin, height: last.end - first.start }}
            />
          ) : null;
        })}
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
              transition: animateLayout
                ? `transform ${LAYOUT_SHIFT_MS}ms ${EASE_STANDARD_CSS}`
                : undefined,
            }}
          >
            {renderEntry(display[item.index]!)}
          </div>
        ))}
      </div>
    </>
  );
}
