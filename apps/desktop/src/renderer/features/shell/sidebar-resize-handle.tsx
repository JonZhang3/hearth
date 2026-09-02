import { useEffect, useRef, type KeyboardEvent, type PointerEvent } from 'react';
import { useTranslation } from 'react-i18next';

import {
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  clampSidebarWidth,
  resizeSidebarFromKey,
} from './shell-state';

interface SidebarResizeHandleProps {
  maxWidth?: number;
  width: number;
  onWidthCommit: (width: number) => void;
}

interface TransitionTargetState {
  element: HTMLElement;
  transitionDuration: string;
}

interface PointerResizeState {
  appliedWidth: number;
  handle: HTMLDivElement;
  pendingWidth: number;
  pointerId: number;
  rafId: number | null;
  startX: number;
  startWidth: number;
  transitionTargets: TransitionTargetState[];
  wrapper: HTMLElement;
}

/** Provides pointer and keyboard resizing for the persistent workspace sidebar. */
export function SidebarResizeHandle({
  maxWidth = MAX_SIDEBAR_WIDTH,
  width,
  onWidthCommit,
}: SidebarResizeHandleProps) {
  const { t } = useTranslation();
  const pointerResize = useRef<PointerResizeState | null>(null);

  /** Restores temporary drag styles when the handle unmounts during an active gesture. */
  useEffect(() => {
    return () => {
      const resizeState = pointerResize.current;
      if (!resizeState) return;

      if (resizeState.rafId !== null) {
        window.cancelAnimationFrame(resizeState.rafId);
      }
      for (const target of resizeState.transitionTargets) {
        if (target.transitionDuration) {
          target.element.style.transitionDuration = target.transitionDuration;
        } else {
          target.element.style.removeProperty('transition-duration');
        }
      }
      pointerResize.current = null;
      if (resizeState.handle.hasPointerCapture(resizeState.pointerId)) {
        resizeState.handle.releasePointerCapture(resizeState.pointerId);
      }
      delete document.body.dataset.sidebarResizing;
    };
  }, []);

  /** Starts a captured pointer gesture so resizing continues outside the handle. */
  function handlePointerDown(event: PointerEvent<HTMLDivElement>): void {
    if (event.button !== 0) return;

    const wrapper = event.currentTarget.closest<HTMLElement>(
      '[data-slot="sidebar-wrapper"]',
    );
    const sidebarContainer = wrapper?.querySelector<HTMLElement>(
      '[data-slot="sidebar-container"]',
    );
    const sidebarGap = wrapper?.querySelector<HTMLElement>('[data-slot="sidebar-gap"]');
    if (!wrapper || !sidebarContainer || !sidebarGap) return;

    const startWidth = clampSidebarWidth(
      sidebarGap.getBoundingClientRect().width,
      maxWidth,
    );
    const transitionElements = [sidebarGap, sidebarContainer, event.currentTarget];
    const transitionTargets = transitionElements.map((element) => ({
      element,
      transitionDuration: element.style.transitionDuration,
    }));
    for (const target of transitionTargets) {
      target.element.style.transitionDuration = '0ms';
    }

    wrapper.style.setProperty('--sidebar-width', `${startWidth}px`);
    pointerResize.current = {
      appliedWidth: startWidth,
      handle: event.currentTarget,
      pendingWidth: startWidth,
      pointerId: event.pointerId,
      rafId: null,
      startX: event.clientX,
      startWidth,
      transitionTargets,
      wrapper,
    };
    event.currentTarget.setPointerCapture(event.pointerId);
    document.body.dataset.sidebarResizing = 'left';
    event.preventDefault();
  }

  /** Coalesces pointer movement into one direct CSS variable update per animation frame. */
  function handlePointerMove(event: PointerEvent<HTMLDivElement>): void {
    const resizeState = pointerResize.current;
    if (!resizeState || resizeState.pointerId !== event.pointerId) return;

    resizeState.pendingWidth = clampSidebarWidth(
      resizeState.startWidth + event.clientX - resizeState.startX,
      maxWidth,
    );
    if (resizeState.rafId !== null) return;

    resizeState.rafId = window.requestAnimationFrame(() => {
      const activeResizeState = pointerResize.current;
      if (activeResizeState !== resizeState) return;

      activeResizeState.rafId = null;
      activeResizeState.appliedWidth = activeResizeState.pendingWidth;
      activeResizeState.wrapper.style.setProperty(
        '--sidebar-width',
        `${activeResizeState.appliedWidth}px`,
      );
      activeResizeState.handle.setAttribute(
        'aria-valuenow',
        String(activeResizeState.appliedWidth),
      );
    });
  }

  /** Commits the displayed width and restores the normal collapse transition. */
  function finishPointerResize(event: PointerEvent<HTMLDivElement>): void {
    const resizeState = pointerResize.current;
    if (!resizeState || resizeState.pointerId !== event.pointerId) return;

    const finalWidth =
      event.type === 'pointerup'
        ? clampSidebarWidth(
            resizeState.startWidth + event.clientX - resizeState.startX,
            maxWidth,
          )
        : resizeState.pendingWidth;

    if (resizeState.rafId !== null) {
      window.cancelAnimationFrame(resizeState.rafId);
    }
    resizeState.wrapper.style.setProperty('--sidebar-width', `${finalWidth}px`);
    resizeState.handle.setAttribute('aria-valuenow', String(finalWidth));

    // Commit the non-animated width before restoring the normal transition duration.
    resizeState.transitionTargets[0]?.element.getBoundingClientRect();
    for (const target of resizeState.transitionTargets) {
      if (target.transitionDuration) {
        target.element.style.transitionDuration = target.transitionDuration;
      } else {
        target.element.style.removeProperty('transition-duration');
      }
    }

    pointerResize.current = null;
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId);
    }
    delete document.body.dataset.sidebarResizing;
    onWidthCommit(finalWidth);
  }

  /** Supports precise accessible resizing without requiring a pointing device. */
  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>): void {
    const nextWidth = resizeSidebarFromKey(width, event.key, maxWidth);
    if (nextWidth === width) return;

    event.preventDefault();
    onWidthCommit(nextWidth);
  }

  return (
    <div
      className="sidebar-resize-handle fixed inset-y-0 z-20 w-2 -translate-x-1 transition-[left] duration-200 ease-linear outline-none"
      data-resize-side="left"
      style={{ left: 'var(--sidebar-width)' }}
      role="separator"
      aria-label={t('navigation.resizeSidebar')}
      aria-orientation="vertical"
      aria-valuemin={MIN_SIDEBAR_WIDTH}
      aria-valuemax={maxWidth}
      aria-valuenow={width}
      tabIndex={0}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={finishPointerResize}
      onPointerCancel={finishPointerResize}
      onLostPointerCapture={finishPointerResize}
      onKeyDown={handleKeyDown}
    />
  );
}
