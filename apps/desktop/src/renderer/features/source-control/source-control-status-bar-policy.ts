import type { GitFileChange, GitOperationState } from '@hearth/contracts';

export type SourceControlStatusBarAction = 'open-commit' | 'push';

export interface SourceControlStatusBarPolicyInput {
  entries: readonly GitFileChange[];
  ahead: number;
  behind: number;
  hasUpstream: boolean;
  busy: boolean;
  generating: boolean;
  operation: GitOperationState;
  validated: boolean;
}

export interface SourceControlStatusBarPolicy {
  changeCount: number;
  hasStaged: boolean;
  hasUnstaged: boolean;
  primary: {
    action: SourceControlStatusBarAction;
    disabled: boolean;
  };
}

/** Derives the status-bar entry point from one validated Git snapshot. */
export function getSourceControlStatusBarPolicy(
  input: SourceControlStatusBarPolicyInput,
): SourceControlStatusBarPolicy {
  const changeCount = new Set(input.entries.map((entry) => entry.path)).size;
  const hasStaged = input.entries.some((entry) => entry.area === 'staged');
  const hasUnstaged = input.entries.some((entry) => (
    entry.area === 'conflict' || entry.area === 'unstaged' || entry.area === 'untracked'
  ));
  const mutationBlocked = input.busy
    || input.generating
    || input.operation !== 'none'
    || !input.validated;
  const action: SourceControlStatusBarAction = changeCount > 0 || !input.hasUpstream ? 'open-commit' : 'push';
  const canPush = input.hasUpstream && input.ahead > 0 && input.behind === 0;

  return {
    changeCount,
    hasStaged,
    hasUnstaged,
    primary: {
      action,
      disabled: mutationBlocked || (action === 'push' ? !canPush : changeCount === 0),
    },
  };
}
