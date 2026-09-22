import { useEffect, type ReactNode } from 'react';
import { useShallow } from 'zustand/react/shallow';

import { useAppStore } from '../store/app-store';
import { installNativeScrollbarActivity } from './scrollbar-activity';

/** Synchronizes native preference changes and transient DOM scrollbar activity. */
export function ScrollbarProvider({ children }: { children: ReactNode }) {
  const { resolvedScrollbarVisibility, scrollbarPreference, syncSystemScrollbarVisibility } =
    useAppStore(
      useShallow((state) => ({
        resolvedScrollbarVisibility: state.resolvedScrollbarVisibility,
        scrollbarPreference: state.scrollbarPreference,
        syncSystemScrollbarVisibility: state.syncSystemScrollbarVisibility,
      })),
    );

  useEffect(() => {
    if (scrollbarPreference !== 'system') return undefined;
    let active = true;
    const refresh = async (): Promise<void> => {
      const visibility = await window.hearth.system
        .getScrollbarVisibility()
        .catch(() => 'transient' as const);
      if (active) syncSystemScrollbarVisibility(visibility);
    };
    const onFocus = (): void => {
      void refresh();
    };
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
    return installNativeScrollbarActivity();
  }, [resolvedScrollbarVisibility]);

  return children;
}
