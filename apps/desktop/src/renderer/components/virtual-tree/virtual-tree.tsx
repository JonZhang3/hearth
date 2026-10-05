import {
  forwardRef,
  useCallback,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ForwardedRef,
  type HTMLAttributes,
  type ReactNode,
  type Ref,
} from 'react';

import {
  calculateVirtualTreeAnchoredScrollTop,
  calculateVirtualTreePoolRange,
  calculateVirtualTreePoolSize,
  calculateVirtualTreeScrollTopForIndex,
  type VirtualTreeScrollAlignment,
} from './virtual-tree-model';
import { SCROLLBAR_IDLE_DELAY_MS } from '../../theme/scrollbar-state';

export interface VirtualTreeViewportHandle {
  getScrollTop: () => number;
  setScrollTop: (scrollTop: number) => void;
  scrollToIndex: (index: number, options?: { align?: VirtualTreeScrollAlignment }) => void;
}

/** Defines the static row template and its imperative data binding contract. */
export interface VirtualTreeRowAdapter<Row, Slot> {
  /** Updates one connected physical slot and returns whether it should be visible. */
  bindSlot: (slot: Slot, row: Row, index: number) => boolean;
  /** Resolves fixed descendants once when a physical slot is mounted. */
  connectSlot: (root: HTMLDivElement) => Slot;
  /** Returns the stable logical identity used to preserve the scroll anchor. */
  getRowKey: (row: Row) => string;
  /** Returns the row's complete horizontal extent without reading mounted layout. */
  getRowWidth: (row: Row) => number;
  /** Renders the consumer-owned static content inside every physical slot. */
  renderSlot: () => ReactNode;
}

export type VirtualTreeViewportProps<Row, Slot> = HTMLAttributes<HTMLDivElement> & {
  adapter: VirtualTreeRowAdapter<Row, Slot>;
  children?: ReactNode;
  /** Keeps the shared horizontal extent and scrollbar enabled by default. */
  horizontalScroll?: boolean;
  lookAhead: number;
  overscan: number;
  /** Runs after rebinding the complete pool, exposing the native scroll viewport's geometry. */
  onRowsBound?: (viewport: HTMLDivElement) => void;
  rowHeight: number;
  rows: readonly Row[];
  viewportRef?: Ref<VirtualTreeViewportHandle>;
};

interface PoolSlot<Slot> {
  adapterSlot: Slot;
  root: HTMLDivElement;
}

