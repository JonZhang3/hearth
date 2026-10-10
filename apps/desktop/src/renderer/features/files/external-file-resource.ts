import type { ExternalFileAccess } from '@hearth/contracts';
import { useCallback, useSyncExternalStore } from 'react';

interface TabAccessState {
  pending?: ExternalFileAccess;
  revision: number;
  listeners: Set<() => void>;
}
// Access identifiers and refresh revisions are window-local and never persisted.
const tabs = new Map<string, TabAccessState>();
function tabAccessState(tabId: string): TabAccessState {
  let state = tabs.get(tabId);
  if (!state) {
    state = { revision: 0, listeners: new Set() };
    tabs.set(tabId, state);
  }
  return state;
}

/** Publishes freshly read content to both mounted editors and tabs that mount later. */
export function adoptExternalFileAccess(tabId: string, access: ExternalFileAccess): void {
  const state = tabAccessState(tabId);
  if (state.pending)
    void window.hearth.files.external.close(state.pending.accessId).catch(() => undefined);
  state.pending = access;
  state.revision++;
  for (const listener of state.listeners) listener();
}

/** Keeps the refresh snapshot stable when an editor consumes its pending access. */
export function useExternalFileAccessRevision(tabId: string): number {
  const subscribe = useCallback(
    (listener: () => void) => {
      const state = tabAccessState(tabId);
      state.listeners.add(listener);
      return () => {
        state.listeners.delete(listener);
        if (!state.listeners.size && !state.pending) tabs.delete(tabId);
      };
    },
    [tabId],
  );
  const snapshot = useCallback(() => tabs.get(tabId)?.revision ?? 0, [tabId]);
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}

export function consumeExternalFileAccess(tabId: string): ExternalFileAccess | undefined {
  const state = tabs.get(tabId);
  const access = state?.pending;
  if (state) {
    state.pending = undefined;
    if (!state.listeners.size) tabs.delete(tabId);
  }
  return access;
}
export function releasePendingExternalFileAccess(tabId: string): void {
  const access = consumeExternalFileAccess(tabId);
  if (access) void window.hearth.files.external.close(access.accessId).catch(() => undefined);
}
