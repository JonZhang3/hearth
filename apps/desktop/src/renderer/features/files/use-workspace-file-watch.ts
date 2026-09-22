import type { WorkspaceId } from '@hearth/contracts';
import { useEffect, useRef } from 'react';

import { invalidateFileResource } from './file-resource-cache';
import {
  invalidateMarkdownImage,
  invalidateWorkspaceMarkdownImages,
} from './markdown-image-resource';

interface WatchTransition {
  generation: number;
  activeWorkspaceId?: WorkspaceId;
}

/** Keeps one Workspace watch active and starts replacements before releasing the previous target. */
export function useWorkspaceFileWatch(
  workspaceId: WorkspaceId | undefined,
  enabled: boolean,
): void {
  const transitionRef = useRef<WatchTransition>({ generation: 0 });
  const desiredWorkspaceId = enabled ? workspaceId : undefined;

  useEffect(() => {
    const transition = transitionRef.current;
    const generation = transition.generation + 1;
    transition.generation = generation;
    const previousWorkspaceId = transition.activeWorkspaceId;
    if (desiredWorkspaceId === previousWorkspaceId) return;

    if (!desiredWorkspaceId) {
      transition.activeWorkspaceId = undefined;
      if (previousWorkspaceId) void window.hearth.files.unwatch(previousWorkspaceId);
      return;
    }

    void window.hearth.files
      .watch(desiredWorkspaceId)
      .then(() => {
        if (transitionRef.current.generation !== generation) {
          void window.hearth.files.unwatch(desiredWorkspaceId);
          return;
        }
        transitionRef.current.activeWorkspaceId = desiredWorkspaceId;
        if (previousWorkspaceId && previousWorkspaceId !== desiredWorkspaceId) {
          void window.hearth.files.unwatch(previousWorkspaceId);
        }
      })
      .catch((error) => {
        console.error(`Failed to watch Workspace ${desiredWorkspaceId}.`, error);
      });
  }, [desiredWorkspaceId]);

  useEffect(
    () =>
      window.hearth.files.onChanged((event) => {
        if (event.workspaceId !== workspaceId) return;
        if (event.overflow) {
          invalidateFileResource(event.workspaceId);
          invalidateWorkspaceMarkdownImages(event.workspaceId);
          return;
        }
        for (const change of event.changes) {
          invalidateFileResource(event.workspaceId, change.relativePath);
          if (change.isDirectory !== true)
            invalidateMarkdownImage(
              event.workspaceId,
              change.relativePath,
              change.change === 'deleted',
            );
        }
      }),
    [workspaceId],
  );

  useEffect(() => {
    if (!workspaceId || !enabled) return;
    const handleFocus = (): void => invalidateWorkspaceMarkdownImages(workspaceId);
    window.addEventListener('focus', handleFocus);
    return () => window.removeEventListener('focus', handleFocus);
  }, [enabled, workspaceId]);

  useEffect(
    () => () => {
      const transition = transitionRef.current;
      transition.generation += 1;
      if (transition.activeWorkspaceId)
        void window.hearth.files.unwatch(transition.activeWorkspaceId);
      transition.activeWorkspaceId = undefined;
    },
    [],
  );
}
