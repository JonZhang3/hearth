import { useEffect, type ReactNode } from 'react';
import { useShallow } from 'zustand/react/shallow';

import { useAppStore } from '../store/app-store';
import { SCROLLBAR_IDLE_DELAY_MS } from './scrollbar-state';

/** Synchronizes native preference changes and transient DOM scrollbar activity. */
export function ScrollbarProvider({ children }: { children: ReactNode }) {
  const { resolvedScrollbarVisibility, scrollbarPreference, syncSystemScrollbarVisibility } = useAppStore(useShallow((state) => ({
    resolvedScrollbarVisibility: state.resolvedScrollbarVisibility,
    scrollbarPreference: state.scrollbarPreference,
    syncSystemScrollbarVisibility: state.syncSystemScrollbarVisibility,
  })));

  useEffect(() => {
    if (scrollbarPreference !== 'system') return undefined;
    let active = true;
    const refresh = async (): Promise<void> => {
      const visibility = await window.hearth.system.getScrollbarVisibility().catch(() => 'transient' as const);
      if (active) syncSystemScrollbarVisibility(visibility);
    };
    const onFocus = (): void => { void refresh(); };
    const removeResumeListener = window.hearth.system.onResume(onFocus);
    window.addEventListener('focus', onFocus);
    return () => {
      active = false;
      removeResumeListener();
      window.removeEventListener('focus', onFocus);
    };
  }, [scrollbarPreference, syncSystemScrollbarVisibility]);

  useEffect(() => {
    if (resolvedScrollbarVisibility !== 'transient') return undefined;
    const activeDeadlines = new Map<HTMLElement, number>();
    let cleanupTimer: number | undefined;
    const flushExpired = (): void => {
      cleanupTimer = undefined;
      const now = window.performance.now();
      let nextDeadline = Number.POSITIVE_INFINITY;
      for (const [target, deadline] of activeDeadlines) {
        if (deadline <= now) {
          delete target.dataset.scrollbarActive;
          activeDeadlines.delete(target);
        } else nextDeadline = Math.min(nextDeadline, deadline);
      }
      if (Number.isFinite(nextDeadline)) {
        cleanupTimer = window.setTimeout(flushExpired, Math.max(0, nextDeadline - now));
      }
    };
    const onScroll = (event: Event): void => {
      const target = event.target instanceof HTMLElement
        ? event.target
        : document.scrollingElement instanceof HTMLElement ? document.scrollingElement : null;
      if (!target || target.closest('.no-scrollbar')) return;
      if (!activeDeadlines.has(target)) target.dataset.scrollbarActive = 'true';
      activeDeadlines.set(target, window.performance.now() + SCROLLBAR_IDLE_DELAY_MS);
      if (cleanupTimer === undefined) cleanupTimer = window.setTimeout(flushExpired, SCROLLBAR_IDLE_DELAY_MS);
    };
    document.addEventListener('scroll', onScroll, true);
    return () => {
      document.removeEventListener('scroll', onScroll, true);
      if (cleanupTimer !== undefined) window.clearTimeout(cleanupTimer);
      for (const target of activeDeadlines.keys()) delete target.dataset.scrollbarActive;
    };
  }, [resolvedScrollbarVisibility]);

  return children;
}
