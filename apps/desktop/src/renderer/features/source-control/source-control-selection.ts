import type { WorkspaceSession } from '@hearth/contracts';

import type { SourceControlSelection } from './source-control-data';

type SourceControlPreferences = WorkspaceSession['sidebar']['sourceControl'];

/** Builds the canonical data selection shared by every mounted Source Control surface. */
export function createSourceControlSelection(
  preferences: SourceControlPreferences | undefined,
): SourceControlSelection {
  const filter = preferences?.historyRefFilter ?? { mode: 'auto' as const };
  return {
    targetBranch: preferences?.targetBranch ?? null,
    historyFollowComparison: preferences?.historyFollowComparison ?? true,
    historyRefFilter:
      filter.mode === 'custom'
        ? { mode: 'custom', refs: [...filter.refs].toSorted() }
        : { mode: filter.mode },
  };
}
