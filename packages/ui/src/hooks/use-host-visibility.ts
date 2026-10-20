import { useCallback, useSyncExternalStore } from 'react';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';

/** Tracks the presenting native window independently of the opener's visibility. */
export function useHostVisibility(): boolean {
  const { document, visible } = useHostEnvironment();
  const subscribe = useCallback(
    (changed: () => void) => {
      document?.addEventListener('visibilitychange', changed);
      return () => document?.removeEventListener('visibilitychange', changed);
    },
    [document],
  );
  return useSyncExternalStore(
    subscribe,
    () => visible ?? !document?.hidden,
    () => true,
  );
}
