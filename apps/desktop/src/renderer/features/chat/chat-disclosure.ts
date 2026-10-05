import { createContext, useContext, useCallback, useMemo } from 'react';
import type { ThreadId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';

/** Child timelines store UI choices under their parent without requiring a child Chat thread. */
export const ChatDisclosureScope = createContext<{ threadId: ThreadId; prefix: string } | null>(
  null,
);

/** Keeps disclosure state outside virtual rows so unmounting never resets the reader's choices. */
export function useChatDisclosureIds(
  threadId: ThreadId,
): [Set<string>, (update: (current: Set<string>) => Set<string>) => void] {
  const scope = useContext(ChatDisclosureScope);
  const ownerId = scope?.threadId ?? threadId;
  const prefix = scope?.prefix ?? '';
  const values = useAppStore((state) => state.chatThreads[ownerId]?.expandedItems);
  const ids = useMemo(
    () =>
      new Set(
        (values ?? []).filter((id) => id.startsWith(prefix)).map((id) => id.slice(prefix.length)),
      ),
    [values, prefix],
  );
  const update = useCallback(
    (updater: (current: Set<string>) => Set<string>) =>
      useAppStore.setState((state) => {
        const thread = state.chatThreads[ownerId];
        if (!thread) return state;
        const current = new Set(
          (thread.expandedItems ?? [])
            .filter((id) => id.startsWith(prefix))
            .map((id) => id.slice(prefix.length)),
        );
        const next = updater(current);
        if (
          next === current ||
          (next.size === current.size && [...next].every((id) => current.has(id)))
        )
          return state;
        return {
          chatThreads: {
            ...state.chatThreads,
            [ownerId]: {
              ...thread,
              expandedItems: [
                ...(thread.expandedItems ?? []).filter((id) => !id.startsWith(prefix)),
                ...[...next].map((id) => prefix + id),
              ],
            },
          },
        };
      }),
    [ownerId, prefix],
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

interface WorkScrollPosition {
  top: number;
  anchor?: string;
  offset: number;
}
// Bounded, session-only view state; high-frequency scrolling does not publish store updates.
const workScrollPositions = new Map<string, WorkScrollPosition>();
/** Retains nested work-list anchors across virtual row and tab remounts. */
export function useChatWorkScroll(threadId: ThreadId, groupId: string): WorkScrollPosition {
  const scope = useContext(ChatDisclosureScope);
  const key = JSON.stringify([scope?.threadId ?? threadId, scope?.prefix ?? '', groupId]);
  return useMemo(() => {
    let position = workScrollPositions.get(key);
    if (!position) {
      position = { top: 0, offset: 0 };
      workScrollPositions.set(key, position);
      if (workScrollPositions.size > 512)
        workScrollPositions.delete(workScrollPositions.keys().next().value!);
    }
    return position;
  }, [key]);
}
