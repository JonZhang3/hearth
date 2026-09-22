import { afterEach, describe, expect, test } from 'bun:test';
import type { FileRelativePath, WorkspaceId } from '@hearth/contracts';

import {
  changeSourceControlPaths,
  commitSourceControlChanges,
  SourceControlRemoteActionError,
} from '../src/renderer/features/source-control/source-control-actions';
import {
  clearSourceControlSessionState,
  getSourceControlComposerState,
  setSourceControlCommitMessage,
} from '../src/renderer/features/source-control/source-control-session-state';

const workspaceId = 'workspace-source-control-actions' as WorkspaceId;

afterEach(() => clearSourceControlSessionState(workspaceId));

describe('Source Control commit actions', () => {
  test('applies path-scoped changes in complete bounded batches', async () => {
    const calls: number[] = [];
    const paths = Array.from(
      { length: 2_001 },
      (_, index) => `file-${index}.txt` as FileRelativePath,
    );

    await changeSourceControlPaths(
      {
        change: async (input) => {
          calls.push(input.action === 'stage-all' ? 0 : input.paths.length);
          return {} as never;
        },
      },
      {
        workspaceId,
        action: 'stage',
        paths,
      },
    );

    expect(calls).toEqual([1_000, 1_000, 1]);
  });

  test('commits all changes before pushing and clears the consumed draft', async () => {
    const calls: string[] = [];
    setSourceControlCommitMessage(workspaceId, 'feat: status bar');

    await commitSourceControlChanges(
      {
        commit: async (input) => {
          calls.push(`commit:${input.all}:${input.message}`);
          return {} as never;
        },
        remote: async (input) => {
          calls.push(`remote:${input.action}`);
          return {} as never;
        },
      },
      {
        workspaceId,
        message: 'feat: status bar',
        all: true,
        amend: false,
        signoff: false,
        remoteAction: 'push',
      },
    );

    expect(calls).toEqual(['commit:true:feat: status bar', 'remote:push']);
    expect(getSourceControlComposerState(workspaceId).message).toBe('');
  });

  test('preserves the generated draft when commit fails and never starts the remote action', async () => {
    let remoteCalls = 0;
    setSourceControlCommitMessage(workspaceId, 'generated');

    await expect(
      commitSourceControlChanges(
        {
          commit: async () => {
            throw new Error('commit failed');
          },
          remote: async () => {
            remoteCalls += 1;
            return {} as never;
          },
        },
        {
          workspaceId,
          message: 'generated',
          all: true,
          amend: false,
          signoff: false,
          remoteAction: 'push',
        },
      ),
    ).rejects.toThrow('commit failed');

    expect(remoteCalls).toBe(0);
    expect(getSourceControlComposerState(workspaceId).message).toBe('generated');
  });

  test('marks a remote failure as occurring after a successful commit', async () => {
    await expect(
      commitSourceControlChanges(
        {
          commit: async () => ({}) as never,
          remote: async () => {
            throw new Error('push rejected');
          },
        },
        {
          workspaceId,
          message: 'generated',
          all: false,
          amend: false,
          signoff: false,
          remoteAction: 'push',
        },
      ),
    ).rejects.toBeInstanceOf(SourceControlRemoteActionError);
  });
});
