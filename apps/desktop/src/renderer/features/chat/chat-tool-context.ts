import { createContext, useContext } from 'react';
import type { ThreadId, WorkspaceId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';

/** Supplies workspace capabilities to read-only timelines independently of Chat thread storage. */
export const ChatToolContext = createContext<{
  workspaceId: WorkspaceId;
  workspacePath?: string;
  onOpenFile(path: string, line?: number, column?: number): void;
} | null>(null);

/** Resolves tool file access from the owning view, with a main-thread fallback. */
export function useChatToolWorkspace(threadId: ThreadId) {
  const context = useContext(ChatToolContext);
  const storedId = useAppStore(
    (state) => state.chatThreads[threadId]?.snapshot?.thread.workspaceId,
  );
  const storedPath = useAppStore(
    (state) =>
      state.projects
        .flatMap((project) => project.workspaces)
        .find((workspace) => workspace.id === storedId)?.path,
  );
  const openFile = useAppStore((state) => state.openFile);
  return (
    context ?? {
      workspaceId: storedId,
      workspacePath: storedPath,
      onOpenFile: (path: string, line?: number, column?: number) => {
        void openFile(path, path.split('/').at(-1) ?? path, line ? { line, column } : undefined);
      },
    }
  );
}
