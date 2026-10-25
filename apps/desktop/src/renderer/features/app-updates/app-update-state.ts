import { create } from 'zustand';
import type { AppUpdateSnapshot } from '@hearth/contracts';

interface UpdateState {
  snapshot: AppUpdateSnapshot | null;
}
export const useAppUpdates = create<UpdateState>(() => ({ snapshot: null }));

/** A push received during hydration must not be overwritten by an older invoke response. */
export function acceptAppUpdate(snapshot: AppUpdateSnapshot): void {
  useAppUpdates.setState((state) =>
    state.snapshot && state.snapshot.sequence >= snapshot.sequence ? state : { snapshot },
  );
}
export function initializeAppUpdates(): () => void {
  let active = true;
  const unsubscribe = window.hearth.updates.onChanged((value) => {
    if (active) acceptAppUpdate(value);
  });
  void window.hearth.updates
    .getSnapshot()
    .then((value) => {
      if (active) acceptAppUpdate(value);
    })
    .catch(console.error);
  return () => {
    active = false;
    unsubscribe();
  };
}

export function appUpdateAction(snapshot: AppUpdateSnapshot): 'download' | 'install' | null {
  if (snapshot.phase === 'available') return 'download';
  if (snapshot.phase === 'ready') return 'install';
  if (snapshot.phase === 'error' && snapshot.error?.retryAction !== 'check')
    return snapshot.error?.retryAction ?? null;
  return null;
}
export function formatUpdateBytes(value: number): string {
  if (value < 1024) return `${Math.round(value)} B`;
  if (value < 1024 ** 2) return `${(value / 1024).toFixed(1)} KB`;
  return `${(value / 1024 ** 2).toFixed(1)} MB`;
}
