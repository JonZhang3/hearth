import { useEffect, type ReactNode } from 'react';
import { useShallow } from 'zustand/react/shallow';

import { useAppStore } from '../store/app-store';
import { SYSTEM_DARK_QUERY } from './theme-state';

export type { ResolvedTheme, Theme } from './theme-state';

/** Synchronizes system theme changes while shared theme state remains in Zustand. */
export function ThemeProvider({ children }: { children: ReactNode }) {
  const { theme, resolvedTheme, syncSystemTheme } = useAppStore(
    useShallow((state) => ({
      theme: state.theme,
      resolvedTheme: state.resolvedTheme,
      syncSystemTheme: state.syncSystemTheme,
    })),
  );

  useEffect(() => {
    void window.hearth.system.setApplicationIconTheme(resolvedTheme).catch(() => null);
  }, [resolvedTheme]);

  useEffect(() => {
    if (theme !== 'system') return;
    const media = window.matchMedia(SYSTEM_DARK_QUERY);
    media.addEventListener('change', syncSystemTheme);
    return () => media.removeEventListener('change', syncSystemTheme);
  }, [syncSystemTheme, theme]);

  return children;
}

/** Returns the active theme controller from the shared Renderer store. */
export function useTheme() {
  return useAppStore(
    useShallow((state) => ({
      theme: state.theme,
      resolvedTheme: state.resolvedTheme,
      setTheme: state.setTheme,
    })),
  );
}
