import type { MorphingTabsExternalInsertion } from '@hearth/ui/components/motion/morphing-tabs';

export interface WorkspaceTabExternalInsertionTarget {
  key: string;
  insertion: MorphingTabsExternalInsertion;
}

type WorkspaceTabExternalInsertionListener = () => void;

export interface WorkspaceTabExternalInsertionStore {
  clear: (sessionId?: string) => void;
  getSnapshot: (key: string) => MorphingTabsExternalInsertion | null;
  getTargetKey: () => string | null;
  set: (target: WorkspaceTabExternalInsertionTarget | null) => void;
  subscribe: (key: string, listener: WorkspaceTabExternalInsertionListener) => () => void;
}

/** Creates a keyed transient store so only the previous and next target headers update. */
export function createWorkspaceTabExternalInsertionStore(): WorkspaceTabExternalInsertionStore {
  let current: WorkspaceTabExternalInsertionTarget | null = null;
  const listeners = new Map<string, Set<WorkspaceTabExternalInsertionListener>>();

  const notify = (key: string | null): void => {
    if (!key) return;
    for (const listener of listeners.get(key) ?? []) listener();
  };

  const set = (target: WorkspaceTabExternalInsertionTarget | null): void => {
    const unchanged =
      current?.key === target?.key &&
      current?.insertion.sessionId === target?.insertion.sessionId &&
      current?.insertion.id === target?.insertion.id &&
      current?.insertion.index === target?.insertion.index;
    if (unchanged) return;

    const previousKey = current?.key ?? null;
    current = target;
    notify(previousKey);
    if (target?.key !== previousKey) notify(target?.key ?? null);
  };

  return {
    clear: (sessionId) => {
      if (sessionId && current?.insertion.sessionId !== sessionId) return;
      set(null);
    },
    getSnapshot: (key) => (current?.key === key ? current.insertion : null),
    getTargetKey: () => current?.key ?? null,
    set,
    subscribe: (key, listener) => {
      const entries = listeners.get(key) ?? new Set<WorkspaceTabExternalInsertionListener>();
      entries.add(listener);
      listeners.set(key, entries);
      return () => {
        entries.delete(listener);
        if (entries.size === 0) listeners.delete(key);
      };
    },
  };
}
