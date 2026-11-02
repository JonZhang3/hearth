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

describe('Remote result notifications', () => {
  test('localizes plural counts and does not invent missing statistics', async () => {
    const { createInstance } = await import('i18next');
    const { I18NEXT_RESOURCES } = await import('../src/i18n/resources');
    const { remoteNotification } =
      await import('../src/renderer/features/source-control/source-control-remote-notifications');
    const i18n = createInstance();
    await i18n.init({ lng: 'en', resources: I18NEXT_RESOURCES });
    const result = (summary: any) => ({
      ok: true as const,
      result: { status: {} as any, remoteSummary: summary },
    });
    expect(remoteNotification('pull', result({ action: 'pull', pulled: 1 }), i18n.t).title).toBe(
      'Pulled 1 commit',
    );
    expect(remoteNotification('pull', result({ action: 'pull', pulled: 1000 }), i18n.t).title).toBe(
      'Pulled 1,000 commits',
    );
    expect(remoteNotification('pull', result({ action: 'pull' }), i18n.t).title).toBe(
      'Pull complete',
    );
    expect(
      remoteNotification('pull', result({ action: 'pull', pulled: 0, changed: false }), i18n.t)
        .title,
    ).toBe('Already up to date');
    for (const pulled of [1, 2])
      for (const pushed of [1, 2]) {
        const notice = remoteNotification(
          'sync',
          result({ action: 'sync', pulled, pushed }),
          i18n.t,
        );
        expect(notice.description).toContain(`Pulled ${pulled} commit${pulled === 1 ? '' : 's'}`);
        expect(notice.description).toContain(`Pushed ${pushed} commit${pushed === 1 ? '' : 's'}`);
      }
    for (const language of ['zh-CN', 'zh-TW', 'zh-HK', 'ja']) {
      await i18n.changeLanguage(language);
      const notice = remoteNotification(
        'pull',
        result({ action: 'pull', pulled: 5 }),
        i18n.t,
        false,
        language,
      );
      expect(notice.title).toContain('5');
      expect(notice.title).not.toMatch(/commit|pulled|notifications/);
    }
  });

  test('reports partial success, conflicts and refresh failures without hiding completed writes', async () => {
    const { createInstance } = await import('i18next');
    const { I18NEXT_RESOURCES } = await import('../src/i18n/resources');
    const { remoteNotification } =
      await import('../src/renderer/features/source-control/source-control-remote-notifications');
    const i18n = createInstance();
    await i18n.init({ lng: 'en', resources: I18NEXT_RESOURCES });
    const partial = remoteNotification(
      'fetch-all',
      {
        ok: true,
        result: {
          status: {} as any,
          remoteSummary: {
            action: 'fetch-all',
            remotes: [{ remote: 'origin' }, { remote: 'upstream', error: 'failed' }],
          },
        },
      },
      i18n.t,
    );
    expect(partial.type).toBe('warning');
    expect(partial.description).toContain('upstream');
    const failed = remoteNotification(
      'sync',
      {
        ok: false,
        message: 'rejected',
        summary: { action: 'sync', pulled: 3, failedPhase: 'push' },
      },
      i18n.t,
    );
    expect(failed.title).toBe('Pulled 3 commits, but push failed');
    const conflict = remoteNotification(
      'sync',
      {
        ok: false,
        message: 'conflict',
        summary: { action: 'sync', failedPhase: 'pull', conflicts: 2 },
      },
      i18n.t,
    );
    expect(conflict.description).toContain('2 files');
    expect(conflict.description).toContain('Push has not started');
    const fetchWithExistingConflicts = remoteNotification(
      'fetch',
      {
        ok: false,
        message: 'Could not resolve host',
        summary: { action: 'fetch', failedPhase: 'fetch', conflicts: 2 },
      },
      i18n.t,
    );
    expect(fetchWithExistingConflicts.title).toBe('Fetch failed');
    expect(fetchWithExistingConflicts.description).toContain('Check your network');
    expect(fetchWithExistingConflicts.description).not.toContain('conflict resolution');
    const refresh = remoteNotification(
      'pull',
      { ok: true, result: { status: {} as any, remoteSummary: { action: 'pull', pulled: 2 } } },
      i18n.t,
      true,
    );
    expect(refresh.type).toBe('warning');
    expect(refresh.title).toBe('Pulled 2 commits');
    expect(refresh.description).toContain('refreshing the view failed');
    expect(
      remoteNotification(
        'pull',
        {
          ok: true,
          result: {
            status: {} as any,
            remoteSummary: { action: 'pull', pulled: 0, changed: false, upstream: 'origin/main' },
          },
        },
        i18n.t,
      ).description,
    ).toBe('');
  });
});
