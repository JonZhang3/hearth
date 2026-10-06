import { useEffect, useRef, type KeyboardEvent, type PointerEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { DEFAULT_WORKSPACE_SIDEBAR_WIDTH } from '@hearth/core';

import {
  MIN_WORKSPACE_SIDEBAR_WIDTH,
  clampWorkspaceSidebarWidth,
  resizeWorkspaceSidebarFromKey,
} from './shell-state';
import { WORKSPACE_SURFACE_LAYERS } from './workspace-tab-surfaces';

interface WorkspaceToolsResizeHandleProps {
  maxWidth: number;
  width: number;
  onWidthCommit: (width: number) => void;
}

interface PointerResizeState {
  aside: HTMLElement;
  handle: HTMLDivElement;
  pendingWidth: number;
  pointerId: number;
  rafId: number | null;
  startWidth: number;
  startX: number;
  transitionDuration: string;
}

/** Provides live pointer and keyboard resizing above retained Tab surfaces in the right Sidebar. */
export function WorkspaceToolsResizeHandle({
  maxWidth,
  width,
  onWidthCommit,
}: WorkspaceToolsResizeHandleProps) {
  const { t } = useTranslation();
  const pointerResize = useRef<PointerResizeState | null>(null);

  /** Clears captured pointer state when the Workspace sidebar unmounts mid-gesture. */
  useEffect(() => {
    return () => {
      const resizeState = pointerResize.current;
      if (!resizeState) return;

      if (resizeState.rafId !== null) {
        window.cancelAnimationFrame(resizeState.rafId);
      }
      if (resizeState.transitionDuration) {
        resizeState.aside.style.transitionDuration = resizeState.transitionDuration;
      } else {
        resizeState.aside.style.removeProperty('transition-duration');
      }
      if (resizeState.handle.hasPointerCapture(resizeState.pointerId)) {
        resizeState.handle.releasePointerCapture(resizeState.pointerId);
      }
      pointerResize.current = null;
      delete document.body.dataset.sidebarResizing;
    };
  }, []);

  /** Starts a captured gesture and records the currently rendered sidebar width. */
  function handlePointerDown(event: PointerEvent<HTMLDivElement>): void {
    if (event.button !== 0) return;

    const aside = event.currentTarget.closest<HTMLElement>('[data-workspace-tools-sidebar]');
    if (!aside) return;

    const startWidth = clampWorkspaceSidebarWidth(aside.getBoundingClientRect().width, maxWidth);
    const transitionDuration = aside.style.transitionDuration;
    aside.style.transitionDuration = '0ms';
    pointerResize.current = {
      aside,
      handle: event.currentTarget,
      pendingWidth: startWidth,
      pointerId: event.pointerId,
      rafId: null,
      startWidth,
      startX: event.clientX,
      transitionDuration,
    };
    event.currentTarget.setPointerCapture(event.pointerId);
    document.body.dataset.sidebarResizing = 'right';
    event.preventDefault();
  }

  /** Coalesces pointer movement into one visible width update per animation frame. */
  function handlePointerMove(event: PointerEvent<HTMLDivElement>): void {
    const resizeState = pointerResize.current;
    if (!resizeState || resizeState.pointerId !== event.pointerId) return;

    resizeState.pendingWidth = clampWorkspaceSidebarWidth(
      resizeState.startWidth + resizeState.startX - event.clientX,
      maxWidth,
    );
    if (resizeState.rafId !== null) return;

    resizeState.rafId = window.requestAnimationFrame(() => {
      const activeResizeState = pointerResize.current;
      if (activeResizeState !== resizeState) return;

      activeResizeState.rafId = null;
      activeResizeState.aside.style.width = `${activeResizeState.pendingWidth}px`;
      activeResizeState.handle.setAttribute(
        'aria-valuenow',
        String(activeResizeState.pendingWidth),
      );
    });
  }

  /** Commits the displayed width and releases the global drag affordance. */
  function finishPointerResize(event: PointerEvent<HTMLDivElement>): void {
    const resizeState = pointerResize.current;
    if (!resizeState || resizeState.pointerId !== event.pointerId) return;

    const finalWidth =
      event.type === 'pointerup'
        ? clampWorkspaceSidebarWidth(
            resizeState.startWidth + resizeState.startX - event.clientX,
            maxWidth,
          )
        : resizeState.pendingWidth;

    if (resizeState.rafId !== null) {
      window.cancelAnimationFrame(resizeState.rafId);
    }
    resizeState.aside.style.width = `${finalWidth}px`;
    resizeState.handle.setAttribute('aria-valuenow', String(finalWidth));

    // Commit the direct width before restoring the Toggle transition duration.
    resizeState.aside.getBoundingClientRect();
    if (resizeState.transitionDuration) {
      resizeState.aside.style.transitionDuration = resizeState.transitionDuration;
    } else {
      resizeState.aside.style.removeProperty('transition-duration');
    }

    pointerResize.current = null;
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId);
    }
    delete document.body.dataset.sidebarResizing;
    onWidthCommit(finalWidth);
  }

  /** Supports precise resizing without requiring a pointing device. */
  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>): void {
    const nextWidth = resizeWorkspaceSidebarFromKey(width, event.key, maxWidth);
    if (nextWidth === width) return;

    event.preventDefault();
    onWidthCommit(nextWidth);
  }

  return (
    <div
      className="workspace-tools-resize-handle sidebar-resize-handle absolute inset-y-0 -left-1 w-2 outline-none"
      data-resize-side="right"
      style={{ zIndex: WORKSPACE_SURFACE_LAYERS.resizeHandle }}
      role="separator"
      aria-label={t('workspace.resizeTools')}
      aria-orientation="vertical"
      aria-valuemin={MIN_WORKSPACE_SIDEBAR_WIDTH}
      aria-valuemax={maxWidth}
      aria-valuenow={width}
      tabIndex={0}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={finishPointerResize}
      onPointerCancel={finishPointerResize}
      onLostPointerCapture={finishPointerResize}
      onDoubleClick={() =>
        onWidthCommit(clampWorkspaceSidebarWidth(DEFAULT_WORKSPACE_SIDEBAR_WIDTH, maxWidth))
      }
      onKeyDown={handleKeyDown}
    />
  );
}
