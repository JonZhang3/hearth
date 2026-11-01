'use client';
// beui.dev/components/blocks/morphing-tabs

import { Cancel01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AnimatePresence,
  animate as animateValue,
  motion,
  useMotionValue,
  useReducedMotion,
  useSpring,
  useTransform,
  type MotionValue,
} from 'motion/react';
import {
  createContext,
  useContext,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentPropsWithRef,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { EASE_OUT, SPRING_GLIDE, SPRING_PRESS } from '@hearth/ui/lib/ease';
import { morphingTabsActiveItemWasRemoved } from '@hearth/ui/lib/morphing-tabs-state';
import { TOUCH_GESTURE_CLASS, capturePointer } from '@hearth/ui/lib/touch';
import { cn } from '@hearth/ui/lib/utils';

const ToolbarWidthContext = createContext(Number.POSITIVE_INFINITY);

/** Available end-control width after reserving full-width tabs and the create control. */
export function useMorphingTabsToolbarWidth() {
  return useContext(ToolbarWidthContext);
}

export type MorphingTabsItem = {
  /** Keeps fixed navigation items selectable while excluding them from reordering. */
  reorderable?: boolean;
  id: string;
  label: string;
  title?: string;
  icon?: ReactNode;
  content: ReactNode;
  contentTransition?: 'standard' | 'lightweight';
  disabled?: boolean;
  /** Keeps fixed navigation items out of the closeable document-tab contract. */
  closable?: boolean;
  tabClassName?: string;
  iconClassName?: string;
  labelClassName?: string;
};

export type MorphingTabsClassNames = {
  root?: string;
  rail?: string;
  tab?: string;
  activeTab?: string;
  icon?: string;
  label?: string;
  close?: string;
  content?: string;
};

export type MorphingTabsPanelProps = Omit<ComponentPropsWithRef<'div'>, 'children'> & {
  [attribute: `data-${string}`]: string | number | boolean | undefined;
};

export interface MorphingTabsProps {
  /** Delegates movement outside the source rail; true suspends local reordering. */
  onTabDrag?: (event: MorphingTabDragEvent) => boolean;
  /** Reserves one animated slot for a Tab currently dragged from another rail. */
  externalInsertion?: MorphingTabsExternalInsertion | null;
  /** Reports the viewport rectangle of the reserved external slot. */
  onExternalInsertionRectChange?: (rect: MorphingTabsExternalInsertionRect | null) => void;
  items: MorphingTabsItem[];
  value?: string | null;
  defaultValue?: string | null;
  onValueChange?: (id: string | null) => void;
  /** Called once after a pointer drag or keyboard reorder completes. */
  onOrderChange?: (ids: string[], movedId: string) => void;
  /** Reports an explicit keep-open gesture without assigning product-specific semantics. */
  onTabDoubleClick?: (id: string) => void;
  /** Enables the close affordance on every tab when provided. */
  onClose?: (id: string) => void;
  /** Renders controls or platform spacing before the measured tab rail. */
  startContent?: ReactNode;
  /** Renders a measured control immediately after the final tab. */
  tabEndContent?: ReactNode;
  /** Renders controls after the measured tab rail without reducing tab hit areas. */
  endContent?: ReactNode;
  /** Renders inside the panel when the collection has no tabs. */
  emptyContent?: ReactNode;
  /** Renders stable panel-level content that must survive active item changes. */
  panelOverlay?: ReactNode;
  /** Adds product-owned drag targets or anchors without replacing the animated panel. */
  panelProps?: MorphingTabsPanelProps;
  /** Wraps one rendered Tab with product-owned interactions such as cross-region dragging. */
  renderTab?: (item: MorphingTabsItem, tab: ReactNode) => ReactNode;
  ariaLabel?: string;
  className?: string;
  classNames?: MorphingTabsClassNames;
}

/** Browser-only gesture data shared with an optional external drop coordinator. */
export type MorphingTabDragEvent = {
  phase: 'start' | 'move' | 'end' | 'cancel';
  id: string;
  x: number;
  y: number;
  sourceRect: { left: number; top: number; width: number; height: number };
  offsetX: number;
  offsetY: number;
};

/** Describes a transient insertion slot without adding a synthetic Tab item. */
export type MorphingTabsExternalInsertion = {
  sessionId: string;
  id: string;
  index: number;
};

/** Provides the measured slot bounds used to size the global drag preview. */
export type MorphingTabsExternalInsertionRect = MorphingTabsExternalInsertion & {
  left: number;
  top: number;
  width: number;
  height: number;
};

type DragSession = {
  id: string;
  pointerId: number;
  originX: number;
  originY: number;
  external: boolean;
  lastEvent: MorphingTabDragEvent;
  startLeft: number;
  startIndex: number;
  targetIndex: number;
  moved: boolean;
  finishing: boolean;
  startOrder: string[];
  slotLefts: number[];
};

type SpringTabProps = {
  id: string;
  targetLeft: number;
  dragging: boolean;
  dragLeft: MotionValue<number>;
  surfaceLeft: MotionValue<number>;
  reduce: boolean;
  active: boolean;
  anyDragging: boolean;
  surfaceHost: HTMLDivElement | null;
  surfaceWidth: number;
  tabWidth: number;
  surfaceClassName?: string;
  zIndex: number;
  className: string;
  children: ReactNode;
  registerPosition: (id: string, position: MotionValue<number> | null) => void;
  onPointerDown: (event: ReactPointerEvent<HTMLDivElement>) => void;
  onPointerMove: (event: ReactPointerEvent<HTMLDivElement>) => void;
  onPointerUp: (event: ReactPointerEvent<HTMLDivElement>) => void;
  onPointerCancel: (event: ReactPointerEvent<HTMLDivElement>) => void;
  onLostPointerCapture: (event: ReactPointerEvent<HTMLDivElement>) => void;
};

const DRAG_THRESHOLD = 5;
// The design width of a tab, and the narrowest it may shrink to before the
// label stops reading. See `tabWidth` in MorphingTabs.
const MAX_TAB_WIDTH = 176;
const MIN_TAB_WIDTH = 96;
// Keeps tab-adjacent actions aligned with the horizontal padding used by the
// fixed controls at the opposite end of the header.
const TAB_END_SLOT_WIDTH = 48;
const TAB_HEIGHT = 36;
const TAB_TOP = 0;
const TAB_RADIUS = 10;
const RAIL_HEIGHT = 36;
const SURFACE_INSET = 0;
const LIQUID_JOIN = 12;
const PANEL_RADIUS = 12;

function sameOrder(a: string[], b: string[]) {
  return a.length === b.length && a.every((id, index) => id === b[index]);
}

function safeId(value: string) {
  return value.replace(/[^a-zA-Z0-9_-]/g, '-');
}

function moveItem(order: string[], from: number, to: number) {
  if (from === to) return order.slice();
  const next = order.slice();
  const [item] = next.splice(from, 1);
  if (!item) return order.slice();
  next.splice(to, 0, item);
  return next;
}

function liquidTabPath(tabLeft: number, surfaceWidth: number, tabWidth: number) {
  const panelLeft = SURFACE_INSET;
  const panelRight = surfaceWidth - SURFACE_INSET;
  const left = Math.max(panelLeft, Math.min(panelRight - tabWidth, tabLeft));
  const right = left + tabWidth;
  const top = RAIL_HEIGHT - TAB_HEIGHT;
  const bottom = RAIL_HEIGHT;
  const leftJoin = Math.max(panelLeft, left - LIQUID_JOIN);
  const rightJoin = Math.min(panelRight, right + LIQUID_JOIN);
  const leftDepth = Math.min(LIQUID_JOIN, left - leftJoin);
  const rightDepth = Math.min(LIQUID_JOIN, rightJoin - right);
  const leftControl = leftDepth * 0.55;
  const rightControl = rightDepth * 0.55;
  const leftPanelRadius = Math.min(PANEL_RADIUS, leftJoin - panelLeft);
  const rightPanelRadius = Math.min(PANEL_RADIUS, panelRight - rightJoin);

  return [
    `M${panelLeft} ${bottom + PANEL_RADIUS}`,
    `V${bottom + leftPanelRadius}`,
    `Q${panelLeft} ${bottom} ${panelLeft + leftPanelRadius} ${bottom}`,
    `H${leftJoin}`,
    `C${leftJoin + leftControl} ${bottom} ${left} ${bottom - leftDepth + leftControl} ${left} ${bottom - leftDepth}`,
    `V${top + TAB_RADIUS}`,
    `Q${left} ${top} ${left + TAB_RADIUS} ${top}`,
    `H${right - TAB_RADIUS}`,
    `Q${right} ${top} ${right} ${top + TAB_RADIUS}`,
    `V${bottom - rightDepth}`,
    `C${right} ${bottom - rightDepth + rightControl} ${rightJoin - rightControl} ${bottom} ${rightJoin} ${bottom}`,
    `H${panelRight - rightPanelRadius}`,
    `Q${panelRight} ${bottom} ${panelRight} ${bottom + rightPanelRadius}`,
    `V${bottom + PANEL_RADIUS}`,
    'Z',
  ].join(' ');
}

function SpringTab({
  id,
  targetLeft,
  dragging,
  dragLeft,
  surfaceLeft,
  reduce,
  active,
  anyDragging,
  surfaceHost,
  surfaceWidth,
  tabWidth,
  surfaceClassName,
  zIndex,
  className,
  children,
  registerPosition,
  onPointerDown,
  onPointerMove,
  onPointerUp,
  onPointerCancel,
  onLostPointerCapture,
}: SpringTabProps) {
  const target = useMotionValue(targetLeft);
  const position = useSpring(target, SPRING_GLIDE);
  const settledTransform = useTransform(
    reduce ? target : position,
    (left) => `translate3d(${left}px, 0, 0)`,
  );
  const draggedTransform = useTransform(dragLeft, (left) => `translate3d(${left}px, 0, 0)`);

  useLayoutEffect(() => {
    target.set(targetLeft);
    if (reduce) position.jump(targetLeft);
  }, [position, reduce, target, targetLeft]);

  useLayoutEffect(() => {
    registerPosition(id, position);
    return () => registerPosition(id, null);
  }, [id, position, registerPosition]);

  const liquidDriver = anyDragging ? (dragging ? dragLeft : position) : surfaceLeft;

  return (
    <>
      {active && surfaceHost && surfaceWidth > SURFACE_INSET * 2
        ? createPortal(
            <svg
              aria-hidden="true"
              focusable="false"
              viewBox={`0 0 ${surfaceWidth} ${RAIL_HEIGHT + PANEL_RADIUS}`}
              preserveAspectRatio="none"
              className={cn(
                'pointer-events-none absolute inset-x-0 top-0 h-12 w-full text-background',
                dragging ? 'z-20' : 'z-0',
                surfaceClassName,
              )}
            >
              <LiquidSurfacePath
                key={anyDragging ? (dragging ? 'dragged' : 'displaced') : 'idle'}
                left={liquidDriver}
                surfaceWidth={surfaceWidth}
                tabWidth={tabWidth}
              />
            </svg>,
            surfaceHost,
          )
        : null}
      <motion.div
        style={{
          zIndex,
          transform: dragging ? draggedTransform : settledTransform,
        }}
        className={className}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerCancel}
        onLostPointerCapture={onLostPointerCapture}
      >
        {children}
      </motion.div>
    </>
  );
}

