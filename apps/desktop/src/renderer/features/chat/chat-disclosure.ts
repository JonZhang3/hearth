import { useCallback, useMemo } from 'react';
import type { ThreadId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';

/** Keeps disclosure state outside virtual rows so unmounting never resets the reader's choices. */
export function useChatDisclosureIds(
  threadId: ThreadId,
): [Set<string>, (update: (current: Set<string>) => Set<string>) => void] {
  const values = useAppStore((state) => state.chatThreads[threadId]?.expandedItems);
  const ids = useMemo(() => new Set(values ?? []), [values]);
  const update = useCallback(
    (updater: (current: Set<string>) => Set<string>) =>
      useAppStore.setState((state) => {
        const thread = state.chatThreads[threadId];
        if (!thread) return state;
        return {
          chatThreads: {
            ...state.chatThreads,
            [threadId]: {
              ...thread,
              expandedItems: [...updater(new Set(thread.expandedItems ?? []))],
            },
          },
        };
      }),
    [threadId],
  );
  return [ids, update];
}

/** Keeps code wrapping choices outside virtual rows so scrolling cannot reset them. */
export function useChatCodeWrapIds(
  threadId?: ThreadId,
): [ReadonlySet<string>, (id: string, wrapped: boolean) => void] {
  const values = useAppStore((state) =>
    threadId ? state.chatThreads[threadId]?.wrappedCodeBlocks : undefined,
  );
  const ids = useMemo(() => new Set(values ?? []), [values]);
  const update = useCallback(
    (id: string, wrapped: boolean) => {
      if (!threadId) return;
      useAppStore.setState((state) => {
        const thread = state.chatThreads[threadId];
        if (!thread) return state;
        const next = new Set(thread.wrappedCodeBlocks ?? []);
        if (wrapped) next.add(id);
        else next.delete(id);
        return {
          chatThreads: {
            ...state.chatThreads,
            [threadId]: { ...thread, wrappedCodeBlocks: [...next] },
          },
        };
      });
    },
    [threadId],
  );
  return [ids, update];
}

/** Retains horizontal code positions outside virtual rows without publishing scroll-frame updates. */
export function useChatCodeScrollLeft(
  threadId?: ThreadId,
): [ReadonlyMap<string, number> | undefined, (id: string, scrollLeft: number) => void] {
  const positions = useAppStore((state) =>
    threadId ? state.chatThreads[threadId]?.codeBlockScrollLeft : undefined,
  );
  const update = useCallback(
    (id: string, scrollLeft: number) => {
      if (!positions) return;
      if (scrollLeft > 0) positions.set(id, scrollLeft);
      else positions.delete(id);
    },
    [positions],
  );
  return [positions, update];
}
