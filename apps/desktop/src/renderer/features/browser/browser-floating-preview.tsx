import { Cancel01Icon, MaximizeScreenIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { BrowserTab, WorkspaceId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { useLayoutEffect, useRef, type PointerEvent as ReactPointerEvent } from 'react';
import { useTranslation } from 'react-i18next';
import {
  clampFloatingPreviewPosition,
  clampFloatingPreviewSize,
  useBrowserWorkspaceState,
} from './browser-workspace-state';

interface DragState {
  pointerId: number;
  pointerX: number;
  pointerY: number;
  x: number;
  y: number;
}
interface ResizeState extends DragState {
  width: number;
  height: number;
}

/** Provides the Workspace-level anchor and controls for one retained Browser guest. */
export function BrowserFloatingPreview({
  workspaceId,
  tab,
  onRestore,
}: {
  workspaceId: WorkspaceId;
  tab: BrowserTab;
  onRestore: () => void;
}) {
  const rootRef = useRef<HTMLElement>(null);
  const dragRef = useRef<DragState | null>(null);
  const resizeRef = useRef<ResizeState | null>(null);
  const preview = useBrowserWorkspaceState((state) => state.floatingByWorkspace[workspaceId]);
  const { t } = useTranslation();
  const size = preview?.size ?? { width: 384, height: 240 };

  useLayoutEffect(() => {
    const root = rootRef.current;
    const parent = root?.offsetParent;
    if (!root || !(parent instanceof HTMLElement) || preview?.tabId !== tab.id) return;
    const clamp = () => {
      const bounds = { width: parent.clientWidth, height: parent.clientHeight };
      const nextSize = clampFloatingPreviewSize(preview.size, bounds);
      useBrowserWorkspaceState.getState().resizeFloating(workspaceId, tab.id, nextSize);
      if (preview.position)
        useBrowserWorkspaceState
          .getState()
          .moveFloating(
            workspaceId,
            tab.id,
            clampFloatingPreviewPosition(preview.position, nextSize, bounds),
          );
    };
    clamp();
    const observer = new ResizeObserver(clamp);
    observer.observe(parent);
    return () => observer.disconnect();
  }, [preview?.position, preview?.size, preview?.tabId, tab.id, workspaceId]);

  if (!preview || preview.tabId !== tab.id) return null;
  const startDrag = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    const root = rootRef.current;
    const parent = root?.offsetParent;
    if (!root || !(parent instanceof HTMLElement)) return;
    const rootRect = root.getBoundingClientRect();
    const parentRect = parent.getBoundingClientRect();
    dragRef.current = {
      pointerId: event.pointerId,
      pointerX: event.clientX,
      pointerY: event.clientY,
      x: rootRect.left - parentRect.left,
      y: rootRect.top - parentRect.top,
    };
    event.currentTarget.setPointerCapture(event.pointerId);
  };
  const moveDrag = (event: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    const parent = rootRef.current?.offsetParent;
    if (!drag || drag.pointerId !== event.pointerId || !(parent instanceof HTMLElement)) return;
    useBrowserWorkspaceState
      .getState()
      .moveFloating(
        workspaceId,
        tab.id,
        clampFloatingPreviewPosition(
          { x: drag.x + event.clientX - drag.pointerX, y: drag.y + event.clientY - drag.pointerY },
          size,
          { width: parent.clientWidth, height: parent.clientHeight },
        ),
      );
  };
  const endDrag = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (dragRef.current?.pointerId !== event.pointerId) return;
    dragRef.current = null;
    if (event.currentTarget.hasPointerCapture(event.pointerId))
      event.currentTarget.releasePointerCapture(event.pointerId);
  };
  const startResize = (event: ReactPointerEvent<HTMLButtonElement>) => {
    if (event.button !== 0) return;
    const root = rootRef.current;
    const parent = root?.offsetParent;
    if (!root || !(parent instanceof HTMLElement)) return;
    const rect = root.getBoundingClientRect();
    const parentRect = parent.getBoundingClientRect();
    resizeRef.current = {
      pointerId: event.pointerId,
      pointerX: event.clientX,
      pointerY: event.clientY,
      x: rect.left - parentRect.left,
      y: rect.top - parentRect.top,
      width: rect.width,
      height: rect.height,
    };
    event.currentTarget.setPointerCapture(event.pointerId);
    event.stopPropagation();
  };
  const moveResize = (event: ReactPointerEvent<HTMLButtonElement>) => {
    const resize = resizeRef.current;
    const parent = rootRef.current?.offsetParent;
    if (!resize || resize.pointerId !== event.pointerId || !(parent instanceof HTMLElement)) return;
    const bounds = { width: parent.clientWidth, height: parent.clientHeight };
    const nextSize = clampFloatingPreviewSize(
      {
        width: resize.width + event.clientX - resize.pointerX,
        height: resize.height + event.clientY - resize.pointerY,
      },
      bounds,
    );
    useBrowserWorkspaceState.getState().resizeFloating(workspaceId, tab.id, nextSize);
    useBrowserWorkspaceState
      .getState()
      .moveFloating(
        workspaceId,
        tab.id,
        clampFloatingPreviewPosition({ x: resize.x, y: resize.y }, nextSize, bounds),
      );
  };
  const endResize = (event: ReactPointerEvent<HTMLButtonElement>) => {
    if (resizeRef.current?.pointerId !== event.pointerId) return;
    resizeRef.current = null;
    if (event.currentTarget.hasPointerCapture(event.pointerId))
      event.currentTarget.releasePointerCapture(event.pointerId);
  };

  return (
    <section
      ref={rootRef}
      aria-label={t('browser.floatingPreview')}
      className="pointer-events-none absolute overflow-visible rounded-xl bg-muted shadow-2xl"
      style={
        preview.position
          ? {
              left: preview.position.x,
              top: preview.position.y,
              width: size.width,
              height: size.height,
            }
          : { right: 16, top: 16, width: size.width, height: size.height }
      }
    >
      <div
        className="pointer-events-auto absolute inset-x-0 top-0 z-20 flex h-8 cursor-grab items-center gap-1 rounded-t-xl border border-b-0 bg-popover px-2 active:cursor-grabbing"
        onPointerDown={startDrag}
        onPointerMove={moveDrag}
        onPointerUp={endDrag}
        onPointerCancel={endDrag}
      >
        <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{tab.title}</span>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={t('browser.restoreFloatingPreview')}
          onPointerDown={(event) => event.stopPropagation()}
          onClick={onRestore}
        >
          <HugeiconsIcon icon={MaximizeScreenIcon} />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={t('browser.closeFloatingPreview')}
          onPointerDown={(event) => event.stopPropagation()}
          onClick={() => useBrowserWorkspaceState.getState().closeFloating(workspaceId)}
        >
          <HugeiconsIcon icon={Cancel01Icon} />
        </Button>
      </div>
      <div
        data-workspace-browser-floating-anchor={tab.id}
        className="absolute inset-x-0 top-8 bottom-0 rounded-b-xl"
      />
      <div className="pointer-events-none absolute inset-x-0 top-8 bottom-0 z-20 rounded-b-xl ring-1 ring-inset ring-border/80" />
      <button
        type="button"
        aria-label={t('browser.resizeFloatingPreview')}
        className="pointer-events-auto absolute right-0 bottom-0 z-30 size-5 cursor-nwse-resize rounded-br-xl after:absolute after:right-1 after:bottom-1 after:size-2 after:border-r after:border-b after:border-foreground/45"
        onPointerDown={startResize}
        onPointerMove={moveResize}
        onPointerUp={endResize}
        onPointerCancel={endResize}
      />
    </section>
  );
}
