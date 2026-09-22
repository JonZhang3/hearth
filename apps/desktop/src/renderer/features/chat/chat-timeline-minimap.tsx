import { HoverCard, HoverCardContent, HoverCardTrigger } from '@hearth/ui/components/hover-card';
import { cn } from '@hearth/ui/lib/utils';
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type RefObject,
} from 'react';
import { useTranslation } from 'react-i18next';

import { chatMinimapKeyboardScrollTop, chatMinimapScrollTop } from './chat-scroll';
import type { ChatTimelineRow } from './chat-timeline';

const TIMELINE_MINIMAP_ROW_LIMIT = 64;

interface TimelineMinimapProps {
  rows: readonly ChatTimelineRow[];
  viewportRef: RefObject<HTMLDivElement | null>;
  thumbRef: RefObject<HTMLDivElement | null>;
  trackRef: RefObject<HTMLDivElement | null>;
  viewportId: string;
  bottomInset: number;
  onInteractionStart: () => void;
  onSelectRow: (index: number) => void;
}

interface DragState {
  pointerId: number;
  capture: HTMLElement;
  trackTop: number;
  trackHeight: number;
  thumbHeight: number;
  grabOffset: number;
}

/** Renders a compact conversation overview with native scrollbar interaction semantics. */
export function TimelineMinimap({
  rows,
  viewportRef,
  thumbRef,
  trackRef,
  viewportId,
  bottomInset,
  onInteractionStart,
  onSelectRow,
}: TimelineMinimapProps) {
  const { t } = useTranslation();
  const rootRef = useRef<HTMLDivElement>(null);
  const dragRef = useRef<DragState | null>(null);
  const dragCleanupRef = useRef<(() => void) | null>(null);
  const [dragging, setDragging] = useState(false);
  const [openMarkerId, setOpenMarkerId] = useState<string>();
  const markerRows = useMemo(() => {
    const start = Math.max(0, rows.length - TIMELINE_MINIMAP_ROW_LIMIT);
    return rows.slice(start).map((row, offset) => ({ row, index: start + offset }));
  }, [rows]);

  useEffect(() => () => dragCleanupRef.current?.(), []);

  const scrollFromPointer = (clientY: number) => {
    const viewport = viewportRef.current;
    const drag = dragRef.current;
    if (!viewport || !drag) return;
    viewport.scrollTo({
      top: chatMinimapScrollTop(
        clientY - drag.trackTop,
        drag.trackHeight,
        drag.thumbHeight,
        drag.grabOffset,
        viewport.scrollHeight,
        viewport.clientHeight,
      ),
      behavior: 'auto',
    });
  };

  const startDrag = (event: ReactPointerEvent<HTMLElement>, grabThumb: boolean) => {
    if (event.button !== 0 || dragRef.current) return;
    const track = trackRef.current;
    const thumb = thumbRef.current;
    if (!track || !thumb || !viewportRef.current) return;
    const trackRect = track.getBoundingClientRect();
    const thumbRect = thumb.getBoundingClientRect();
    const capture = event.currentTarget;
    const pointerId = event.pointerId;
    dragRef.current = {
      pointerId,
      capture,
      trackTop: trackRect.top,
      trackHeight: trackRect.height,
      thumbHeight: thumbRect.height,
      grabOffset: grabThumb ? event.clientY - thumbRect.top : thumbRect.height / 2,
    };
    onInteractionStart();
    setOpenMarkerId(undefined);
    setDragging(true);
    capture.setPointerCapture(pointerId);
    capture.dataset.dragging = '';
    if (rootRef.current) rootRef.current.dataset.dragging = '';

    const move = (pointerEvent: PointerEvent) => {
      if (pointerEvent.pointerId === pointerId) scrollFromPointer(pointerEvent.clientY);
    };
    const cleanup = () => {
      capture.removeEventListener('pointermove', move);
      capture.removeEventListener('pointerup', finish);
      capture.removeEventListener('pointercancel', finish);
      capture.removeEventListener('lostpointercapture', finish);
      delete capture.dataset.dragging;
      if (rootRef.current) delete rootRef.current.dataset.dragging;
      dragRef.current = null;
      dragCleanupRef.current = null;
      if (capture.hasPointerCapture(pointerId)) capture.releasePointerCapture(pointerId);
    };
    const finish = (pointerEvent: PointerEvent) => {
      if (pointerEvent.pointerId !== pointerId) return;
      cleanup();
      setDragging(false);
    };
    dragCleanupRef.current = cleanup;
    capture.addEventListener('pointermove', move);
    capture.addEventListener('pointerup', finish);
    capture.addEventListener('pointercancel', finish);
    capture.addEventListener('lostpointercapture', finish);
    scrollFromPointer(event.clientY);
    event.preventDefault();
    event.stopPropagation();
  };

  return (
    <div
      ref={rootRef}
      className="absolute left-1.5 top-4 z-10 hidden w-3 rounded-full opacity-35 transition-opacity hover:opacity-80 focus-within:opacity-80 data-[dragging]:opacity-80 sm:block"
      style={{ bottom: bottomInset }}
    >
      <div
        ref={trackRef}
        role="scrollbar"
        tabIndex={0}
        aria-controls={viewportId}
        aria-label={t('chatTimeline.overview')}
        aria-orientation="vertical"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={0}
        className="absolute inset-0 z-10 rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring data-[dragging]:cursor-grabbing"
        onPointerDown={(event) => startDrag(event, false)}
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
          viewport.scrollTo({ top, behavior: 'auto' });
          event.preventDefault();
        }}
      />
      <span
        className="pointer-events-none absolute inset-0 z-20 flex flex-col justify-center gap-px overflow-hidden rounded-full bg-muted/60 px-[3px] py-1"
        aria-hidden="true"
      >
        {markerRows.map(({ row }) => (
          <span
            key={row.id}
            className={cn(
              'min-h-px flex-1 rounded-full',
              row.type === 'message' && row.value.role === 'user'
                ? 'bg-primary/70'
                : row.type === 'tool-group'
                  ? 'bg-muted-foreground/55'
                  : row.type === 'activity' && row.value.kind === 'error'
                    ? 'bg-destructive/70'
                    : 'bg-muted-foreground/25',
            )}
          />
        ))}
      </span>
      <span className="pointer-events-none absolute inset-0 z-20 flex flex-col justify-center gap-px overflow-hidden rounded-full px-[3px] py-1">
        {markerRows.map(({ row, index }) =>
          row.type === 'message' && row.value.role === 'user' ? (
            <HoverCard
              key={row.id}
              open={!dragging && openMarkerId === row.id}
              onOpenChange={(open) => setOpenMarkerId(open ? row.id : undefined)}
              openDelay={250}
              closeDelay={100}
            >
              <HoverCardTrigger asChild>
                <button
                  type="button"
                  className="pointer-events-auto min-h-px flex-1 rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  aria-label={t('chatTimeline.jumpToUserMessage')}
                  onPointerDown={(event) => event.stopPropagation()}
                  onClick={() => {
                    onInteractionStart();
                    onSelectRow(index);
                  }}
                />
              </HoverCardTrigger>
              <HoverCardContent
                side="right"
                align="center"
                sideOffset={10}
                collisionPadding={8}
                className="app-scrollbar max-h-64 w-[min(24rem,var(--radix-hover-card-content-available-width))] overflow-auto whitespace-pre-wrap break-words text-sm"
              >
                {row.value.content.trim() || t('chatTimeline.messageWithoutText')}
              </HoverCardContent>
            </HoverCard>
          ) : (
            <span key={row.id} className="min-h-px flex-1" />
          ),
        )}
      </span>
      <div
        ref={thumbRef}
        className="absolute left-0 top-0 z-30 w-full cursor-grab rounded-full border border-foreground/30 will-change-transform active:cursor-grabbing"
        aria-hidden="true"
        onPointerDown={(event) => startDrag(event, true)}
      />
    </div>
  );
}

/** Updates the viewport thumb and accessible scrollbar value without rendering on every scroll. */
export function updateTimelineMinimap(
  viewport: HTMLDivElement,
  thumb: HTMLDivElement | null,
  track: HTMLDivElement | null,
) {
  if (!thumb) return;
  const visibleRatio = Math.max(
    0.08,
    Math.min(1, viewport.clientHeight / Math.max(1, viewport.scrollHeight)),
  );
  const scrollRatio = Math.max(
    0,
    Math.min(1, viewport.scrollTop / Math.max(1, viewport.scrollHeight - viewport.clientHeight)),
  );
  thumb.style.height = `${visibleRatio * 100}%`;
  thumb.style.transform = `translateY(${scrollRatio * ((1 - visibleRatio) / visibleRatio) * 100}%)`;
  track?.setAttribute('aria-valuenow', String(Math.round(scrollRatio * 100)));
}
