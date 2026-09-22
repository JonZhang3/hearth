import type { WorkspaceId } from '@hearth/contracts';

export interface SourceControlComposerState {
  error?: string;
  generating: boolean;
  message: string;
}

const EMPTY_COMPOSER_STATE: SourceControlComposerState = Object.freeze({
  generating: false,
  message: '',
});

const composerStates = new Map<WorkspaceId, SourceControlComposerState>();
const listeners = new Map<WorkspaceId, Set<() => void>>();
const generations = new Map<WorkspaceId, number>();

function publish(workspaceId: WorkspaceId): void {
  for (const listener of listeners.get(workspaceId) ?? []) listener();
}

function updateComposer(
  workspaceId: WorkspaceId,
  update: (current: SourceControlComposerState) => SourceControlComposerState,
): void {
  const current = composerStates.get(workspaceId) ?? EMPTY_COMPOSER_STATE;
  const next = update(current);
  if (next === current) return;
  composerStates.delete(workspaceId);
  composerStates.set(workspaceId, next);
  // Keep transient state bounded even if a removed Workspace misses explicit cleanup.
  while (composerStates.size > 20) composerStates.delete(composerStates.keys().next().value!);
  publish(workspaceId);
}

export function getSourceControlComposerState(
  workspaceId: WorkspaceId,
): SourceControlComposerState {
  return composerStates.get(workspaceId) ?? EMPTY_COMPOSER_STATE;
}

export function subscribeSourceControlComposer(
  workspaceId: WorkspaceId,
  listener: () => void,
): () => void {
  const workspaceListeners = listeners.get(workspaceId) ?? new Set();
  workspaceListeners.add(listener);
  listeners.set(workspaceId, workspaceListeners);
  return () => {
    workspaceListeners.delete(listener);
    if (workspaceListeners.size === 0) listeners.delete(workspaceId);
  };
}

export function setSourceControlCommitMessage(workspaceId: WorkspaceId, message: string): void {
  updateComposer(workspaceId, (current) =>
    current.message === message ? current : { ...current, message },
  );
}

export function clearSourceControlCommitMessage(workspaceId: WorkspaceId): void {
  setSourceControlCommitMessage(workspaceId, '');
}

/** Owns generation independently of mounted surfaces while preserving explicit user edits by default. */
export async function generateSourceControlCommitMessage(
  workspaceId: WorkspaceId,
  options: {
    replaceDraft?: 'if-unchanged' | 'always';
    scope?: 'auto' | 'staged' | 'working-tree';
  } = {},
): Promise<string | undefined> {
  const generation = (generations.get(workspaceId) ?? 0) + 1;
  generations.set(workspaceId, generation);
  const draftAtStart = getSourceControlComposerState(workspaceId).message;
  updateComposer(workspaceId, (current) => ({ ...current, error: undefined, generating: true }));
  try {
    const result = await window.hearth.providers.generateCommitMessage({
      workspaceId,
      scope: options.scope ?? 'auto',
    });
    if (generations.get(workspaceId) !== generation || result.status === 'cancelled')
      return undefined;
    updateComposer(workspaceId, (current) => ({
      ...current,
      generating: false,
      message:
        options.replaceDraft === 'always' || current.message === draftAtStart
          ? result.message
          : current.message,
    }));
    return result.message;
  } catch (reason) {
    if (generations.get(workspaceId) !== generation) return;
    updateComposer(workspaceId, (current) => ({
      ...current,
      error: reason instanceof Error ? reason.message : String(reason),
      generating: false,
    }));
    return undefined;
  } finally {
    if (generations.get(workspaceId) === generation) {
      updateComposer(workspaceId, (current) =>
        current.generating ? { ...current, generating: false } : current,
      );
    }
  }
}

export async function cancelSourceControlCommitMessage(workspaceId: WorkspaceId): Promise<void> {
  generations.set(workspaceId, (generations.get(workspaceId) ?? 0) + 1);
  updateComposer(workspaceId, (current) => ({ ...current, error: undefined, generating: false }));
  await window.hearth.providers.cancelCommitMessageGeneration(workspaceId);
}

export function consumeSourceControlComposerError(workspaceId: WorkspaceId): string | undefined {
  const error = getSourceControlComposerState(workspaceId).error;
  if (error) updateComposer(workspaceId, (current) => ({ ...current, error: undefined }));
  return error;
}

export function clearSourceControlSessionState(workspaceId: WorkspaceId): void {
  generations.set(workspaceId, (generations.get(workspaceId) ?? 0) + 1);
  composerStates.delete(workspaceId);
  publish(workspaceId);
}
