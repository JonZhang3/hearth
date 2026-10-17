import { createContext, useContext } from 'react';
import type { ThreadId, WorkspaceId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { toast } from '@hearth/ui/components/sonner';
import { userErrorMessage } from '../../user-error-message';
import { resolveChatToolPath } from './chat-tool-presentation';

/** Supplies workspace capabilities to read-only timelines independently of Chat thread storage. */
export const ChatToolContext = createContext<{
  workspaceId: WorkspaceId;
  workspacePath?: string;
  onOpenFile(path: string, line?: number, column?: number): void;
} | null>(null);

/** Routes every tool file action through workspace navigation or authorized external access. */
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
  const openExternalFile = useAppStore((state) => state.openExternalFile);
  const workspaceId = context?.workspaceId ?? storedId;
  const workspacePath = context ? context.workspacePath : storedPath;
  return {
    workspaceId,
    workspacePath,
    onOpenFile: (path: string, line?: number, column?: number) => {
      void (async () => {
        const target = resolveChatToolPath(path, workspacePath);
        if (!target) return;
        const location = line ? { line, column } : undefined;
        if (!target.relativePath && /^(?:\/|[A-Za-z]:[\\/])/.test(target.fullPath)) {
          if (workspaceId) await openExternalFile(target.fullPath, location, workspaceId);
          return;
        }
        const relativePath = target.relativePath ?? path;
        if (context) await context.onOpenFile(relativePath, line, column);
        else await openFile(relativePath, relativePath.split('/').at(-1) ?? relativePath, location);
      })().catch((reason) => toast.error(userErrorMessage(reason, 'userErrors.files')));
    },
  };
}