/** Renders a bounded DOM row cache inside one browser-native scroll viewport. */
function VirtualTreeViewportInner<Row, Slot>(
  props: VirtualTreeViewportProps<Row, Slot>,
  forwardedRef: ForwardedRef<HTMLDivElement>,
) {
  const {
    adapter,
    children,
    className,
    horizontalScroll = true,
    lookAhead,
    overscan,
    onRowsBound,
    rowHeight,
    rows,
    viewportRef: viewportHandleRef,
    ...rootProps
  } = props;
  const rootRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<HTMLDivElement>(null);
  const rowsLayerRef = useRef<HTMLDivElement>(null);
  const slotsRef = useRef<Array<PoolSlot<Slot> | undefined>>([]);
  const activeIndicesRef = useRef<number[]>([]);
  const directionRef = useRef(0);
  const lastTopRef = useRef(0);
  const scrollIdleTimerRef = useRef<number | undefined>(undefined);
  const propsRef = useRef(props);
  const previousRowsRef = useRef(rows);
  const applyScrollPositionRef = useRef<() => void>(() => undefined);
  propsRef.current = props;
  const [poolSize, setPoolSize] = useState(0);

  /** Connects the consumer's fixed descendants once when a physical slot mounts. */
  const registerSlot = useCallback(
    (slotIndex: number, root: HTMLDivElement | null): void => {
      if (!root) {
        slotsRef.current[slotIndex] = undefined;
        return;
      }
      slotsRef.current[slotIndex] = {
        root,
        adapterSlot: adapter.connectSlot(root),
      };
    },
    [adapter.connectSlot],
  );

  const slotElements = useMemo(
    () =>
      Array.from({ length: poolSize }, (_, slotIndex) => (
        <div
          key={slotIndex}
          ref={(root) => registerSlot(slotIndex, root)}
          hidden
          className={
            horizontalScroll
              ? 'absolute left-0 w-max min-w-full select-none outline-hidden'
              : 'absolute left-0 w-full min-w-0 overflow-hidden select-none outline-hidden'
          }
          style={{ height: rowHeight }}
        >
          {adapter.renderSlot()}
        </div>
      )),
    [adapter.renderSlot, horizontalScroll, poolSize, registerSlot, rowHeight],
  );

  /** Reuses only slots whose logical index changed within the next render band. */
  const bindRange = useCallback(
    (range: { end: number; start: number }): void => {
      const currentRows = propsRef.current.rows;
      if (poolSize === 0) return;
      for (let index = range.start; index < range.end; index += 1) {
        const slotIndex = index % poolSize;
        if (activeIndicesRef.current[slotIndex] === index) continue;
        const row = currentRows[index];
        const slot = slotsRef.current[slotIndex];
        if (!row || !slot) continue;
        slot.root.style.transform = `translateY(${index * propsRef.current.rowHeight}px)`;
        slot.root.dataset.index = String(index);
        slot.root.hidden = !propsRef.current.adapter.bindSlot(slot.adapterSlot, row, index);
        activeIndicesRef.current[slotIndex] = index;
      }
      for (let slotIndex = 0; slotIndex < poolSize; slotIndex += 1) {
        const activeIndex = activeIndicesRef.current[slotIndex] ?? -1;
        if (activeIndex >= range.start && activeIndex < range.end) continue;
        const slot = slotsRef.current[slotIndex];
        if (slot) slot.root.hidden = true;
        activeIndicesRef.current[slotIndex] = -1;
      }
    },
    [poolSize],
  );

  /** Projects the native scroll position directly into the fixed physical row pool. */
  const applyScrollPosition = useCallback((): void => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const current = propsRef.current;
    const direction = Math.sign(viewport.scrollTop - lastTopRef.current) || directionRef.current;
    directionRef.current = direction;
    lastTopRef.current = viewport.scrollTop;
    bindRange(
      calculateVirtualTreePoolRange(
        current.rows.length,
        viewport.scrollTop,
        viewport.clientHeight,
        current.rowHeight,
        current.overscan,
        current.lookAhead,
        direction,
        poolSize,
      ),
    );
  }, [bindRange, poolSize]);
  applyScrollPositionRef.current = applyScrollPosition;

  /** Marks scrolling transiently so row presentation work stays outside the hot path. */
  const markScrolling = useCallback((): void => {
    const element = rootRef.current;
    if (!element) return;
    element.dataset.scrolling = 'true';
    if (scrollIdleTimerRef.current !== undefined) window.clearTimeout(scrollIdleTimerRef.current);
    scrollIdleTimerRef.current = window.setTimeout(() => {
      delete element.dataset.scrolling;
      directionRef.current = 0;
      applyScrollPositionRef.current();
      scrollIdleTimerRef.current = undefined;
    }, SCROLLBAR_IDLE_DELAY_MS);
  }, []);

  /** Updates the browser scroll range without subscribing React to scroll position. */
  const updateGeometry = useCallback((): void => {
    const viewport = viewportRef.current;
    const rowsLayer = rowsLayerRef.current;
    if (!viewport || !rowsLayer) return;
    const current = propsRef.current;
    let contentWidth = viewport.clientWidth;
    if (current.horizontalScroll !== false) {
      for (const row of current.rows)
        contentWidth = Math.max(contentWidth, current.adapter.getRowWidth(row));
    }
    rowsLayer.style.height = `${current.rows.length * current.rowHeight}px`;
    rowsLayer.style.width = `${Math.ceil(contentWidth)}px`;
    setPoolSize((currentPoolSize) => {
      const nextPoolSize = calculateVirtualTreePoolSize(
        current.rows.length,
        viewport.clientHeight,
        current.rowHeight,
        current.overscan,
      );
      return currentPoolSize === nextPoolSize ? currentPoolSize : nextPoolSize;
    });
  }, []);

  useImperativeHandle(
    viewportHandleRef,
    () => ({
      getScrollTop: () => viewportRef.current?.scrollTop ?? 0,
      setScrollTop: (scrollTop: number): void => {
        const viewport = viewportRef.current;
        if (!viewport) return;
        viewport.scrollTop = Math.max(0, scrollTop);
        applyScrollPositionRef.current();
      },
      scrollToIndex: (index: number, options?: { align?: VirtualTreeScrollAlignment }): void => {
        const viewport = viewportRef.current;
        if (!viewport) return;
        const current = propsRef.current;
        const nextTop = calculateVirtualTreeScrollTopForIndex(
          index,
          current.rows.length,
          current.rowHeight,
          viewport.clientHeight,
          viewport.scrollTop,
          options?.align,
        );
        if (nextTop === viewport.scrollTop) return;
        viewport.scrollTop = nextTop;
        markScrolling();
        applyScrollPositionRef.current();
      },
    }),
    [markScrolling],
  );

  useLayoutEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return undefined;
    const update = (): void => {
      updateGeometry();
      applyScrollPositionRef.current();
    };
    const observer = new ResizeObserver(update);
    observer.observe(viewport);
    update();
    return () => observer.disconnect();
  }, [updateGeometry]);

  useLayoutEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const previousRows = previousRowsRef.current;
    const previousTopIndex = Math.floor(viewport.scrollTop / props.rowHeight);
    const previousTopRow = previousRows[previousTopIndex];
    const previousTopKey =
      previousTopRow === undefined ? undefined : props.adapter.getRowKey(previousTopRow);
    const rowOffset = viewport.scrollTop - previousTopIndex * props.rowHeight;

    updateGeometry();
    if (previousRows !== props.rows && previousTopKey) {
      const nextTopIndex = props.rows.findIndex(
        (row) => props.adapter.getRowKey(row) === previousTopKey,
      );
      if (nextTopIndex >= 0) {
        viewport.scrollTop = calculateVirtualTreeAnchoredScrollTop(
          nextTopIndex,
          rowOffset,
          props.rows.length,
          props.rowHeight,
          viewport.clientHeight,
        );
      }
    }
    previousRowsRef.current = props.rows;
    activeIndicesRef.current = Array.from({ length: poolSize }, () => -1);
    applyScrollPositionRef.current();
    if (
      poolSize ===
      calculateVirtualTreePoolSize(
        props.rows.length,
        viewport.clientHeight,
        props.rowHeight,
        props.overscan,
      )
    )
      onRowsBound?.(viewport);
  }, [
    onRowsBound,
    poolSize,
    props.adapter.getRowKey,
    props.adapter.getRowWidth,
    props.rowHeight,
    props.rows,
    updateGeometry,
  ]);

  useLayoutEffect(() => {
    activeIndicesRef.current = Array.from({ length: poolSize }, () => -1);
    applyScrollPositionRef.current();
  }, [poolSize, props.adapter.bindSlot]);

  useLayoutEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return undefined;
    const handleScroll = (): void => {
      markScrolling();
      applyScrollPositionRef.current();
    };
    viewport.addEventListener('scroll', handleScroll, { passive: true });
    return () => viewport.removeEventListener('scroll', handleScroll);
  }, [markScrolling]);

  useLayoutEffect(
    () => () => {
      if (scrollIdleTimerRef.current !== undefined) window.clearTimeout(scrollIdleTimerRef.current);
    },
    [],
  );

  return (
    <div
      {...rootProps}
      ref={(element) => {
        rootRef.current = element;
        if (typeof forwardedRef === 'function') forwardedRef(element);
        else if (forwardedRef) forwardedRef.current = element;
      }}
      className={['virtual-tree-viewport', className].filter(Boolean).join(' ')}
      data-slot="virtual-tree-viewport"
    >
      <div
        ref={viewportRef}
        className="app-scrollbar relative h-full w-full overflow-auto [overflow-anchor:none]"
      >
        <div ref={rowsLayerRef} className="relative min-w-full [contain:layout_style]">
          {slotElements}
          {children}
        </div>
      </div>
    </div>
  );
}

export const VirtualTreeViewport = forwardRef(VirtualTreeViewportInner) as <Row, Slot>(
  props: VirtualTreeViewportProps<Row, Slot> & { ref?: Ref<HTMLDivElement> },
) => ReactNode;
