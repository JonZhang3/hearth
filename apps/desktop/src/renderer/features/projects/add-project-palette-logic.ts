import { userErrorMessage } from '../../user-error-message';
import type { ProjectAddMode, ProjectAddResult } from '@hearth/contracts';

export type AddProjectActivity =
  | 'picking-local'
  | 'detecting-local'
  | 'initializing-git'
  | 'opening-folder'
  | 'picking-clone-parent'
  | 'picking-create-parent'
  | 'cloning'
  | 'creating';

/** Maps explicit local Project decisions to their visible pending state. */
export function localProjectActivity(mode: Exclude<ProjectAddMode, 'detect'>): AddProjectActivity {
  return mode === 'initialize-git' ? 'initializing-git' : 'opening-folder';
}

/** Converts the Runtime union into the two UI transitions supported by the Palette. */
export function resolveLocalProjectResult(result: ProjectAddResult) {
  return result.status === 'added'
    ? { action: 'close' as const }
    : { action: 'confirm' as const, path: result.path };
}

/** Identifies operations that must not be interrupted by closing either Dialog. */
export function isProjectMutation(activity?: AddProjectActivity): boolean {
  return (
    activity === 'detecting-local' ||
    activity === 'initializing-git' ||
    activity === 'opening-folder' ||
    activity === 'cloning' ||
    activity === 'creating'
  );
}

/** Allows Backspace navigation outside inputs while clone and create mutations are idle. */
export function shouldNavigateBackFromForm(
  key: string,
  targetTagName: string,
  activity?: AddProjectActivity,
): boolean {
  return (
    key === 'Backspace' &&
    targetTagName !== 'INPUT' &&
    activity !== 'cloning' &&
    activity !== 'creating'
  );
}

/** Joins a system-selected parent directory with the inferred repository name. */
export function joinNativePath(
  parentDirectory: string,
  directoryName: string,
  platform: string,
): string {
  const separator = platform === 'win32' ? '\\' : '/';
  const trimmedParent = parentDirectory.trim();
  if (!trimmedParent) return directoryName;
  return `${trimmedParent.replace(/[\\/]+$/, '')}${separator}${directoryName}`;
}

/** Returns a user-facing error without coupling Palette rendering to IPC error classes. */
export function errorMessage(reason: unknown): string {
  return userErrorMessage(reason, 'userErrors.project');
}

/** Resolves keyboard and Back button navigation without retaining transient input state. */
export function previousAddProjectStep(step: 'source' | 'clone' | 'create') {
  if (step === 'clone' || step === 'create') return 'source' as const;
  return undefined;
}
