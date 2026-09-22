import type {
  FileRelativePath,
  GitFileArea,
  GitRemoteActionInput,
  WorkspaceId,
} from '@hearth/contracts';

import type { HearthGitApi } from '../../../preload';
import { clearSourceControlCommitMessage } from './source-control-session-state';

export interface SourceControlCommitActionInput {
  workspaceId: WorkspaceId;
  message: string;
  all: boolean;
  amend: boolean;
  signoff: boolean;
  remoteAction?: Extract<GitRemoteActionInput['action'], 'push' | 'sync'>;
}

export class SourceControlRemoteActionError extends Error {
  readonly commitCompleted = true;

  constructor(reason: unknown) {
    super(reason instanceof Error ? reason.message : String(reason));
    this.name = 'SourceControlRemoteActionError';
    this.cause = reason;
  }
}

const GIT_CHANGE_PATH_BATCH_SIZE = 1_000;

/** Applies path-scoped Git changes in transport-safe batches without truncating the selection. */
export async function changeSourceControlPaths(
  api: Pick<HearthGitApi, 'change'>,
  input: {
    workspaceId: WorkspaceId;
    action: 'stage' | 'unstage' | 'discard';
    paths: readonly FileRelativePath[];
    area?: GitFileArea;
  },
): Promise<void> {
  for (let offset = 0; offset < input.paths.length; offset += GIT_CHANGE_PATH_BATCH_SIZE) {
    await api.change({
      workspaceId: input.workspaceId,
      action: input.action,
      paths: input.paths.slice(offset, offset + GIT_CHANGE_PATH_BATCH_SIZE),
      area: input.area,
    });
  }
}

/** Commits first, clears the consumed draft, then performs the requested remote action. */
export async function commitSourceControlChanges(
  api: Pick<HearthGitApi, 'commit' | 'remote'>,
  input: SourceControlCommitActionInput,
): Promise<void> {
  await api.commit({
    workspaceId: input.workspaceId,
    message: input.message,
    all: input.all,
    amend: input.amend,
    signoff: input.signoff,
  });
  clearSourceControlCommitMessage(input.workspaceId);
  if (input.remoteAction) {
    try {
      await api.remote({ workspaceId: input.workspaceId, action: input.remoteAction });
    } catch (reason) {
      throw new SourceControlRemoteActionError(reason);
    }
  }
}
