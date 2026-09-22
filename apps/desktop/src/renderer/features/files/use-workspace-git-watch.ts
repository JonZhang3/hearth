import type { WorkspaceId } from '@hearth/contracts';
import { useEffect, useRef, useState } from 'react';

interface WatchTransition {
  activeWorkspaceId?: WorkspaceId;
  generation: number;
}

/** Retains Git metadata polling only while a visible Renderer has an active consumer. */
export function useWorkspaceGitWatch(workspaceId: WorkspaceId | undefined, enabled: boolean): void {
  const transitionRef = useRef<WatchTransition>({ generation: 0 });
  const [visible, setVisible] = useState(() => document.visibilityState !== 'hidden');
  const desiredWorkspaceId = enabled && visible ? workspaceId : undefined;

  useEffect(() => {
    const handleVisibilityChange = (): void => setVisible(document.visibilityState !== 'hidden');
    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => document.removeEventListener('visibilitychange', handleVisibilityChange);
  }, []);

  useEffect(() => {
    const transition = transitionRef.current;
    const generation = transition.generation + 1;
    transition.generation = generation;
    const previousWorkspaceId = transition.activeWorkspaceId;
    if (desiredWorkspaceId === previousWorkspaceId) return;
    if (!desiredWorkspaceId) {
      transition.activeWorkspaceId = undefined;
      if (previousWorkspaceId) void window.hearth.git.unwatch(previousWorkspaceId);
      return;
    }
    void window.hearth.git
      .watch(desiredWorkspaceId)
      .then(() => {
        if (transitionRef.current.generation !== generation) {
          void window.hearth.git.unwatch(desiredWorkspaceId);
          return;
        }
        transitionRef.current.activeWorkspaceId = desiredWorkspaceId;
        if (previousWorkspaceId && previousWorkspaceId !== desiredWorkspaceId) {
          void window.hearth.git.unwatch(previousWorkspaceId);
        }
      })
      .catch((error) => {
        if (transitionRef.current.generation === generation) {
          transitionRef.current.activeWorkspaceId = undefined;
          if (previousWorkspaceId) void window.hearth.git.unwatch(previousWorkspaceId);
        }
        console.error(`Failed to watch Git metadata for Workspace ${desiredWorkspaceId}.`, error);
      });
  }, [desiredWorkspaceId]);

  useEffect(
    () => () => {
      const transition = transitionRef.current;
      transition.generation += 1;
      if (transition.activeWorkspaceId)
        void window.hearth.git.unwatch(transition.activeWorkspaceId);
      transition.activeWorkspaceId = undefined;
    },
    [],
  );
}
