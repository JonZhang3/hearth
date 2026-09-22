import type { FileChangedEvent } from '@hearth/contracts';

export type FileChange = FileChangedEvent['changes'][number];

interface AccumulatedChange {
  current: FileChange;
  precedingDelete?: FileChange;
}

/** Coalesces repeated native events while preserving a delete-create replacement pair. */
export function coalesceFileChanges(changes: readonly FileChange[]): FileChange[] {
  const accumulated = new Map<string, AccumulatedChange>();

  for (const change of changes) {
    const previous = accumulated.get(change.relativePath);
    if (!previous) {
      accumulated.set(change.relativePath, { current: change });
      continue;
    }

    if (previous.current.change === 'created' && change.change === 'deleted') {
      accumulated.delete(change.relativePath);
      continue;
    }

    if (previous.current.change === 'deleted' && change.change === 'created') {
      accumulated.set(change.relativePath, {
        precedingDelete: previous.current,
        current: change,
      });
      continue;
    }

    accumulated.set(change.relativePath, { current: change });
  }

  return [...accumulated.values()].flatMap(({ precedingDelete, current }) =>
    precedingDelete ? [precedingDelete, current] : [current],
  );
}
