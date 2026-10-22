import type { GitFileArea, GitOperationState } from '@hearth/contracts';

export type SourceControlPrimaryActionKind = 'stage-all' | 'commit' | 'amend' | 'push' | 'publish';

export interface SourceControlActionPolicyInput {
  areas: readonly GitFileArea[];
  ahead: number;
  behind: number;
  hasBranch: boolean;
  hasHead: boolean;
  hasMessage: boolean;
  hasRemote: boolean;
  hasTarget: boolean;
  hasUpstream: boolean;
  amend: boolean;
  busy: boolean;
  operation: GitOperationState;
}

export interface SourceControlActionPolicy {
  composer: {
    disabled: boolean;
  };
  primary: {
    kind: SourceControlPrimaryActionKind;
    disabled: boolean;
  };
  branch: {
    enabled: boolean;
    rebase: boolean;
  };
  menu: {
    commitAll: boolean;
    commitPush: boolean;
    commitSync: boolean;
    amend: boolean;
    signoff: boolean;
    push: boolean;
    forcePush: boolean;
    pull: boolean;
    fastForward: boolean;
    sync: boolean;
    rebase: boolean;
    fetch: boolean;
    publish: boolean;
  };
}

const UNSTAGED_AREAS = new Set<GitFileArea>(['conflict', 'unstaged', 'untracked']);

/** Derives every Changes composer action from one immutable Git status snapshot. */
export function getSourceControlActionPolicy(
  input: SourceControlActionPolicyInput,
): SourceControlActionPolicy {
  const hasStaged = input.areas.includes('staged');
  const hasUnstaged = input.areas.some((area) => UNSTAGED_AREAS.has(area));
  const hasUncommitted = hasStaged || hasUnstaged;
  const hasTrackedChanges = input.areas.some((area) =>
    ['staged', 'unstaged', 'conflict'].includes(area),
  );
  const operationActive = input.operation !== 'none';
  const mutationBlocked = input.busy || operationActive;

  let primary: SourceControlActionPolicy['primary'];
  if (input.amend) {
    primary = { kind: 'amend', disabled: mutationBlocked || !input.hasHead || !input.hasMessage };
  } else if (hasStaged) {
    primary = { kind: 'commit', disabled: mutationBlocked || !input.hasMessage };
  } else if (hasUnstaged) {
    // Staging resolved files remains available while a merge or rebase is active.
    primary = { kind: 'stage-all', disabled: input.busy };
  } else if (input.hasUpstream && input.ahead > 0) {
    primary = { kind: 'push', disabled: mutationBlocked || input.behind > 0 };
  } else if (!input.hasUpstream && input.hasRemote && input.hasBranch && input.hasHead) {
    primary = { kind: 'publish', disabled: mutationBlocked };
  } else {
    primary = { kind: 'commit', disabled: true };
  }

  return {
    composer: {
      disabled: !hasUncommitted && !(input.amend && input.hasHead),
    },
    primary,
    branch: {
      enabled: !mutationBlocked,
      rebase: !mutationBlocked && !hasTrackedChanges,
    },
    menu: {
      commitAll: !mutationBlocked && input.hasMessage && hasUncommitted,
      commitPush:
        !mutationBlocked &&
        input.hasMessage &&
        hasStaged &&
        input.hasUpstream &&
        input.behind === 0,
      commitSync: !mutationBlocked && input.hasMessage && hasStaged && input.hasUpstream,
      amend: !input.busy && !operationActive && input.hasHead,
      signoff: !input.busy && !operationActive,
      push: !mutationBlocked && input.hasUpstream && input.ahead > 0 && input.behind === 0,
      forcePush: !mutationBlocked && input.hasUpstream && (input.ahead > 0 || input.behind > 0),
      // Both pull modes fetch first; Git checks fast-forward safety against the updated refs.
      pull: !mutationBlocked && input.hasUpstream,
      fastForward: !mutationBlocked && input.hasUpstream,
      sync: !mutationBlocked && input.hasUpstream,
      rebase: !mutationBlocked && input.hasTarget && !hasTrackedChanges,
      fetch: !input.busy && input.hasRemote,
      publish:
        !mutationBlocked &&
        input.hasRemote &&
        input.hasBranch &&
        input.hasHead &&
        !input.hasUpstream,
    },
  };
}
