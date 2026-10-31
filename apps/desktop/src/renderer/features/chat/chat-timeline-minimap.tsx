import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import { HoverCard, HoverCardContent, HoverCardTrigger } from '@hearth/ui/components/hover-card';
import { Popover, PopoverAnchor, PopoverContent } from '@hearth/ui/components/popover';
import { cn } from '@hearth/ui/lib/utils';
import {
  cloneElement,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type RefObject,
  type ReactNode,
  type ReactElement,
  type ComponentProps,
} from 'react';
import { useTranslation } from 'react-i18next';

import { chatMinimapKeyboardScrollTop } from './chat-scroll';
import {
  buildMinimapLayout,
  minimapThumbGeometry,
  minimapContentPosition,
  type MinimapLayout,
  type MinimapAnchor,
  type MinimapMeasurement,
} from './chat-minimap-layout';
import type { ChatTimelineRow } from './chat-timeline';

// Scroll feedback uses the latest layout without rerendering on each scroll event.
const trackLayouts = new WeakMap<HTMLElement, MinimapLayout>();

/** Interactive groups use Popover because HoverCard intentionally removes tab stops. */
function MarkerPreview({
  grouped,
  open,
  onOpenChange,
  previewId,
  trigger,
  children,
}: {
  grouped: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  previewId: string;
  trigger: ReactElement<ComponentProps<'button'>>;
  children: ReactNode;
}) {
  const { document } = useHostEnvironment();
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const cancel = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
  };
  useEffect(() => cancel, []);
  const enter = () => {
    cancel();
    timer.current = setTimeout(() => onOpenChange(true), 250);
  };
  const leave = () => {
    cancel();
    if (document.getElementById(previewId)?.contains(document.activeElement)) return;
    timer.current = setTimeout(() => onOpenChange(false), 100);
  };
  const className =
    'app-scrollbar max-h-64 w-[min(20rem,var(--radix-popper-available-width))] overflow-auto text-[length:var(--ui-font-size)]';
  if (grouped)
    return (
      <Popover open={open} onOpenChange={onOpenChange}>
        <PopoverAnchor asChild>
          {cloneElement(trigger, {
            onPointerEnter: (event) => {
              if (event.pointerType !== 'touch') enter();
            },
            onPointerLeave: leave,
          })}
        </PopoverAnchor>
        <PopoverContent
          id={previewId}
          side="right"
          align="center"
          sideOffset={14}
          collisionPadding={8}
          className={className}
          onOpenAutoFocus={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => event.preventDefault()}
          onPointerEnter={cancel}
          onPointerLeave={leave}
          onFocusCapture={cancel}
          onBlurCapture={(event) => {
            if (!event.currentTarget.contains(event.relatedTarget)) leave();
          }}
        >
          {children}
        </PopoverContent>
      </Popover>
    );
  return (
    <HoverCard open={open} onOpenChange={onOpenChange} openDelay={250} closeDelay={100}>
      <HoverCardTrigger asChild>{trigger}</HoverCardTrigger>
      <HoverCardContent
        id={previewId}
        side="right"
        align="center"
        sideOffset={14}
        collisionPadding={8}
        className={className}
      >
        {children}
      </HoverCardContent>
    </HoverCard>
  );
}

interface TimelineMinimapProps {
  rows: readonly ChatTimelineRow[];
  /** Includes virtualizer estimates and measured rows in viewport content coordinates. */
  measurements: readonly MinimapMeasurement[];
  viewportRef: RefObject<HTMLDivElement | null>;
  contentRef: RefObject<HTMLDivElement | null>;
  thumbRef: RefObject<HTMLDivElement | null>;
  trackRef: RefObject<HTMLDivElement | null>;
  viewportId: string;
  bottomInset: number;
  onInteractionStart: () => void;
  onSelectRow: (index: number, behavior?: 'auto' | 'smooth') => void;
  onScrollToOffset: (offset: number) => void;
}

