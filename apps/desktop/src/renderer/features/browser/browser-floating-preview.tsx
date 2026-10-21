import { Cancel01Icon, PictureInPictureExitIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { BrowserTab, WorkspaceId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import { useLayoutEffect, useRef, type PointerEvent as ReactPointerEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { WORKSPACE_SURFACE_LAYERS } from '../shell/workspace-tab-surfaces';
import {
  clampFloatingPreviewPosition,
  clampFloatingPreviewSize,
  resizeFloatingPreview,
  type FloatingResizeEdge,
  useBrowserWorkspaceState,
} from './browser-workspace-state';

const RESIZE_HANDLES: Record<FloatingResizeEdge, string> = {
  n: '-top-1 inset-x-2 h-2 cursor-ns-resize',
  s: '-bottom-1 inset-x-2 h-2 cursor-ns-resize',
  e: '-right-1 inset-y-2 w-2 cursor-ew-resize',
  w: '-left-1 inset-y-2 w-2 cursor-ew-resize',
  nw: '-top-1 -left-1 size-3 cursor-nwse-resize',
  ne: '-top-1 -right-1 size-3 cursor-nesw-resize',
  sw: '-bottom-1 -left-1 size-3 cursor-nesw-resize',
  se: '-bottom-1 -right-1 size-3 cursor-nwse-resize',
};

interface PreviewGesture {
  target: HTMLElement;
  pointerId: number;
  pointerX: number;
  pointerY: number;
  rect: { x: number; y: number; width: number; height: number };
  edge?: FloatingResizeEdge;
}

/** Positions application-wide Browser chrome while the retained guest stays mounted separately. */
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
  const gestureRef = useRef<PreviewGesture | null>(null);
  const preview = useBrowserWorkspaceState((state) => state.floatingByWorkspace[workspaceId]);
  const { t } = useTranslation();
  const size = preview?.size ?? { width: 384, height: 240 };
  const visible = preview?.tabId === tab.id;
  const closingId = preview?.closingId;

  useLayoutEffect(() => {
    if (!visible || closingId === undefined) return;
    const finish = () =>
      useBrowserWorkspaceState.getState().finishFloatingClose(workspaceId, closingId);
    const root = rootRef.current;
    if (!root || matchMedia('(prefers-reduced-motion: reduce)').matches) {
      finish();
      return;
    }
    // Await the real animation rather than guessing its CSS duration. Cleanup also releases
    // a closing preview when its Workspace disappears before the animation completes.
    const animations = root.getAnimations();
    void Promise.allSettled(animations.map((animation) => animation.finished)).then(finish);
    return finish;
  }, [closingId, visible, workspaceId]);

  const finishGesture = () => {
    const gesture = gestureRef.current;
    gestureRef.current = null;
    if (gesture?.target.hasPointerCapture(gesture.pointerId))
      gesture.target.releasePointerCapture(gesture.pointerId);
  };

  useLayoutEffect(() => {
    const parent = rootRef.current?.offsetParent;
    if (!(parent instanceof HTMLElement) || !visible) return;
    const clamp = () => {
      const current = useBrowserWorkspaceState.getState().floatingByWorkspace[workspaceId];
      if (current?.tabId !== tab.id) return;
      const bounds = { width: parent.clientWidth, height: parent.clientHeight };
      const nextSize = clampFloatingPreviewSize(current.size, bounds);
      const position = current.position
        ? clampFloatingPreviewPosition(current.position, nextSize, bounds)
        : undefined;
      useBrowserWorkspaceState.getState().resizeFloating(workspaceId, tab.id, nextSize, position);
    };
    clamp();
    const observer = new ResizeObserver(clamp);
    observer.observe(parent);
    return () => {
      observer.disconnect();
      finishGesture();
    };
  }, [visible, tab.id, workspaceId]);

  if (!visible || !preview) return null;

  const startGesture = (event: ReactPointerEvent<HTMLElement>, edge?: FloatingResizeEdge) => {
    if (event.button !== 0 || gestureRef.current || closingId !== undefined) return;
    const root = rootRef.current;
    const parent = root?.offsetParent;
    if (!root || !(parent instanceof HTMLElement)) return;
    const rect = root.getBoundingClientRect();
    const parentRect = parent.getBoundingClientRect();
    gestureRef.current = {
      target: event.currentTarget,
      pointerId: event.pointerId,
      pointerX: event.clientX,
      pointerY: event.clientY,
      rect: {
        x: rect.left - parentRect.left,
        y: rect.top - parentRect.top,
        width: rect.width,
        height: rect.height,
      },
      edge,
    };
    event.currentTarget.setPointerCapture(event.pointerId);
    event.preventDefault();
    event.stopPropagation();
  };
  const moveGesture = (event: ReactPointerEvent<HTMLElement>) => {
    const gesture = gestureRef.current;
    const parent = rootRef.current?.offsetParent;
    if (!gesture || gesture.pointerId !== event.pointerId || !(parent instanceof HTMLElement))
      return;
    const bounds = { width: parent.clientWidth, height: parent.clientHeight };
    const delta = { x: event.clientX - gesture.pointerX, y: event.clientY - gesture.pointerY };
    const store = useBrowserWorkspaceState.getState();
    if (gesture.edge) {
      const rect = resizeFloatingPreview(gesture.rect, gesture.edge, delta, bounds);
      store.resizeFloating(
        workspaceId,
        tab.id,
        { width: rect.width, height: rect.height },
        { x: rect.x, y: rect.y },
      );
    } else {
      store.moveFloating(
        workspaceId,
        tab.id,
        clampFloatingPreviewPosition(
          { x: gesture.rect.x + delta.x, y: gesture.rect.y + delta.y },
          size,
          bounds,
        ),
      );
    }
  };

  return (
    <section
      ref={rootRef}
      data-browser-floating-preview
      data-floating-closing={closingId !== undefined ? '' : undefined}
      aria-label={t('browser.floatingPreview')}
      className="pointer-events-none absolute overflow-visible rounded-xl shadow-overlay"
      style={{
        zIndex: WORKSPACE_SURFACE_LAYERS.floatingChrome,
        ...(preview.position
          ? { left: preview.position.x, top: preview.position.y }
          : { right: 16, top: 16 }),
        width: size.width,
        height: size.height,
      }}
    >
      <div
        data-floating-drag-handle
        className="window-no-drag pointer-events-auto absolute inset-x-0 top-0 z-20 flex h-8 touch-none cursor-grab items-center gap-1 rounded-t-xl border border-b-0 bg-raised px-2 active:cursor-grabbing"
        onPointerDown={(event) => startGesture(event)}
        onPointerMove={moveGesture}
        onPointerUp={finishGesture}
        onPointerCancel={finishGesture}
        onLostPointerCapture={finishGesture}
      >
        <span className="ui-font-compact min-w-0 flex-1 truncate text-muted-foreground">
          {tab.title}
        </span>
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={t('browser.restoreFloatingPreview')}
              onPointerDown={(event) => event.stopPropagation()}
              onClick={onRestore}
            >
              <HugeiconsIcon icon={PictureInPictureExitIcon} />
            </Button>
          </TooltipTrigger>
          <TooltipContent>{t('browser.restoreFloatingPreview')}</TooltipContent>
        </Tooltip>
        <Tooltip>
          <TooltipTrigger asChild>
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
          </TooltipTrigger>
          <TooltipContent>{t('browser.closeFloatingPreview')}</TooltipContent>
        </Tooltip>
      </div>
      <div
        data-workspace-browser-floating-anchor={tab.id}
        className="absolute inset-x-0 top-8 bottom-0 rounded-b-xl"
      />
      <div className="pointer-events-none absolute inset-x-0 top-8 bottom-0 z-20 rounded-b-xl ring-1 ring-inset ring-edge" />
      {(Object.entries(RESIZE_HANDLES) as [FloatingResizeEdge, string][]).map(
        ([edge, className]) => (
          <button
            key={edge}
            type="button"
            aria-label={t('browser.resizeFloatingPreview')}
            data-floating-resize-edge={edge}
            aria-hidden={edge !== 'se'}
            tabIndex={edge === 'se' ? 0 : -1}
            className={cn(
              'window-no-drag pointer-events-auto absolute z-30 touch-none focus-ring-inset',
              className,
            )}
            onPointerDown={(event) => startGesture(event, edge)}
            onPointerMove={moveGesture}
            onPointerUp={finishGesture}
            onPointerCancel={finishGesture}
            onLostPointerCapture={finishGesture}
            onKeyDown={(event) => {
              const x = event.key === 'ArrowLeft' ? -10 : event.key === 'ArrowRight' ? 10 : 0;
              const y = event.key === 'ArrowUp' ? -10 : event.key === 'ArrowDown' ? 10 : 0;
              const parent = rootRef.current?.offsetParent;
              if ((!x && !y) || !(parent instanceof HTMLElement)) return;
              event.preventDefault();
              const root = rootRef.current!.getBoundingClientRect();
              const origin = parent.getBoundingClientRect();
              const rect = resizeFloatingPreview(
                {
                  x: root.left - origin.left,
                  y: root.top - origin.top,
                  width: root.width,
                  height: root.height,
                },
                edge,
                { x, y },
                { width: parent.clientWidth, height: parent.clientHeight },
              );
              useBrowserWorkspaceState
                .getState()
                .resizeFloating(
                  workspaceId,
                  tab.id,
                  { width: rect.width, height: rect.height },
                  { x: rect.x, y: rect.y },
                );
            }}
          />
        ),
      )}
    </section>
  );
}
