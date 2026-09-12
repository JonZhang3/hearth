import { useMemo } from 'react';
import type { ThreadId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';

/** Keeps disclosure state outside virtual rows so unmounting never resets the reader's choices. */
export function useChatDisclosureIds(threadId: ThreadId): [Set<string>, (update: (current: Set<string>) => Set<string>) => void] {
  const values = useAppStore((state) => state.chatThreads[threadId]?.expandedItems);
  const ids = useMemo(() => new Set(values ?? []), [values]);
  const update = (updater: (current: Set<string>) => Set<string>) => useAppStore.setState((state) => {
    const thread = state.chatThreads[threadId];
    if (!thread) return state;
    return { chatThreads: { ...state.chatThreads, [threadId]: { ...thread, expandedItems: [...updater(new Set(thread.expandedItems ?? []))] } } };
  });
  return [ids, update];
}