/** Compact conversation structure with scroll feedback projected through virtual row measurements. */
export function TimelineMinimap({
  rows,
  measurements,
  viewportRef,
  contentRef,
  thumbRef,
  trackRef,
  viewportId,
  bottomInset,
  onInteractionStart,
  onSelectRow,
  onScrollToOffset,
}: TimelineMinimapProps) {
  const hostEnvironment = useHostEnvironment();
  const { t } = useTranslation();
  const rootRef = useRef<HTMLDivElement>(null);
  const railScrollRef = useRef<HTMLDivElement>(null);
  const cleanupRef = useRef<(() => void) | null>(null);
  const highlightCleanupRef = useRef<(() => void) | null>(null);
  const suppressClickRef = useRef(false);
  const [dragging, setDragging] = useState(false);
  const [openId, setOpenId] = useState<string>();
  useEffect(
    () =>
      hostEnvironment.onMove({
        before: () => {
          cleanupRef.current?.();
          setDragging(false);
        },
        after: () => {},
      }),
    [hostEnvironment.onMove],
  );
  const [metrics, setMetrics] = useState({
    height: 0,
    scrollHeight: 1,
    scrollable: false,
    hasRoom: false,
  });
  const layout = useMemo(
    () => buildMinimapLayout(rows, measurements, metrics.height),
    [rows, measurements, metrics.scrollHeight, metrics.height],
  );

  const syncMetrics = () => {
    const viewport = viewportRef.current;
    const track = trackRef.current;
    if (!viewport || !track) return;
    const height = rootRef.current?.clientHeight ?? 0;
    const content = contentRef.current;
    const contentLeft = content
      ? content.getBoundingClientRect().left + parseFloat(getComputedStyle(content).paddingLeft)
      : viewport.getBoundingClientRect().left;
    const hasRoom = contentLeft - viewport.getBoundingClientRect().left >= 48;
    const hidden = rootRef.current?.getClientRects().length === 0;
    // A container query can hide the rail during resizing. Keep the last visible layout so
    // restoring it does not briefly project the thumb through a zero-height track.
    const next = {
      height,
      scrollHeight: viewport.scrollHeight,
      scrollable: viewport.scrollHeight > viewport.clientHeight + 1,
      hasRoom,
    };
    setMetrics((old) => {
      const visibleHeight = hidden ? old.height : next.height;
      return old.height === visibleHeight &&
        old.scrollHeight === next.scrollHeight &&
        old.scrollable === next.scrollable &&
        old.hasRoom === next.hasRoom
        ? old
        : { ...next, height: visibleHeight };
    });
    updateTimelineMinimap(viewport, thumbRef.current, track);
  };
  // Measurements may change without a viewport resize (streaming and disclosures).
  // Publish layouts only from committed renders; the long-lived observer reads the latest map.
  useLayoutEffect(() => {
    const track = trackRef.current;
    if (track) trackLayouts.set(track, layout);
    syncMetrics();
  });
  useEffect(() => {
    const observer = new ResizeObserver(syncMetrics);
    for (const element of [rootRef.current, viewportRef.current, contentRef.current])
      if (element) observer.observe(element);
    return () => observer.disconnect();
  }, [viewportRef, contentRef]);
  useEffect(
    () => () => {
      cleanupRef.current?.();
      highlightCleanupRef.current?.();
    },
    [],
  );

  const selectAnchor = (anchor: MinimapAnchor) => {
    highlightCleanupRef.current?.();
    setOpenId(undefined);
    onInteractionStart();
    onSelectRow(anchor.index);
    let frame = 0;
    let animation: Animation | undefined;
    const started = performance.now();
    const cleanup = () => {
      cancelAnimationFrame(frame);
      animation?.cancel();
    };
    highlightCleanupRef.current = cleanup;
    const reveal = () => {
      const viewport = viewportRef.current;
      const target = viewport?.querySelector<HTMLElement>(
        `[data-chat-row="${CSS.escape(anchor.row.id)}"]`,
      );
      const bounds = target?.getBoundingClientRect();
      const view = viewport?.getBoundingClientRect();
      if (
        target &&
        bounds &&
        view &&
        bounds.bottom > view.top &&
        bounds.top < view.bottom - bottomInset
      ) {
        const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
        animation = target.animate(
          reduced
            ? [{ backgroundColor: 'var(--accent)' }, { backgroundColor: 'var(--accent)' }]
            : [{ backgroundColor: 'var(--accent)' }, { backgroundColor: 'transparent' }],
          { duration: 800 },
        );
      } else if (performance.now() - started < 2500) frame = requestAnimationFrame(reveal);
    };
    frame = requestAnimationFrame(reveal);
  };

  const startDrag = (event: ReactPointerEvent<HTMLElement>, pendingAnchor = false) => {
    if (event.button !== 0 || cleanupRef.current) return;
    const track = trackRef.current;
    const thumb = thumbRef.current;
    const viewport = viewportRef.current;
    const capture = rootRef.current;
    const pointerWindow = capture?.ownerDocument.defaultView;
    if (!track || !thumb || !viewport || !capture) return;
    const pointerId = event.pointerId;
    const originX = event.clientX;
    const originY = event.clientY;
    let active = !pendingAnchor;
    let lastAnchorId: string | undefined;
    suppressClickRef.current = false;
    const scroll = (y: number) => {
      const rail = railScrollRef.current;
      if (!rail) return;
      const bounds = rail.getBoundingClientRect();
      if (y < bounds.top + 10) rail.scrollTop -= 10;
      if (y > bounds.bottom - 10) rail.scrollTop += 10;
      const position = y - track.getBoundingClientRect().top;
      const group =
        layout.groups[Math.max(0, Math.min(layout.groups.length - 1, Math.floor(position / 10)))];
      const anchor = group?.anchors[0];
      if (!anchor || anchor.row.id === lastAnchorId) return;
      lastAnchorId = anchor.row.id;
      setOpenId(group.id);
      onSelectRow(anchor.index, 'auto');
    };
    const activate = () => {
      onInteractionStart();
      highlightCleanupRef.current?.();
      setOpenId(undefined);
      setDragging(true);
      capture.dataset.dragging = '';
      capture.setPointerCapture(pointerId);
    };
    const move = (e: PointerEvent) => {
      if (e.pointerId !== pointerId) return;
      if (!active && Math.hypot(e.clientX - originX, e.clientY - originY) >= 4) {
        active = true;
        suppressClickRef.current = true;
        activate();
      }
      if (active) {
        scroll(e.clientY);
        e.preventDefault();
      }
    };
    const cleanup = () => {
      pointerWindow!.removeEventListener('pointermove', move);
      pointerWindow!.removeEventListener('pointerup', finish);
      pointerWindow!.removeEventListener('pointercancel', finish);
      capture.removeEventListener('lostpointercapture', finish);
      cleanupRef.current = null;
      delete capture.dataset.dragging;
      if (capture.hasPointerCapture(pointerId)) capture.releasePointerCapture(pointerId);
    };
    const finish = (e: PointerEvent) => {
      if (e.pointerId !== pointerId) return;
      // Keep an ongoing gesture captured when Chromium drops capture before button release.
      if (e.type === 'lostpointercapture' && e.buttons & 1 && capture.isConnected) {
        capture.setPointerCapture(pointerId);
        return;
      }
      if (e.type === 'pointercancel' || e.type === 'lostpointercapture')
        suppressClickRef.current = true;
      cleanup();
      setDragging(false);
    };
    cleanupRef.current = cleanup;
    pointerWindow!.addEventListener('pointermove', move);
    pointerWindow!.addEventListener('pointerup', finish);
    pointerWindow!.addEventListener('pointercancel', finish);
    capture.addEventListener('lostpointercapture', finish);
    if (active) {
      activate();
      scroll(originY);
      event.preventDefault();
    }
    event.stopPropagation();
  };

  const preview = (anchor: MinimapAnchor) => {
    const replies: string[] = [];
    for (let index = anchor.index + 1; index < rows.length; index++) {
      const row = rows[index]!;
      if (row.type === 'message' && row.value.role === 'user') break;
      const messages = row.type === 'turn-fold' && !row.expanded ? row.hidden : [row];
      for (const message of messages)
        if (
          message.type === 'message' &&
          message.value.role === 'assistant' &&
          message.value.content.trim()
        )
          replies.push(message.value.content.trim());
    }
    return (
      <>
        <span className="block truncate font-medium">
          {anchor.row.value.content.trim() || t('chatTimeline.messageWithoutText')}
        </span>
        {replies.length > 0 ? (
          <span className="mt-1 line-clamp-3 whitespace-pre-wrap break-words text-muted-foreground">
            {replies.join('\n\n').slice(0, 1200)}
          </span>
        ) : null}
      </>
    );
  };

  return (
    <div
      ref={rootRef}
      data-chat-minimap=""
      data-dragging={dragging ? '' : undefined}
      className={cn(
        'pointer-events-none absolute left-0 top-4 z-10 hidden w-9 opacity-60 transition-opacity hover:opacity-100 focus-within:opacity-100 data-[dragging]:opacity-100 @min-[640px]/chat-view:block',
        (!metrics.scrollable || !metrics.hasRoom || layout.groups.length < 4) && 'invisible',
      )}
      style={{ bottom: bottomInset }}
    >
      <div
        ref={railScrollRef}
        data-minimap-scroll=""
        className="chat-minimap-scroll pointer-events-auto absolute inset-x-0 top-1/2 -translate-y-1/2 overflow-y-auto overscroll-contain [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        style={{ height: Math.min(layout.height, metrics.height), maxHeight: 'min(70vh, 40rem)' }}
      >
        <div data-minimap-content="" className="relative" style={{ height: layout.height }}>
          <div
            ref={trackRef}
            role="scrollbar"
            tabIndex={metrics.scrollable ? 0 : -1}
            aria-controls={viewportId}
            aria-label={t('chatTimeline.overview')}
            aria-orientation="vertical"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={0}
            style={{ height: layout.height }}
            className="pointer-events-auto absolute inset-x-0 top-0 cursor-grab rounded-full touch-none focus-ring-inset [[data-dragging]_&]:cursor-grabbing"
            onPointerDown={(event) => startDrag(event)}
            onKeyDown={(event) => {
              const viewport = viewportRef.current;
              if (!viewport) return;
              const top = chatMinimapKeyboardScrollTop(
                event.key,
                viewport.scrollTop,
                viewport.scrollHeight,
                viewport.clientHeight,
              );
              if (top === undefined) return;
              onInteractionStart();
              onScrollToOffset(top);
              event.preventDefault();
            }}
          />
          <div
            className="pointer-events-none absolute left-2.5 top-0 w-1"
            style={{ height: layout.height }}
            aria-hidden="true"
          >
            <div
              ref={thumbRef}
              className="chat-minimap-thumb invisible absolute inset-x-0 top-0 will-change-transform"
            />
          </div>
          {layout.groups.map((group) => (
            <MarkerPreview
              key={group.id}
              open={openId === group.id}
              onOpenChange={(open) =>
                setOpenId((current) =>
                  open ? group.id : current === group.id ? undefined : current,
                )
              }
              grouped={group.anchors.length > 1}
              previewId={`minimap-preview-${viewportId}-${group.id}`}
              trigger={
                <button
                  type="button"
                  data-minimap-position={group.position}
                  data-preview-open={openId === group.id ? '' : undefined}
                  className="group/minimap-marker pointer-events-auto absolute left-0 flex h-2.5 w-9 touch-none items-center justify-center rounded-lg focus-ring-inset"
                  style={{
                    top: group.hitStart,
                    height: 10,
                  }}
                  aria-label={
                    group.anchors.length === 1
                      ? t('chatTimeline.loadedQuestion', { number: group.anchors[0]!.number })
                      : t('chatTimeline.questionGroup', { count: group.anchors.length })
                  }
                  onFocus={() => setOpenId(group.id)}
                  onKeyDown={(event) => {
                    if (
                      group.anchors.length > 1 &&
                      (event.key === 'ArrowDown' || (event.key === 'Tab' && !event.shiftKey))
                    ) {
                      const first = document
                        .getElementById(`minimap-preview-${viewportId}-${group.id}`)
                        ?.querySelector<HTMLButtonElement>('button');
                      if (first) {
                        event.preventDefault();
                        first.focus();
                      }
                    }
                  }}
                  onPointerDown={(event) => startDrag(event, true)}
                  onClick={(event) => {
                    if (event.detail !== 0 && suppressClickRef.current) {
                      suppressClickRef.current = false;
                      return;
                    }
                    if (group.anchors.length === 1) selectAnchor(group.anchors[0]!);
                    else setOpenId(group.id);
                  }}
                >
                  <span
                    className="chat-minimap-marker pointer-events-none absolute left-2.5 h-0.5 w-[26px] bg-faint-foreground [[data-in-view]_&]:bg-muted-foreground"
                    style={{ top: Math.max(0, group.position - group.hitStart - 1) }}
                  />
                </button>
              }
            >
              {openId === group.id ? (
                group.anchors.length === 1 ? (
                  preview(group.anchors[0]!)
                ) : (
                  <div className="flex flex-col gap-1">
                    {group.anchors.map((anchor) => (
                      <button
                        key={anchor.row.id}
                        type="button"
                        className="rounded-lg p-2 text-left hover:bg-state-hover focus-visible:bg-state-hover focus-visible:outline-none"
                        onClick={() => selectAnchor(anchor)}
                      >
                        {preview(anchor)}
                      </button>
                    ))}
                  </div>
                )
              ) : null}
            </MarkerPreview>
          ))}
        </div>
      </div>
    </div>
  );
}