function LiquidSurfacePath({
  left,
  surfaceWidth,
  tabWidth,
}: {
  left: MotionValue<number>;
  surfaceWidth: number;
  tabWidth: number;
}) {
  const path = useTransform(left, (value) => liquidTabPath(value, surfaceWidth, tabWidth));
  return <motion.path d={path} fill="currentColor" />;
}

export function MorphingTabs({
  items,
  value,
  defaultValue,
  onValueChange,
  onOrderChange,
  onTabDoubleClick,
  onTabDrag,
  externalInsertion,
  onExternalInsertionRectChange,
  onClose,
  startContent,
  tabEndContent,
  endContent,
  emptyContent,
  panelOverlay,
  panelProps,
  renderTab,
  ariaLabel = 'Tabs',
  className,
  classNames,
}: MorphingTabsProps) {
  const reduce = Boolean(useReducedMotion());
  const hasTabEndContent = Boolean(tabEndContent);
  const uid = useId();
  const itemIds = useMemo(() => items.map((item) => item.id), [items]);
  const itemMap = useMemo(() => new Map(items.map((item) => [item.id, item])), [items]);
  const [order, setOrder] = useState(itemIds);
  const effectiveOrder = order;
  const previousItemIdsRef = useRef(itemIds);
  const orderRef = useRef(effectiveOrder);
  orderRef.current = effectiveOrder;
  const externalInsertionRectChangeRef = useRef(onExternalInsertionRectChange);
  externalInsertionRectChangeRef.current = onExternalInsertionRectChange;

  const [internalValue, setInternalValue] = useState<string | null>(
    defaultValue ?? itemIds[0] ?? null,
  );
  const controlled = value !== undefined;
  const currentValue = controlled ? (value ?? null) : internalValue;

  const headerRef = useRef<HTMLDivElement>(null);
  const [toolbarWidth, setToolbarWidth] = useState(Number.POSITIVE_INFINITY);
  const surfaceRef = useRef<HTMLDivElement | null>(null);
  const railRef = useRef<HTMLDivElement | null>(null);
  const tabButtonRefs = useRef<Record<string, HTMLButtonElement | null>>({});
  const tabPositionRefs = useRef<Record<string, MotionValue<number> | null>>({});
  const dragRef = useRef<DragSession | null>(null);
  const onTabDragRef = useRef(onTabDrag);
  onTabDragRef.current = onTabDrag;
  const suppressClickRef = useRef(false);
  const dragAnimationRef = useRef<ReturnType<typeof animateValue> | null>(null);
  const surfaceAnimationRef = useRef<ReturnType<typeof animateValue> | null>(null);
  const [surfaceWidth, setSurfaceWidth] = useState(0);
  const [tabGap, setTabGap] = useState(12);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [dragTargetIndex, setDragTargetIndex] = useState(-1);
  const dragLeft = useMotionValue(SURFACE_INSET);
  const surfaceLeft = useMotionValue(SURFACE_INSET);
  const { className: panelClassName, ref: panelRef, ...resolvedPanelProps } = panelProps ?? {};

  // Keep the reserved slot through the render where the real item first arrives.
  // The item replaces the slot only after the controlled order contains its id.
  const activeExternalInsertion = useMemo(
    () =>
      externalInsertion && !effectiveOrder.includes(externalInsertion.id) && !draggingId
        ? {
            ...externalInsertion,
            index: Math.max(0, Math.min(externalInsertion.index, effectiveOrder.length)),
          }
        : null,
    [draggingId, effectiveOrder, externalInsertion],
  );
  const layoutCount = effectiveOrder.length + (activeExternalInsertion ? 1 : 0);

  useEffect(() => {
    // Equivalent parent renders must not reset an uncontrolled local order.
    if (sameOrder(previousItemIdsRef.current, itemIds)) return;
    previousItemIdsRef.current = itemIds;
    setOrder((current) => {
      if (dragRef.current) return current;
      return sameOrder(current, itemIds) ? current : itemIds;
    });
  }, [itemIds]);

  const orderedItems = useMemo(
    () =>
      effectiveOrder.flatMap((id) => {
        const item = itemMap.get(id);
        return item ? [item] : [];
      }),
    [effectiveOrder, itemMap],
  );

  const firstEnabledItem = orderedItems.find((item) => !item.disabled) ?? orderedItems[0] ?? null;
  const activeItem =
    currentValue && itemMap.has(currentValue)
      ? (itemMap.get(currentValue) ?? null)
      : firstEnabledItem;
  const activeId = activeItem?.id ?? null;
  const previousActiveIdRef = useRef<string | null>(activeId);
  const activeItemRemoved = morphingTabsActiveItemWasRemoved(previousActiveIdRef.current, itemIds);

  useLayoutEffect(() => {
    previousActiveIdRef.current = activeId;
  }, [activeId]);

  // The rail cannot scroll: the liquid surface is one continuous shape spanning
  // the panel, so its notch has to stay over the tab that cut it. Slots narrow
  // to fit the panel instead, in that order of sacrifice:
  //   1. the design width, down to a floor where a truncated label still reads;
  //   2. the gap between slots, so the floor survives one panel narrower;
  //   3. the floor itself — a cramped tab is still tappable, a clipped one is
  //      not reachable at all.
  // Every tier fits inside the panel by construction, so no tab is ever cut off
  // and the notch never has to be clamped away from the tab that cut it.
  const { tabWidth, slotGap } = useMemo(() => {
    const count = layoutCount;
    if (!surfaceWidth || count === 0) {
      return { tabWidth: MAX_TAB_WIDTH, slotGap: tabGap };
    }
    const reservedEndWidth = hasTabEndContent ? TAB_END_SLOT_WIDTH + (count > 0 ? tabGap : 0) : 0;
    const inner = surfaceWidth - SURFACE_INSET * 2 - reservedEndWidth;
    const widthAt = (gap: number) => Math.floor((inner - gap * (count - 1)) / count);

    if (widthAt(tabGap) >= MIN_TAB_WIDTH) {
      return {
        tabWidth: Math.min(MAX_TAB_WIDTH, widthAt(tabGap)),
        slotGap: tabGap,
      };
    }
    if (count > 1 && widthAt(0) >= MIN_TAB_WIDTH) {
      const gap = Math.floor((inner - MIN_TAB_WIDTH * count) / (count - 1));
      return { tabWidth: MIN_TAB_WIDTH, slotGap: Math.max(0, gap) };
    }
    return { tabWidth: Math.max(0, widthAt(0)), slotGap: 0 };
  }, [hasTabEndContent, layoutCount, surfaceWidth, tabGap]);

  const slotLefts = useMemo(
    () =>
      Array.from(
        { length: layoutCount },
        (_, index) => SURFACE_INSET + index * (tabWidth + slotGap),
      ),
    [layoutCount, slotGap, tabWidth],
  );
  const tabEndLeft = SURFACE_INSET + layoutCount * tabWidth + layoutCount * slotGap;

  const dragStartIndex = draggingId ? effectiveOrder.indexOf(draggingId) : -1;

  const visualIndexFor = useCallback(
    (index: number) => {
      let visualIndex = index;
      if (dragStartIndex >= 0 && dragTargetIndex >= 0) {
        if (index === dragStartIndex) visualIndex = dragTargetIndex;

        if (
          dragTargetIndex > dragStartIndex &&
          index > dragStartIndex &&
          index <= dragTargetIndex
        ) {
          visualIndex = index - 1;
        }
        if (
          dragTargetIndex < dragStartIndex &&
          index >= dragTargetIndex &&
          index < dragStartIndex
        ) {
          visualIndex = index + 1;
        }
      }

      return activeExternalInsertion && visualIndex >= activeExternalInsertion.index
        ? visualIndex + 1
        : visualIndex;
    },
    [activeExternalInsertion, dragStartIndex, dragTargetIndex],
  );

  useLayoutEffect(() => {
    const surface = surfaceRef.current;
    const slotLeft = activeExternalInsertion ? slotLefts[activeExternalInsertion.index] : undefined;
    if (!surface || !activeExternalInsertion || slotLeft === undefined) {
      externalInsertionRectChangeRef.current?.(null);
      return;
    }

    const surfaceRect = surface.getBoundingClientRect();
    externalInsertionRectChangeRef.current?.({
      ...activeExternalInsertion,
      left: surfaceRect.left + slotLeft,
      top: surfaceRect.top + TAB_TOP,
      width: tabWidth,
      height: TAB_HEIGHT,
    });
  }, [activeExternalInsertion, slotLefts, tabWidth]);

  useEffect(
    () => () => {
      externalInsertionRectChangeRef.current?.(null);
    },
    [],
  );

  useLayoutEffect(() => {
    const surface = surfaceRef.current;
    const rail = railRef.current;
    if (!surface || !rail) return;

    const measure = () => {
      setSurfaceWidth(surface.clientWidth);
      const nextGap = Number.parseFloat(getComputedStyle(rail).columnGap);
      if (Number.isFinite(nextGap)) setTabGap(nextGap);
    };

    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(surface);
    return () => observer.disconnect();
  }, []);

  useLayoutEffect(() => {
    const header = headerRef.current;
    const surface = surfaceRef.current;
    if (!header || !surface) return;
    const start = surface.previousElementSibling;
    const measure = () => {
      const startWidth = start?.getBoundingClientRect().width ?? 0;
      const reserved =
        layoutCount * MAX_TAB_WIDTH +
        Math.max(0, layoutCount - 1) * tabGap +
        SURFACE_INSET * 2 +
        (hasTabEndContent ? TAB_END_SLOT_WIDTH + (layoutCount > 0 ? tabGap : 0) : 0);
      setToolbarWidth(Math.max(0, header.clientWidth - startWidth - reserved));
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(header);
    if (start) observer.observe(start);
    return () => observer.disconnect();
  }, [layoutCount, hasTabEndContent, tabGap, startContent]);

  const setActive = useCallback(
    (id: string | null) => {
      if (id && itemMap.get(id)?.disabled) return;
      if (!controlled) setInternalValue(id);
      onValueChange?.(id);
    },
    [controlled, itemMap, onValueChange],
  );

  useEffect(() => {
    if (currentValue && itemMap.has(currentValue)) return;
    if (firstEnabledItem && firstEnabledItem.id !== currentValue) {
      setActive(firstEnabledItem.id);
    }
  }, [currentValue, firstEnabledItem, itemMap, setActive]);

  const activeOrderIndex = activeId ? order.indexOf(activeId) : -1;
  const activeVisualIndex = activeOrderIndex < 0 ? -1 : visualIndexFor(activeOrderIndex);

  useLayoutEffect(() => {
    if (
      !activeId ||
      activeVisualIndex < 0 ||
      activeId === draggingId ||
      slotLefts[activeVisualIndex] === undefined
    ) {
      return;
    }

    surfaceAnimationRef.current?.stop();

    if (draggingId) return;

    surfaceAnimationRef.current = animateValue(
      surfaceLeft,
      slotLefts[activeVisualIndex],
      reduce ? { duration: 0 } : SPRING_GLIDE,
    );
  }, [activeId, activeVisualIndex, draggingId, reduce, slotLefts, surfaceLeft]);

  const commitOrder = useCallback(
    (next: string[], notify: boolean, movedId: string) => {
      orderRef.current = next;
      setOrder((current) => (sameOrder(current, next) ? current : next));
      if (notify) onOrderChange?.(next, movedId);
    },
    [onOrderChange],
  );

  const registerPosition = useCallback((id: string, position: MotionValue<number> | null) => {
    tabPositionRefs.current[id] = position;
  }, []);

  const startDrag = useCallback(
    (id: string, event: ReactPointerEvent<HTMLDivElement>) => {
      if (
        event.button !== 0 ||
        itemMap.get(id)?.disabled ||
        itemMap.get(id)?.reorderable === false ||
        dragRef.current
      ) {
        return;
      }

      const startIndex = orderRef.current.indexOf(id);
      if (startIndex < 0) return;
      suppressClickRef.current = false;
      const capturedSlots = orderRef.current.map(
        (_, index) => SURFACE_INSET + index * (tabWidth + slotGap),
      );
      const startLeft = capturedSlots[startIndex];
      if (startLeft === undefined) return;

      dragAnimationRef.current?.stop();
      dragAnimationRef.current = null;
      dragLeft.set(startLeft);
      const sourceRect = event.currentTarget.getBoundingClientRect();
      dragRef.current = {
        id,
        pointerId: event.pointerId,
        originX: event.clientX,
        originY: event.clientY,
        external: false,
        lastEvent: {
          phase: 'start',
          id,
          x: event.clientX,
          y: event.clientY,
          sourceRect: {
            left: sourceRect.left,
            top: sourceRect.top,
            width: sourceRect.width,
            height: sourceRect.height,
          },
          offsetX: event.clientX - sourceRect.left,
          offsetY: event.clientY - sourceRect.top,
        },
        startLeft,
        startIndex,
        targetIndex: startIndex,
        moved: false,
        finishing: false,
        startOrder: orderRef.current.slice(),
        slotLefts: capturedSlots,
      };
    },
    [dragLeft, itemMap, slotGap, tabWidth],
  );

  const moveDrag = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>) => {
      const drag = dragRef.current;
      if (!drag || drag.finishing || drag.pointerId !== event.pointerId) return;

      const delta = event.clientX - drag.originX;
      if (!drag.moved && Math.hypot(delta, event.clientY - drag.originY) < DRAG_THRESHOLD) return;
      event.preventDefault();

      if (!drag.moved) {
        drag.moved = true;
        suppressClickRef.current = true;
        onTabDragRef.current?.(drag.lastEvent);
        capturePointer(event.currentTarget, event.pointerId);
        if (drag.id === activeId) {
          surfaceAnimationRef.current?.stop();
          surfaceLeft.set(drag.startLeft);
        }
        setDraggingId(drag.id);
        setDragTargetIndex(drag.startIndex);
      }

      drag.lastEvent = { ...drag.lastEvent, phase: 'move', x: event.clientX, y: event.clientY };
      const external = onTabDragRef.current?.(drag.lastEvent) ?? false;
      if (external) {
        if (!drag.external) {
          setDraggingId(null);
          setDragTargetIndex(-1);
        }
        drag.external = true;
        return;
      }
      if (drag.external) {
        setDraggingId(drag.id);
        setDragTargetIndex(drag.startIndex);
        drag.targetIndex = drag.startIndex;
      }
      drag.external = false;
      // Fixed items form barriers for both pointer and keyboard reordering.
      let minIndex = drag.startIndex;
      let maxIndex = drag.startIndex;
      while (minIndex > 0 && itemMap.get(drag.startOrder[minIndex - 1]!)?.reorderable !== false)
        minIndex--;
      while (
        maxIndex < drag.startOrder.length - 1 &&
        itemMap.get(drag.startOrder[maxIndex + 1]!)?.reorderable !== false
      )
        maxIndex++;
      const minLeft = drag.slotLefts[minIndex];
      const maxLeft = drag.slotLefts[maxIndex];
      if (minLeft === undefined || maxLeft === undefined) return;
      const visualLeft = Math.max(minLeft, Math.min(maxLeft, drag.startLeft + delta));
      let targetIndex = drag.startIndex;

      if (visualLeft >= drag.startLeft) {
        for (let index = drag.startIndex + 1; index <= maxIndex; index += 1) {
          const slotLeft = drag.slotLefts[index];
          if (slotLeft !== undefined && visualLeft + tabWidth / 2 >= slotLeft) {
            targetIndex = index;
          }
        }
      } else {
        for (let index = drag.startIndex - 1; index >= minIndex; index -= 1) {
          const slotLeft = drag.slotLefts[index];
          if (slotLeft !== undefined && visualLeft <= slotLeft + tabWidth / 2) {
            targetIndex = index;
          }
        }
      }

      dragLeft.set(visualLeft);
      if (targetIndex !== drag.targetIndex) {
        drag.targetIndex = targetIndex;
        setDragTargetIndex(targetIndex);
      }
    },
    [activeId, dragLeft, surfaceLeft, tabWidth, itemMap],
  );

  const finishDrag = useCallback(
    (pointerId: number, cancelled = false) => {
      const drag = dragRef.current;
      if (!drag || drag.pointerId !== pointerId || (drag.finishing && !cancelled)) return;

      if (!drag.moved) {
        dragRef.current = null;
        return;
      }

      const external =
        onTabDragRef.current?.({ ...drag.lastEvent, phase: cancelled ? 'cancel' : 'end' }) ??
        drag.external;
      if (cancelled || external) {
        dragRef.current = null;
        dragAnimationRef.current?.stop();
        dragAnimationRef.current = null;
        dragLeft.set(drag.startLeft);
        setDraggingId(null);
        setDragTargetIndex(-1);
        return;
      }

      const targetLeft = drag.slotLefts[drag.targetIndex];
      if (targetLeft === undefined) return;
      drag.finishing = true;
      const controls = animateValue(dragLeft, targetLeft, reduce ? { duration: 0 } : SPRING_GLIDE);
      dragAnimationRef.current = controls;

      controls.then(async () => {
        if (dragAnimationRef.current !== controls) return;
        const next = moveItem(drag.startOrder, drag.startIndex, drag.targetIndex);

        if (!reduce) {
          await new Promise<void>((resolve) => {
            const startedAt = performance.now();
            const check = () => {
              const settled = next.every((id, index) => {
                if (id === drag.id) return true;
                const position = tabPositionRefs.current[id];
                if (!position) return true;
                const slotLeft = drag.slotLefts[index];
                if (slotLeft === undefined) return false;
                return (
                  Math.abs(position.get() - slotLeft) < 0.5 && Math.abs(position.getVelocity()) < 10
                );
              });

              if (settled || performance.now() - startedAt > 500) {
                resolve();
                return;
              }
              requestAnimationFrame(check);
            };
            check();
          });
        }

        if (dragAnimationRef.current !== controls) return;
        if (drag.id === activeId) {
          surfaceLeft.set(targetLeft);
        } else if (activeId) {
          const activePosition = tabPositionRefs.current[activeId];
          if (activePosition) surfaceLeft.set(activePosition.get());
        }
        tabPositionRefs.current[drag.id]?.jump(targetLeft);
        dragAnimationRef.current = null;
        dragRef.current = null;
        commitOrder(next, !sameOrder(drag.startOrder, next), drag.id);
        setDraggingId(null);
        setDragTargetIndex(-1);
      });
    },
    [activeId, commitOrder, dragLeft, reduce, surfaceLeft],
  );

  useEffect(() => {
    const finishFromWindow = (event: PointerEvent) => {
      const drag = dragRef.current;
      if (drag && drag.pointerId === event.pointerId)
        drag.lastEvent = { ...drag.lastEvent, x: event.clientX, y: event.clientY };
      finishDrag(event.pointerId, event.type === 'pointercancel');
    };
    window.addEventListener('pointerup', finishFromWindow, true);
    window.addEventListener('pointercancel', finishFromWindow, true);
    const cancelWithEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && dragRef.current) finishDrag(dragRef.current.pointerId, true);
    };
    window.addEventListener('keydown', cancelWithEscape, true);
    return () => {
      window.removeEventListener('pointerup', finishFromWindow, true);
      window.removeEventListener('pointercancel', finishFromWindow, true);
      window.removeEventListener('keydown', cancelWithEscape, true);
    };
  }, [finishDrag]);

  useEffect(() => {
    const drag = dragRef.current;
    if (drag && !sameOrder(drag.startOrder, itemIds)) {
      finishDrag(drag.pointerId, true);
      setOrder(itemIds);
    }
  }, [itemIds, finishDrag]);

  useEffect(
    () => () => {
      const drag = dragRef.current;
      if (drag?.moved && !drag.finishing)
        onTabDragRef.current?.({ ...drag.lastEvent, phase: 'cancel' });
      dragRef.current = null;
      dragAnimationRef.current?.stop();
    },
    [],
  );

  const moveBy = useCallback(
    (id: string, direction: -1 | 1) => {
      const current = orderRef.current;
      const index = current.indexOf(id);
      const nextIndex = index + direction;
      if (
        index < 0 ||
        nextIndex < 0 ||
        nextIndex >= current.length ||
        itemMap.get(id)?.disabled ||
        itemMap.get(id)?.reorderable === false ||
        itemMap.get(current[nextIndex]!)?.reorderable === false
      ) {
        return;
      }
      commitOrder(moveItem(current, index, nextIndex), true, id);
    },
    [commitOrder, itemMap],
  );

  const handleTabKeyDown = useCallback(
    (id: string, event: React.KeyboardEvent<HTMLButtonElement>) => {
      const index = orderRef.current.indexOf(id);
      if (index < 0) return;

      if (event.altKey && (event.key === 'ArrowLeft' || event.key === 'ArrowRight')) {
        event.preventDefault();
        moveBy(id, event.key === 'ArrowLeft' ? -1 : 1);
        return;
      }
      if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;

      event.preventDefault();
      const direction = event.key === 'ArrowLeft' ? -1 : 1;
      const nextIndex = (index + direction + orderRef.current.length) % orderRef.current.length;
      const nextId = orderRef.current[nextIndex];
      if (!nextId) return;
      setActive(nextId);
      requestAnimationFrame(() => tabButtonRefs.current[nextId]?.focus());
    },
    [moveBy, setActive],
  );

  return (
    <div
      onPointerDownCapture={() => {
        suppressClickRef.current = false;
      }}
      className={cn(
        'relative isolate flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-sunken text-foreground',
        classNames?.root,
        className,
      )}
    >
      <div ref={headerRef} className="relative flex h-9 shrink-0">
        {startContent ? (
          <div className="relative z-40 flex shrink-0 items-center">{startContent}</div>
        ) : null}
        <div ref={surfaceRef} className="relative min-w-0 flex-1 overflow-visible">
          <div
            ref={railRef}
            role="tablist"
            aria-label={ariaLabel}
            aria-orientation="horizontal"
            className={cn('relative z-30 flex h-full gap-1', classNames?.rail)}
          >
            {orderedItems.map((item, index) => {
              const isActive = item.id === activeId;
              const isDragging = item.id === draggingId;
              const visualIndex = visualIndexFor(index);
              const targetLeft = slotLefts[visualIndex] ?? SURFACE_INSET;
              const tabId = `${uid}-tab-${safeId(item.id)}`;
              const renderedTab = (
                <div
                  style={{
                    width: tabWidth,
                    height: TAB_HEIGHT,
                    marginTop: TAB_TOP,
                  }}
                  className="relative flex items-stretch"
                >
                  {!isActive ? (
                    <span
                      aria-hidden
                      className={cn(
                        'absolute inset-0 rounded-lg transition-colors duration-200',
                        isDragging
                          ? 'bg-background shadow-raised'
                          : 'bg-transparent group-hover:bg-state-hover',
                      )}
                    />
                  ) : null}

                  <button
                    ref={(node) => {
                      tabButtonRefs.current[item.id] = node;
                    }}
                    id={tabId}
                    type="button"
                    title={item.title}
                    role="tab"
                    aria-selected={isActive}
                    aria-controls={`${uid}-panel`}
                    aria-disabled={item.disabled || undefined}
                    tabIndex={isActive ? 0 : -1}
                    disabled={item.disabled}
                    onClick={() => {
                      if (suppressClickRef.current) {
                        suppressClickRef.current = false;
                        return;
                      }
                      const drag = dragRef.current;
                      if (drag?.id === item.id && drag.moved) return;
                      setActive(item.id);
                    }}
                    onDoubleClick={() => onTabDoubleClick?.(item.id)}
                    onKeyDown={(event) => handleTabKeyDown(item.id, event)}
                    className={cn(
                      'group relative z-10 flex h-full w-full min-w-0 items-center gap-1.5 overflow-hidden rounded-t-lg px-3 pr-8 text-left outline-none transition-colors',
                      isActive ? 'text-foreground' : 'text-muted-foreground hover:text-foreground',
                      classNames?.tab,
                      item.tabClassName,
                    )}
                  >
                    <span
                      aria-hidden
                      className={cn(
                        'pointer-events-none absolute inset-1 opacity-0 transition-opacity group-focus-visible:opacity-100',
                        'rounded-md ring-(length:--focus-ring-width) ring-ring/70',
                      )}
                    />
                    {item.icon ? (
                      <span
                        aria-hidden
                        className={cn(
                          'grid size-5 shrink-0 place-items-center',
                          classNames?.icon,
                          item.iconClassName,
                        )}
                      >
                        {item.icon}
                      </span>
                    ) : null}
                    <span
                      className={cn(
                        // Leave room for an italic glyph's right overhang before
                        // truncation clips the label at its content boundary.
                        'min-w-0 truncate pr-0.5 text-xs font-normal leading-tight',
                        classNames?.label,
                        item.labelClassName,
                      )}
                    >
                      {item.label}
                    </span>
                  </button>

                  {onClose && item.closable !== false ? (
                    <button
                      type="button"
                      aria-label={`Close ${item.label}`}
                      onPointerDown={(event) => event.stopPropagation()}
                      onClick={(event) => {
                        event.stopPropagation();
                        onClose(item.id);
                      }}
                      className={cn(
                        'absolute right-1.5 top-1/2 z-20 grid size-6 -translate-y-1/2 place-items-center rounded-full text-muted-foreground outline-(length:--focus-ring-width) outline-offset-1 outline-transparent transition-[color,background-color,opacity,outline-color] hover:bg-state-hover hover:text-foreground active:bg-state-active focus-visible:opacity-100 focus-visible:outline-ring/70 [&_svg]:size-3.5',
                        !isActive && 'opacity-0 group-hover:opacity-100',
                        classNames?.close,
                      )}
                    >
                      <HugeiconsIcon aria-hidden icon={Cancel01Icon} />
                    </button>
                  ) : null}
                </div>
              );

              return (
                <SpringTab
                  key={item.id}
                  id={item.id}
                  targetLeft={targetLeft}
                  dragging={isDragging}
                  dragLeft={dragLeft}
                  surfaceLeft={surfaceLeft}
                  reduce={reduce}
                  active={isActive}
                  anyDragging={Boolean(draggingId)}
                  surfaceHost={surfaceRef.current}
                  surfaceWidth={surfaceWidth}
                  tabWidth={tabWidth}
                  surfaceClassName={classNames?.activeTab}
                  zIndex={isDragging ? 30 : isActive ? 20 : 1}
                  className={cn(
                    // The drag is ours end to end, so iPadOS must not answer the
                    // press with its callout or a native drag of the label.
                    'group absolute left-0 top-0 flex touch-pan-y items-stretch',
                    TOUCH_GESTURE_CLASS,
                    item.disabled && 'cursor-not-allowed',
                    !item.disabled &&
                      item.reorderable !== false &&
                      (isDragging ? 'cursor-grabbing' : 'cursor-grab'),
                  )}
                  registerPosition={registerPosition}
                  onPointerDown={(event) => startDrag(item.id, event)}
                  onPointerMove={moveDrag}
                  onPointerUp={(event) => finishDrag(event.pointerId)}
                  onPointerCancel={(event) => finishDrag(event.pointerId, true)}
                  // A touch is implicitly captured by whatever it landed on —
                  // here the label inside the tab — so the moment the drag takes
                  // the capture for the tab itself, that child *loses* it, and
                  // the notification bubbles straight back up to this handler.
                  // Ending the drag on it kills the gesture on the frame it
                  // starts. Only the tab losing its own capture means the
                  // platform took the pointer away. A mouse has no implicit
                  // capture, which is why this only ever bit on a real finger.
                  onLostPointerCapture={(event) => {
                    if (event.target !== event.currentTarget) return;
                    // Normal pointerup releases capture while the reorder is settling.
                    if (dragRef.current?.finishing) return;
                    finishDrag(event.pointerId, true);
                  }}
                >
                  {renderTab ? renderTab(item, renderedTab) : renderedTab}
                </SpringTab>
              );
            })}
            {tabEndContent && layoutCount === 0 ? (
              <div
                data-morphing-tabs-empty-end-control
                style={{ left: tabEndLeft }}
                className="absolute top-0 z-40 flex h-full w-12 items-center justify-center px-2"
              >
                {tabEndContent}
              </div>
            ) : tabEndContent ? (
              <motion.div
                initial={false}
                animate={{ x: tabEndLeft }}
                transition={reduce ? { duration: 0 } : SPRING_GLIDE}
                className="absolute left-0 top-0 z-40 flex h-full w-12 items-center justify-center px-2"
              >
                {tabEndContent}
              </motion.div>
            ) : null}
          </div>
        </div>
        {endContent ? (
          <ToolbarWidthContext.Provider value={toolbarWidth}>
            <div className="relative z-40 flex shrink-0 items-center">{endContent}</div>
          </ToolbarWidthContext.Provider>
        ) : null}
      </div>

      <div
        {...resolvedPanelProps}
        ref={panelRef}
        id={`${uid}-panel`}
        role="tabpanel"
        aria-labelledby={`${uid}-tab-${safeId(activeId ?? 'empty')}`}
        className={cn(
          'relative z-20 flex min-h-0 min-w-0 flex-1 overflow-hidden bg-background text-foreground',
          classNames?.content,
          panelClassName,
        )}
      >
        {panelOverlay}
        <AnimatePresence mode="popLayout" initial={false} custom={activeItemRemoved}>
          {activeItem ? (
            <motion.div
              key={activeItem.id}
              custom={activeItemRemoved}
              initial={
                activeItemRemoved
                  ? { opacity: 1, y: 0 }
                  : reduce || activeItem.contentTransition === 'lightweight'
                    ? { opacity: 0 }
                    : { opacity: 0, y: 8 }
              }
              animate={
                activeItem.contentTransition === 'lightweight'
                  ? { opacity: 1 }
                  : { opacity: 1, y: 0 }
              }
              variants={{
                exit: (removed: boolean) =>
                  removed
                    ? { opacity: 0, transition: { duration: 0 } }
                    : activeItem.contentTransition === 'lightweight'
                      ? {
                          opacity: 0,
                          transition: { duration: 0.08, ease: EASE_OUT },
                        }
                      : reduce
                        ? {
                            opacity: 0,
                            transition: { duration: 0.08, ease: EASE_OUT },
                          }
                        : {
                            opacity: 0,
                            y: -5,
                            transition: { duration: 0.12, ease: EASE_OUT },
                          },
              }}
              exit="exit"
              transition={
                activeItemRemoved
                  ? { duration: 0 }
                  : activeItem.contentTransition === 'lightweight'
                    ? { duration: 0.08, ease: EASE_OUT }
                    : reduce
                      ? { duration: 0.12, ease: EASE_OUT }
                      : SPRING_PRESS
              }
              className="absolute inset-0 flex min-h-0 min-w-0"
            >
              {activeItem.content}
            </motion.div>
          ) : emptyContent ? (
            <motion.div
              key="__empty__"
              initial={reduce ? { opacity: 0 } : { opacity: 0, y: 8 }}
              animate={{ opacity: 1, y: 0 }}
              exit={
                reduce
                  ? { opacity: 0, transition: { duration: 0.08, ease: EASE_OUT } }
                  : { opacity: 0, y: -5, transition: { duration: 0.12, ease: EASE_OUT } }
              }
              transition={reduce ? { duration: 0.12, ease: EASE_OUT } : SPRING_PRESS}
              className="absolute inset-0 flex min-h-0 min-w-0"
            >
              {emptyContent}
            </motion.div>
          ) : null}
        </AnimatePresence>
      </div>
    </div>
  );
}