/** Updates scroll feedback without scheduling a React render on every scroll. */
export function updateTimelineMinimap(
  viewport: HTMLDivElement,
  thumb: HTMLDivElement | null,
  track: HTMLDivElement | null,
) {
  if (!thumb || !track) return;
  // Hidden tracks have no geometry; preserve feedback until their layout is visible again.
  const trackHeight = track.clientHeight;
  if (trackHeight === 0) return;
  const geometry = minimapThumbGeometry(
    trackHeight,
    viewport.scrollHeight,
    viewport.clientHeight,
    viewport.scrollTop,
    trackLayouts.get(track),
  );
  thumb.style.height = `${geometry.height}px`;
  thumb.style.transform = `translateY(${geometry.top}px)`;
  track.setAttribute('aria-valuenow', String(Math.round(geometry.ratio * 100)));
  const layout = trackLayouts.get(track);
  const start = layout
    ? minimapContentPosition(layout, viewport.scrollTop, viewport.scrollHeight)
    : 0;
  const end = layout
    ? minimapContentPosition(
        layout,
        viewport.scrollTop + viewport.clientHeight,
        viewport.scrollHeight,
      )
    : track.clientHeight;
  let firstVisible: HTMLElement | undefined;
  for (const marker of track.parentElement?.querySelectorAll<HTMLElement>(
    '[data-minimap-position]',
  ) ?? []) {
    const position = Number(marker.dataset.minimapPosition);
    const visible = position + 5 > start && position - 5 < end;
    marker.toggleAttribute('data-in-view', visible);
    if (visible && !firstVisible) firstVisible = marker;
  }
  const rail = track.closest<HTMLElement>('[data-minimap-scroll]');
  if (
    rail &&
    firstVisible &&
    !rail.closest('[data-dragging]') &&
    !rail.matches(':hover, :focus-within')
  ) {
    const top = firstVisible.offsetTop;
    if (top < rail.scrollTop) rail.scrollTop = top;
    else if (top + firstVisible.offsetHeight > rail.scrollTop + rail.clientHeight)
      rail.scrollTop = top + firstVisible.offsetHeight - rail.clientHeight;
  }
}
