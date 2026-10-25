import { describe, expect, test } from 'bun:test';
import {
  ApplicationSessionSchema,
  AvailableExternalApplicationSchema,
  BrowserGuestRegistrationSchema,
  BrowserShortcutPolicySchema,
  BrowserShortcutEventSchema,
  BrowserPreviewFrameSchema,
  ChatAttachmentImportResultSchema,
  ChatDraftDocumentSchema,
  ChatResourceSchema,
  ChatActionResultSchema,
  DEFAULT_COMMIT_MESSAGE_PROMPT,
  OpenWithApplicationInputSchema,
  DirectoryEntrySchema,
  FileCreateOutcomeSchema,
  FileRenameOutcomeSchema,
  FileSearchInputSchema,
  FileSearchResultSchema,
  GenerateCommitMessageResultSchema,
  GitChangedEventSchema,
  GitChangeInputSchema,
  GitCompareInputSchema,
  GitCompareResultSchema,
  GitDiffSourceSchema,
  GitDiffTabSchema,
  GitHistoryAuthorsResultSchema,
  GitHistoryCountResultSchema,
  GitHistoryInputSchema,
  GitHistoryItemSchema,
  GitTagCreateInputSchema,
  PlaceholderTabSchema,
  ProjectAddResultSchema,
  ProjectCloneInputSchema,
  ProjectCloneProgressEventSchema,
  ProjectCreateInputSchema,
  parseProjectCloneRemoteUrl,
  parseRuntimeResult,
  ProviderApplicationSettingsPatchSchema,
  ProviderApplicationSettingsSchema,
  DiscoveredProviderSkillSchema,
  ProviderSkillCreatePersonalInputSchema,
  ProviderSkillSetEnabledInputSchema,
  ProviderAccountLoginResultSchema,
  ProviderAccountStateSchema,
  ProviderAccountUsageRefreshInputSchema,
  ProviderAccountUsageSnapshotSchema,
  CodexResetCreditConsumeInputSchema,
  CodexResetCreditConsumeResultSchema,
  ProviderAuthSchema,
  ProviderCapabilitiesSchema,
  ProviderModelSchema,
  ProviderResumeCursorSchema,
  RUNTIME_PROTOCOL_VERSION,
  RuntimeReadyEventSchema,
  RuntimeRequestSchema,
  RuntimeResponseSchema,
  RuntimeWireMessageSchema,
  ScriptCreateInputSchema,
  ScriptRunSchema,
  TerminalAgentProviderSessionSchema,
  TerminalLinkClassificationSchema,
  TerminalLinkTargetSchema,
  TerminalTabSchema,
  WorkspaceSessionSchema,
} from './index';
import {
  ProjectIconPreferenceSchema,
  ProjectUpdateInputSchema,
  WorkspaceCreateInputSchema,
  WorkspaceIdSchema,
  WorkspaceReferenceSearchResultSchema,
  WorkspaceRemoveInputSchema,
  WorkspaceRemoveResultSchema,
  WorkspaceUpdateInputSchema,
} from './workspace';
import {
  ChatEmptyTabMoveInputSchema,
  ChatTabCreateInputSchema,
  ChatTabOpenInputSchema,
} from './chat';

describe('runtime contracts', () => {
  const operationId = '00000000-0000-4000-8000-000000000001';

  test('keeps old Chat documents valid while bounding imported file metadata', () => {
    expect(
      ChatDraftDocumentSchema.parse({ version: 1, contexts: [], images: [] }).files,
    ).toBeUndefined();
    expect(
      ChatAttachmentImportResultSchema.safeParse({
        images: [],
        files: [
          {
            id: operationId,
            name: 'trace.log',
            mimeType: 'application/octet-stream',
            sizeBytes: 50 * 1024 * 1024,
          },
        ],
      }).success,
    ).toBeTrue();
    expect(
      ChatAttachmentImportResultSchema.safeParse({
        images: [],
        files: [
          {
            id: operationId,
            name: 'trace.log',
            mimeType: 'application/octet-stream',
            sizeBytes: 50 * 1024 * 1024 + 1,
          },
        ],
      }).success,
    ).toBeFalse();
  });

  test('validates Project and Workspace management inputs', () => {
    expect(ProjectUpdateInputSchema.parse({ projectId: 'project-1', name: 'Renamed' }).name).toBe(
      'Renamed',
    );
    expect(
      WorkspaceCreateInputSchema.parse({ projectId: 'project-1' }).reuseExistingBranch,
    ).toBeFalse();
    expect(
      WorkspaceUpdateInputSchema.safeParse({
        workspaceId: 'workspace-1',
        displayName: 'x'.repeat(161),
      }).success,
    ).toBeFalse();
    expect(
      WorkspaceRemoveInputSchema.parse({ workspaceId: 'workspace-1' }).deleteBranch,
    ).toBeFalse();
    expect(
      WorkspaceReferenceSearchResultSchema.safeParse({
        references: Array.from({ length: 101 }, (_, index) => ({
          name: `branch-${index}`,
          fullName: `refs/heads/branch-${index}`,
          kind: 'local',
          checkedOut: false,
        })),
        nextCursor: null,
      }).success,
    ).toBeFalse();
    expect(
      WorkspaceRemoveResultSchema.safeParse({
        projects: [],
        deletedBranch: null,
        preservedBranch: { branchName: 'feature', head: 'abc' },
      }).success,
    ).toBeTrue();
  });

  test('validates Script definitions and ephemeral run state', () => {
    expect(
      ScriptCreateInputSchema.safeParse({
        projectId: 'project-1',
        name: 'Develop',
        command: 'bun run dev',
      }).success,
    ).toBeTrue();
    expect(
      ScriptCreateInputSchema.safeParse({
        projectId: 'project-1',
        name: 'x'.repeat(81),
        command: 'bun run dev',
      }).success,
    ).toBeFalse();
    expect(
      ScriptRunSchema.safeParse({
        id: operationId,
        scriptId: '00000000-0000-4000-8000-000000000002',
        projectId: 'project-1',
        workspaceId: 'workspace-1',
        name: 'Check',
        state: 'running',
        tabId: 'terminal-1',
        paneId: 'pane-1',
        createdAt: '2026-09-28T00:00:00.000Z',
        updatedAt: '2026-09-28T00:00:00.000Z',
      }).success,
    ).toBeTrue();
  });

  test('bounds persisted Project icon preferences', () => {
    expect(ProjectIconPreferenceSchema.parse({ kind: 'automatic' })).toEqual({ kind: 'automatic' });
    expect(ProjectIconPreferenceSchema.parse({ kind: 'emoji', value: '👩🏽‍💻' })).toEqual({
      kind: 'emoji',
      value: '👩🏽‍💻',
    });
    expect(
      ProjectIconPreferenceSchema.safeParse({ kind: 'emoji', value: '\u0000' }).success,
    ).toBeFalse();
    expect(
      ProjectIconPreferenceSchema.safeParse({ kind: 'icon', name: 'code', color: 'blue' }).success,
    ).toBeTrue();
    expect(
      ProjectIconPreferenceSchema.safeParse({ kind: 'icon', name: 'unknown', color: 'blue' })
        .success,
    ).toBeFalse();
  });

  test('defaults Chat tab placement to pinned and accepts explicit previews', () => {
    const create = ChatTabCreateInputSchema.parse({
      workspaceId: 'workspace-1',
      tabId: 'chat-1',
      targetGroupId: 'group-1',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
    });
    expect(create.openMode).toBe('pinned');
    expect(
      ChatTabOpenInputSchema.parse({
        workspaceId: 'workspace-1',
        threadId: 'thread-1',
        tabId: 'chat-2',
        targetGroupId: 'group-1',
        openMode: 'preview',
      }).openMode,
    ).toBe('preview');
    expect(
      ChatEmptyTabMoveInputSchema.parse({
        threadId: 'thread-1',
        tabId: 'chat-1',
        targetWorkspaceId: 'workspace-2',
        targetGroupId: 'group-2',
      }).targetWorkspaceId,
    ).toBe(WorkspaceIdSchema.parse('workspace-2'));
  });

  test('validates Browser guest presentation defaults and preview frames', () => {
    expect(
      BrowserGuestRegistrationSchema.parse({
        tabId: 'browser-1',
        workspaceId: 'workspace-1',
        webContentsId: 42,
        partition: 'persist:hearth-browser-default',
        zoom: 1.25,
        colorScheme: 'dark',
      }),
    ).toMatchObject({ zoom: 1.25, colorScheme: 'dark' });
    expect(
      BrowserPreviewFrameSchema.parse({
        dataUrl: 'data:image/jpeg;base64,abc',
        createdAt: new Date(0).toISOString(),
      }).dataUrl,
    ).toStartWith('data:image/jpeg');
  });

  test('defaults commit-message settings and drops the removed text-generation field', () => {
    expect(
      ProviderApplicationSettingsSchema.parse({
        textGenerationModel: { instanceId: 'codex', model: 'gpt-5' },
      }),
    ).toEqual({
      agentStatusHooksEnabled: true,
      checkForUpdates: true,
      defaultChatModel: null,
      chatTitleModel: null,
      commitMessageModel: null,
      commitMessagePrompt: DEFAULT_COMMIT_MESSAGE_PROMPT,
      disabledSkillIds: [],
    });
    expect(
      ProviderApplicationSettingsPatchSchema.safeParse({ textGenerationModel: null }).success,
    ).toBeFalse();
    expect(
      ProviderApplicationSettingsPatchSchema.safeParse({ commitMessagePrompt: 'x'.repeat(4_001) })
        .success,
    ).toBeFalse();
    expect(
      ProviderApplicationSettingsPatchSchema.safeParse({ disabledSkillIds: Array(1_001).fill('x') })
        .success,
    ).toBeFalse();
  });

  test('validates file and native Skill execution metadata', () => {
    const shared = {
      id: 'skill-1',
      name: 'review',
      description: 'Review changes',
      scope: 'personal' as const,
      enabled: true,
      manageable: true,
      revealable: true,
      providers: [
        {
          instanceId: 'codex',
          kind: 'codex' as const,
          displayName: 'Codex',
          enabled: true,
        },
      ],
    };
    expect(
      DiscoveredProviderSkillSchema.parse({
        ...shared,
        execution: { kind: 'file', invocation: '/review' },
      }).execution,
    ).toEqual({ kind: 'file', invocation: '/review' });
    expect(
      DiscoveredProviderSkillSchema.parse({
        ...shared,
        execution: { kind: 'native', invocation: 'skill:review' },
      }).execution,
    ).toEqual({ kind: 'native', invocation: 'skill:review', aliases: [] });
    expect(
      ChatResourceSchema.parse({
        kind: 'skill',
        name: 'review',
        description: 'Review changes',
        scope: 'project',
        execution: 'file',
        invocation: '/review',
      }),
    ).toMatchObject({
      kind: 'skill',
      scope: 'project',
      execution: 'file',
      invocation: '/review',
    });
    expect(
      ChatResourceSchema.parse({
        kind: 'command',
        name: 'code-review',
        description: 'Review changes',
        aliases: ['review'],
        argumentHint: '<commit> [focus]',
      }),
    ).toMatchObject({ kind: 'command', aliases: ['review'], argumentHint: '<commit> [focus]' });
  });

  test('preserves partial resource discovery without changing complete catalog responses', () => {
    expect(ChatActionResultSchema.parse({ action: 'resources', resources: [] })).toEqual({
      action: 'resources',
      resources: [],
    });
    expect(
      ChatActionResultSchema.parse({
        action: 'resources',
        resources: [],
        providerResourcesUnavailable: true,
      }),
    ).toEqual({
      action: 'resources',
      resources: [],
      providerResourcesUnavailable: true,
    });
  });

  test('validates Skill management inputs strictly', () => {
    expect(
      ProviderSkillSetEnabledInputSchema.parse({ skillId: 'skill-1', enabled: false }),
    ).toEqual({ skillId: 'skill-1', enabled: false });
    expect(ProviderSkillCreatePersonalInputSchema.parse({ name: 'Review changes' })).toEqual({
      name: 'Review changes',
    });
    expect(
      ProviderSkillCreatePersonalInputSchema.safeParse({ name: 'review', overwrite: true }).success,
    ).toBeFalse();
  });

  test('defaults persisted Terminal custom titles without conflating the automatic title', () => {
    const parsed = TerminalTabSchema.parse({
      id: 'terminal-1',
      kind: 'terminal',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
      activePaneId: 'pane-1',
      layout: { kind: 'leaf', paneId: 'pane-1' },
      panes: [
        {
          id: 'pane-1',
          target: { kind: 'local' },
          cwd: { kind: 'workspace' },
          createdAt: new Date(0).toISOString(),
        },
      ],
    });
    expect(parsed.customTitle).toBeNull();
  });

  test('validates every Terminal link target result branch', () => {
    expect(TerminalLinkTargetSchema.parse({ status: 'unavailable' })).toEqual({
      status: 'unavailable',
    });
    expect(
      TerminalLinkTargetSchema.parse({
        status: 'resolved',
        kind: 'file',
        scope: 'workspace',
        absolutePath: '/repo/src/index.ts',
        workspaceId: 'workspace-1',
        relativePath: 'src/index.ts',
      }),
    ).toMatchObject({
      status: 'resolved',
      scope: 'workspace',
      workspaceId: 'workspace-1',
    });
    expect(
      TerminalLinkTargetSchema.parse({
        status: 'resolved',
        kind: 'directory',
        scope: 'external',
        absolutePath: '/tmp/output',
      }),
    ).toMatchObject({ status: 'resolved', scope: 'external' });
    expect(() =>
      TerminalLinkTargetSchema.parse({
        status: 'resolved',
        kind: 'file',
        scope: 'workspace',
        absolutePath: '/repo/src/index.ts',
      }),
    ).toThrow();
  });

  test('keeps native external paths out of Renderer link classifications', () => {
    const resolutionId = '00000000-0000-4000-8000-000000000002';
    expect(
      TerminalLinkClassificationSchema.parse({
        status: 'resolved',
        kind: 'file',
        scope: 'workspace',
        resolutionId,
        workspaceId: 'workspace-1',
        relativePath: 'src/index.ts',
      }),
    ).toMatchObject({ status: 'resolved', scope: 'workspace' });
    expect(
      TerminalLinkClassificationSchema.parse({
        status: 'external-candidate',
        scope: 'external',
        resolutionId,
      }),
    ).toMatchObject({
      status: 'external-candidate',
      scope: 'external',
      resolutionId,
    });
    expect(() =>
      TerminalLinkClassificationSchema.parse({
        status: 'external-candidate',
        scope: 'external',
        resolutionId,
        absolutePath: '/tmp/secret',
      }),
    ).toThrow();
  });

  test('accepts the Project, Workspace, and recovery request interface', () => {
    const requests = [
      { kind: 'request', id: '1', method: 'runtime.getStatus', params: {} },
      { kind: 'request', id: 'flush', method: 'runtime.flush', params: {} },
      { kind: 'request', id: 'refresh-projects', method: 'project.refreshAll', params: {} },
      {
        kind: 'request',
        id: '2',
        method: 'project.add',
        params: { path: '/repo', mode: 'detect' },
      },
      {
        kind: 'request',
        id: '3',
        method: 'project.clone',
        params: {
          operationId,
          remoteUrl: 'git@github.com:openai/codex.git',
          parentPath: '~/Developer',
        },
      },
      {
        kind: 'request',
        id: 'create-project',
        method: 'project.create',
        params: { name: 'codex', parentPath: '~/Developer' },
      },
      {
        kind: 'request',
        id: '4',
        method: 'project.sync',
        params: { projectId: 'project-1' },
      },
      {
        kind: 'request',
        id: '5',
        method: 'workspaceSession.get',
        params: { workspaceId: 'workspace-1' },
      },
      {
        kind: 'request',
        id: 'workspace-reference-search',
        method: 'workspace.references.search',
        params: { projectId: 'project-1', query: 'main', cursor: null, limit: 50 },
      },
      {
        kind: 'request',
        id: '6',
        method: 'applicationSession.get',
        params: {},
      },
      {
        kind: 'request',
        id: 'provider-list',
        method: 'provider.list',
        params: {},
      },
      {
        kind: 'request',
        id: 'provider-update',
        method: 'provider.update',
        params: {
          patch: {
            instanceId: 'codex',
            binaryPath: '/usr/local/bin/codex',
            homePath: null,
          },
        },
      },
      {
        kind: 'request',
        id: 'provider-refresh',
        method: 'provider.refresh',
        params: { instanceId: 'codex' },
      },
      {
        kind: 'request',
        id: 'provider-settings',
        method: 'provider.applicationSettings.get',
        params: {},
      },
      {
        kind: 'request',
        id: 'disable-skill',
        method: 'provider.skills.setEnabled',
        params: { skillId: 'skill-1', enabled: false },
      },
      {
        kind: 'request',
        id: 'create-personal-skill',
        method: 'provider.skills.createPersonal',
        params: { name: 'Review changes' },
      },
      {
        kind: 'request',
        id: 'provider-generate',
        method: 'provider.generateCommitMessage',
        params: { workspaceId: 'workspace-1' },
      },
      {
        kind: 'request',
        id: 'provider-cancel-generation',
        method: 'provider.cancelCommitMessageGeneration',
        params: { workspaceId: 'workspace-1' },
      },
      {
        kind: 'request',
        id: 'terminal-close-guard',
        method: 'terminal.inspectClose',
        params: { sessionId: 'session-1' },
      },
      {
        kind: 'request',
        id: 'terminal-close',
        method: 'terminal.close',
        params: {
          sessionId: 'session-1',
          deleteHistory: true,
          confirmedRunningProcess: true,
        },
      },
      {
        kind: 'request',
        id: 'terminal-close-tab',
        method: 'terminal.closeTab',
        params: {
          workspaceId: 'workspace-1',
          tabId: 'terminal-tab-1',
          confirmedRunningProcess: false,
        },
      },
      {
        kind: 'request',
        id: 'create-file',
        method: 'files.createEntry',
        params: {
          workspaceId: 'workspace-1',
          parentRelativePath: 'src',
          name: 'new.ts',
          kind: 'file',
        },
      },
      {
        kind: 'request',
        id: 'rename-file',
        method: 'files.renameEntry',
        params: {
          workspaceId: 'workspace-1',
          relativePath: 'src/old.ts',
          name: 'new.ts',
        },
      },
      {
        kind: 'request',
        id: 'copy-file',
        method: 'files.copyEntry',
        params: {
          workspaceId: 'workspace-1',
          sourceRelativePath: 'src/new.ts',
          destinationDirectoryRelativePath: 'tests',
        },
      },
      {
        kind: 'request',
        id: 'resolve-native-file',
        method: 'files.resolveNativeTarget',
        params: {
          workspaceId: 'workspace-1',
          relativePath: 'src/new.ts',
          purpose: 'reveal',
        },
      },
      {
        kind: 'request',
        id: 'resolve-file-references',
        method: 'files.resolveReferences',
        params: {
          workspaceId: 'workspace-1',
          relativePaths: ['src/index.ts', 'index.ts'],
        },
      },
    ];
    for (const request of requests)
      expect(RuntimeRequestSchema.safeParse(request).success).toBeTrue();
    expect(parseRuntimeResult('project.refreshAll', [])).toEqual([]);
    const directoryResolution = [
      { requestedPath: 'apps', resolvedPath: 'apps', pathKind: 'directory' as const },
    ];
    expect(parseRuntimeResult('files.resolveReferences', directoryResolution)).toEqual(
      directoryResolution,
    );
    const legacyResolution = [{ requestedPath: 'main.ts', resolvedPath: 'src/main.ts' }];
    expect(parseRuntimeResult('files.resolveReferences', legacyResolution)).toEqual(
      legacyResolution,
    );
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'oversized-reference-page',
        method: 'workspace.references.search',
        params: { projectId: 'project-1', query: '', cursor: null, limit: 101 },
      }).success,
    ).toBeFalse();
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'too-many-file-references',
        method: 'files.resolveReferences',
        params: {
          workspaceId: 'workspace-1',
          relativePaths: Array.from({ length: 101 }, (_, index) => `src/file-${index}.ts`),
        },
      }).success,
    ).toBeFalse();
  });

  test('limits desktop file mutation failures to safe reasons', () => {
    expect(
      FileCreateOutcomeSchema.safeParse({ ok: false, reason: 'entry-exists' }).success,
    ).toBeTrue();
    expect(FileRenameOutcomeSchema.safeParse({ ok: false, reason: 'failed' }).success).toBeTrue();
    expect(
      FileRenameOutcomeSchema.safeParse({
        ok: false,
        reason: "EEXIST: open '/private/workspace/secret.txt'",
      }).success,
    ).toBeFalse();
  });

  test('keeps Git comparison input Runtime-owned and preserves optional aggregate line statistics', () => {
    expect(parseRuntimeResult('git.compare', null)).toBeNull();
    const compareInput = GitCompareInputSchema.parse({
      workspaceId: 'workspace-1',
      target: 'origin/main',
    });
    expect(String(compareInput.workspaceId)).toBe('workspace-1');
    expect(compareInput.target).toBe('origin/main');
    expect(
      GitCompareInputSchema.safeParse({
        workspaceId: 'workspace-1',
        target: 'main',
        untrackedPaths: ['src/new.ts'],
      }).success,
    ).toBeFalse();
    expect(
      GitCompareResultSchema.parse({
        target: 'main',
        targetHead: 'def',
        mergeBase: 'abc',
        ahead: 1,
        behind: 0,
        lineStats: { additions: 4, deletions: 2 },
        entries: [],
      }).lineStats,
    ).toEqual({ additions: 4, deletions: 2 });
    expect(
      GitCompareResultSchema.parse({
        target: 'main',
        targetHead: 'def',
        mergeBase: 'abc',
        ahead: 0,
        behind: 0,
        entries: [],
      }).lineStats,
    ).toBeUndefined();
  });

  test('supports native stage-all while bounding path-scoped Git mutations', () => {
    expect(
      GitChangeInputSchema.parse({
        workspaceId: 'workspace-1',
        action: 'stage-all',
      }).action,
    ).toBe('stage-all');
    expect(
      GitChangeInputSchema.safeParse({
        workspaceId: 'workspace-1',
        action: 'stage-all',
        paths: ['unexpected.txt'],
      }).success,
    ).toBeFalse();
    expect(
      GitChangeInputSchema.safeParse({
        workspaceId: 'workspace-1',
        action: 'stage',
        paths: Array.from({ length: 1_001 }, (_, index) => `file-${index}.txt`),
      }).success,
    ).toBeFalse();
  });

  test('validates Git watch requests, invalidations, and rename-aware diff sources', () => {
    for (const method of ['git.watch', 'git.unwatch'] as const) {
      expect(
        RuntimeRequestSchema.safeParse({
          kind: 'request',
          id: method,
          method,
          params: { workspaceId: 'workspace-1' },
        }).success,
      ).toBeTrue();
    }
    expect(
      GitChangedEventSchema.parse({
        eventId: 'git-change-1',
        type: 'git.changed',
        createdAt: new Date(0).toISOString(),
        workspaceId: 'workspace-1',
        origin: 'mutation',
      }).origin,
    ).toBe('mutation');
    expect(
      GitChangedEventSchema.parse({
        eventId: 'git-repository-change',
        type: 'git.changed',
        createdAt: new Date(0).toISOString(),
        workspaceId: 'workspace-1',
        origin: 'repository',
      }).origin,
    ).toBe('repository');
    expect(
      GitChangedEventSchema.safeParse({
        eventId: 'git-change-2',
        type: 'git.changed',
        createdAt: new Date(0).toISOString(),
        workspaceId: 'workspace-1',
        origin: 'unknown',
      }).success,
    ).toBeFalse();
    expect(
      GitDiffSourceSchema.parse({
        kind: 'commit',
        commit: '0123456789abcdef',
        path: 'src/new.ts',
        previousPath: 'src/old.ts',
      }).previousPath,
    ).toBe('src/old.ts');
    expect(
      GitDiffSourceSchema.safeParse({
        kind: 'chat-checkpoint',
        threadId: 'thread-1',
        messageId: 'message-1',
        path: 'src/file.ts',
      }).success,
    ).toBeFalse();
    expect(
      GitDiffSourceSchema.safeParse({
        kind: 'chat-activity',
        threadId: 'thread-1',
        activityId: 'activity-1',
        path: 'src/file.ts',
      }).success,
    ).toBeTrue();
  });

  test('recovers drafts only for writable unstaged Git diffs', () => {
    const shared = {
      id: 'diff-1',
      kind: 'git-diff' as const,
      title: 'file.ts',
      status: 'ready' as const,
      workspaceId: 'workspace-1',
      createdAt: new Date(0).toISOString(),
      dirtyDraftContent: 'draft',
      diskBaseline: { kind: 'missing' as const },
    };
    expect(
      GitDiffTabSchema.parse({
        ...shared,
        source: { kind: 'status', area: 'unstaged', path: 'file.ts' },
      }),
    ).toMatchObject({
      dirtyDraftContent: 'draft',
      diskBaseline: { kind: 'missing' },
    });
    expect(
      GitDiffTabSchema.parse({
        ...shared,
        source: { kind: 'status', area: 'staged', path: 'file.ts' },
      }),
    ).not.toHaveProperty('dirtyDraftContent');
  });

  test('validates Git history count requests and immutable snapshot results', () => {
    const current = {
      fullName: 'refs/heads/main',
      name: 'main',
      kind: 'local' as const,
      revision: '0123456789abcdef',
    };
    const scope = {
      mode: 'auto' as const,
      current,
      upstream: null,
      base: null,
      comparison: null,
      heads: [current],
      refsDigest: null,
    };
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'git-history-count',
        method: 'git.historyCount',
        params: { workspaceId: 'workspace-1', scope },
      }).success,
    ).toBeTrue();
    expect(
      GitHistoryCountResultSchema.parse({
        snapshotScope: scope,
        count: 12_345,
      }),
    ).toEqual({ snapshotScope: scope, count: 12_345 });
    expect(
      GitHistoryCountResultSchema.safeParse({
        snapshotScope: scope,
        count: -1,
      }).success,
    ).toBeFalse();
  });

  test('binds bounded Git history filters and author options to one snapshot', () => {
    const current = {
      fullName: 'refs/heads/feature',
      name: 'feature',
      kind: 'local' as const,
      revision: '0123456789abcdef',
    };
    const comparison = {
      fullName: 'refs/heads/main',
      name: 'main',
      kind: 'local' as const,
      revision: 'fedcba9876543210',
    };
    const scope = {
      mode: 'comparison' as const,
      current,
      upstream: null,
      base: null,
      comparison,
      heads: [current, comparison],
      refsDigest: null,
    };
    const input = GitHistoryInputSchema.parse({
      workspaceId: 'workspace-1',
      scope,
      filter: {
        query: 'feature',
        authorEmails: ['author@example.invalid'],
        after: '2026-01-01T00:00:00.000Z',
        before: '2026-02-01T00:00:00.000Z',
      },
    });
    expect(input.filter.query).toBe('feature');
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'git-history',
        method: 'git.history',
        params: input,
      }).success,
    ).toBeTrue();
    expect(
      GitHistoryInputSchema.safeParse({
        workspaceId: 'workspace-1',
        scope,
        filter: {
          query: '',
          authorEmails: [],
          after: '2026-02-01T00:00:00.000Z',
          before: '2026-01-01T00:00:00.000Z',
        },
      }).success,
    ).toBeFalse();
    expect(
      GitHistoryAuthorsResultSchema.parse({
        snapshotScope: scope,
        authors: [{ name: 'Author', email: 'author@example.invalid', commitCount: 12 }],
        didHitLimit: false,
      }).authors[0]?.commitCount,
    ).toBe(12);
    expect(
      GitHistoryItemSchema.parse({
        id: '0123456789abcdef',
        parentIds: [],
        subject: 'Subject',
        message: 'Subject\n\nBody',
        author: 'Author',
        authorEmail: 'author@example.invalid',
        authoredAt: '2026-01-01T00:00:00.000Z',
        committedAt: '2026-01-01T00:00:00.000Z',
        refs: [],
      }).message,
    ).toBe('Subject\n\nBody');

    const oversizedExistingMessage = `Subject\n\n${'x'.repeat(100_001)}`;
    expect(
      GitHistoryItemSchema.parse({
        id: 'fedcba9876543210',
        parentIds: [],
        subject: 'Subject',
        message: oversizedExistingMessage,
        author: 'Author',
        authorEmail: 'author@example.invalid',
        authoredAt: '2026-01-01T00:00:00.000Z',
        committedAt: '2026-01-01T00:00:00.000Z',
        refs: [],
      }).message.length,
    ).toBe(oversizedExistingMessage.length);
  });

  test('validates lightweight and annotated tag creation requests', () => {
    const lightweight = GitTagCreateInputSchema.parse({
      workspaceId: 'workspace-1',
      name: 'v1.0.0',
      commit: '0123456789abcdef',
    });
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'git-create-tag',
        method: 'git.createTag',
        params: lightweight,
      }).success,
    ).toBeTrue();
    expect(
      GitTagCreateInputSchema.parse({
        workspaceId: 'workspace-1',
        name: 'release',
        commit: '0123456789abcdef',
        message: 'Release build',
      }).message,
    ).toBe('Release build');
    expect(
      GitTagCreateInputSchema.safeParse({
        workspaceId: 'workspace-1',
        name: '-invalid',
        commit: '0123456789abcdef',
      }).success,
    ).toBeFalse();
    expect(
      GitTagCreateInputSchema.safeParse({
        workspaceId: 'workspace-1',
        name: 'release',
        commit: '0123456789abcdef',
        message: '   ',
      }).success,
    ).toBeFalse();
  });

  test('accepts Project add modes and discriminated results', () => {
    for (const mode of ['detect', 'initialize-git', 'folder']) {
      expect(
        RuntimeRequestSchema.safeParse({
          kind: 'request',
          id: `add-${mode}`,
          method: 'project.add',
          params: { path: '/project', mode },
        }).success,
      ).toBeTrue();
    }

    expect(
      ProjectAddResultSchema.safeParse({
        status: 'confirmation-required',
        path: '/project',
      }).success,
    ).toBeTrue();
    expect(
      ProjectAddResultSchema.safeParse({
        status: 'added',
        project: {
          project: {
            id: 'project-1',
            name: 'project',
            rootPath: '/project',
            vcs: 'none',
            createdAt: '2026-01-01T00:00:00.000Z',
            updatedAt: '2026-01-01T00:00:00.000Z',
          },
          workspaces: [
            {
              id: 'workspace-1',
              projectId: 'project-1',
              path: '/project',
              branch: null,
              head: null,
              isMainWorktree: true,
              availability: 'available',
            },
          ],
        },
      }).success,
    ).toBeTrue();
  });

  test('rejects malformed Project add inputs and results', () => {
    for (const params of [
      { path: '', mode: 'detect' },
      { path: '/project' },
      { path: '/project', mode: 'unknown' },
    ]) {
      expect(
        RuntimeRequestSchema.safeParse({
          kind: 'request',
          id: 'invalid-add',
          method: 'project.add',
          params,
        }).success,
      ).toBeFalse();
    }
    expect(
      ProjectAddResultSchema.safeParse({ status: 'added', project: null }).success,
    ).toBeFalse();
    expect(
      ProjectAddResultSchema.safeParse({
        status: 'confirmation-required',
        path: '',
      }).success,
    ).toBeFalse();
  });

  test('accepts safe Git clone transports and parent directories', () => {
    for (const remoteUrl of [
      'https://github.com/openai/codex.git',
      'ssh://git@github.com/openai/codex.git',
      'git://github.com/openai/codex.git',
      'file:///tmp/codex.git',
      'git@github.com:openai/codex.git',
      'github.com:openai/codex.git',
      'git@[2001:db8::1]:openai/codex.git',
    ]) {
      expect(
        ProjectCloneInputSchema.safeParse({
          operationId,
          remoteUrl,
          parentPath: '/tmp',
        }).success,
      ).toBeTrue();
      expect(parseProjectCloneRemoteUrl(remoteUrl)?.directoryName).toBe('codex');
    }
    expect(
      ProjectCloneInputSchema.safeParse({
        operationId,
        remoteUrl: 'https://github.com/openai/codex.git',
        parentPath: '~/Developer',
      }).success,
    ).toBeTrue();
  });

  test('rejects Git helper, option, embedded password, and relative clone inputs', () => {
    for (const remoteUrl of [
      'ext::sh -c exploit',
      'hg::https://example.com/repository',
      '--upload-pack=malicious',
      'https://user:secret@example.com/repository.git',
      'ftp://example.com/repository.git',
      'https://github.com/',
      'https://github.com/acme/bad%ZZ.git',
      'https://github.com/acme/CON.git',
      'https://github.com/acme/trailing-dot..git',
    ]) {
      expect(
        ProjectCloneInputSchema.safeParse({
          operationId,
          remoteUrl,
          parentPath: '/tmp',
        }).success,
      ).toBeFalse();
    }
    expect(
      ProjectCloneInputSchema.safeParse({
        operationId,
        remoteUrl: 'https://example.com/repository.git',
        parentPath: 'relative',
      }).success,
    ).toBeFalse();
    expect(
      ProjectCloneInputSchema.safeParse({
        operationId: 'not-an-operation-id',
        remoteUrl: 'https://example.com/repository.git',
        parentPath: '/tmp',
      }).success,
    ).toBeFalse();
  });

  test('accepts Project creation inputs and rejects unsafe directory names', () => {
    expect(
      ProjectCreateInputSchema.safeParse({
        name: 'new-project',
        parentPath: '/tmp',
      }).success,
    ).toBeTrue();
    expect(
      ProjectCreateInputSchema.safeParse({
        name: 'new-project',
        parentPath: '~/Developer',
      }).success,
    ).toBeTrue();
    for (const name of [
      '',
      '.',
      '..',
      'nested/project',
      'nested\\project',
      'bad\0name',
      'bad:name',
      'bad*name',
      'trailing.',
      'trailing ',
      'CON',
      'nul.txt',
      'COM1',
      'LPT9.log',
    ]) {
      expect(ProjectCreateInputSchema.safeParse({ name, parentPath: '/tmp' }).success).toBeFalse();
    }
    expect(
      ProjectCreateInputSchema.safeParse({
        name: 'project',
        parentPath: 'relative',
      }).success,
    ).toBeFalse();
  });

  test('validates correlated bounded clone progress events', () => {
    expect(
      ProjectCloneProgressEventSchema.safeParse({
        type: 'project.clone.progress',
        operationId,
        phase: 'receiving-objects',
        percent: 42,
      }).success,
    ).toBeTrue();
    expect(
      ProjectCloneProgressEventSchema.safeParse({
        type: 'project.clone.progress',
        operationId,
        phase: 'Receiving objects',
        percent: 42,
      }).success,
    ).toBeFalse();
    expect(
      RuntimeWireMessageSchema.safeParse({
        kind: 'event',
        sequence: 1,
        runtimeInstanceId: 'runtime-1',
        event: {
          type: 'project.clone.progress',
          operationId,
          phase: 'finalizing',
          percent: 100,
        },
      }).success,
    ).toBeTrue();
    for (const percent of [-1, 101, 1.5]) {
      expect(
        ProjectCloneProgressEventSchema.safeParse({
          type: 'project.clone.progress',
          operationId,
          phase: 'cloning',
          percent,
        }).success,
      ).toBeFalse();
    }
  });

  test('does not expose deferred Provider Chat methods', () => {
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: '1',
        method: 'session.start',
        params: {},
      }).success,
    ).toBeFalse();
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: '2',
        method: 'codex.thread.read',
        params: { threadId: 'thread-1' },
      }).success,
    ).toBeFalse();
  });

  test('accepts known and future placeholder tab kinds', () => {
    const base = {
      id: 'tab-1',
      title: 'Tab',
      status: 'placeholder',
      createdAt: '2026-01-01T00:00:00.000Z',
    };
    expect(PlaceholderTabSchema.parse({ ...base, kind: 'chat' }).kind).toBe('chat');
    expect(PlaceholderTabSchema.parse({ ...base, kind: 'future-resource' }).kind).toBe(
      'future-resource',
    );
  });

  test('requires file explorer ignore state on directory entries', () => {
    expect(
      DirectoryEntrySchema.safeParse({
        name: 'dist',
        relativePath: 'dist',
        kind: 'directory',
        ignored: true,
      }).success,
    ).toBeTrue();
    expect(
      DirectoryEntrySchema.safeParse({
        name: 'dist',
        relativePath: 'dist',
        kind: 'directory',
      }).success,
    ).toBeFalse();
  });

  test('bounds file search requests and results', () => {
    const input = FileSearchInputSchema.parse({
      workspaceId: 'workspace-1',
      query: ' app ',
      limit: 12,
    });
    expect(String(input.workspaceId)).toBe('workspace-1');
    expect(input.query).toBe('app');
    expect(input.limit).toBe(12);
    expect(
      FileSearchInputSchema.safeParse({ workspaceId: 'workspace-1', query: '', limit: 12 }).success,
    ).toBeFalse();
    expect(
      FileSearchInputSchema.safeParse({ workspaceId: 'workspace-1', query: 'app', limit: 51 })
        .success,
    ).toBeFalse();
    expect(FileSearchResultSchema.parse({ matches: ['src/app.ts'], incomplete: false })).toEqual({
      matches: ['src/app.ts'],
      incomplete: false,
    });
  });

  test('validates recoverable snapshots', () => {
    const workspaceSession = {
      schemaVersion: 1,
      workspaceId: 'workspace-1',
      tabs: [],
      activeTabId: null,
      tabGroups: [{ id: 'workspace-1:root', tabIds: [], activeTabId: null }],
      mainLayout: { kind: 'leaf', groupId: 'workspace-1:root' },
      focusedGroupId: 'workspace-1:root',
      sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
      updatedAt: '2026-01-01T00:00:00.000Z',
    };
    expect(WorkspaceSessionSchema.safeParse(workspaceSession).success).toBeTrue();
    expect(WorkspaceSessionSchema.parse(workspaceSession).tabGroups[0]?.previewTabId).toBeNull();
    expect(
      WorkspaceSessionSchema.safeParse({
        ...workspaceSession,
        tabs: [
          {
            id: 'terminal-1',
            kind: 'terminal',
            title: 'Terminal',
            customTitle: null,
            createdAt: '2026-01-01T00:00:00.000Z',
            activePaneId: 'pane-1',
            layout: { kind: 'leaf', paneId: 'pane-1' },
            panes: [
              {
                id: 'pane-1',
                target: { kind: 'local' },
                cwd: { kind: 'workspace' },
                createdAt: '2026-01-01T00:00:00.000Z',
              },
            ],
          },
        ],
        activeTabId: 'terminal-1',
        tabGroups: [
          {
            id: 'workspace-1:root',
            tabIds: ['terminal-1'],
            activeTabId: 'terminal-1',
            previewTabId: 'terminal-1',
          },
        ],
      }).success,
    ).toBeFalse();
    expect(
      WorkspaceSessionSchema.safeParse({
        ...workspaceSession,
        tabs: [
          {
            id: 'subagent-1',
            kind: 'subagent',
            title: 'Child task',
            status: 'ready',
            workspaceId: 'workspace-1',
            parentThreadId: 'thread-1',
            agentId: 'agent-1',
            createdAt: '2026-01-01T00:00:00.000Z',
          },
        ],
        activeTabId: 'subagent-1',
        tabGroups: [
          {
            id: 'workspace-1:root',
            tabIds: ['subagent-1'],
            activeTabId: 'subagent-1',
            previewTabId: 'subagent-1',
          },
        ],
      }).success,
    ).toBeTrue();
    expect(
      WorkspaceSessionSchema.safeParse({
        ...workspaceSession,
        tabs: [
          {
            id: 'obsolete-subagent-1',
            kind: 'provider-agent',
            title: 'Child task',
            status: 'ready',
            workspaceId: 'workspace-1',
            parentThreadId: 'thread-1',
            agentId: 'agent-1',
            createdAt: '2026-01-01T00:00:00.000Z',
          },
        ],
        activeTabId: 'obsolete-subagent-1',
        tabGroups: [
          {
            id: 'workspace-1:root',
            tabIds: ['obsolete-subagent-1'],
            activeTabId: 'obsolete-subagent-1',
            previewTabId: null,
          },
        ],
      }).success,
    ).toBeFalse();
    const legacyBrowserHistory = WorkspaceSessionSchema.parse({
      ...workspaceSession,
      browser: { pendingReferences: [], recentUrls: ['https://example.com/'] },
    });
    expect(legacyBrowserHistory.browser.recentEntries).toEqual([{ url: 'https://example.com/' }]);
    const legacySourceControl = WorkspaceSessionSchema.parse({
      ...workspaceSession,
      sidebar: {
        ...workspaceSession.sidebar,
        sourceControl: {
          viewMode: 'tree',
          collapsedSections: ['commits', 'branches', 'remotes'],
          targetBranch: null,
          expandedBranchPaths: [],
        },
      },
    });
    expect(legacySourceControl.sidebar.sourceControl.collapsedChangeAreas).toEqual([]);
    expect(legacySourceControl.sidebar.sourceControl.collapsedBranchPaths).toEqual([]);
    expect(legacySourceControl.sidebar.sourceControl.historyViewMode).toBe('tree');
    expect(legacySourceControl.sidebar.sourceControl.sectionHeights).toEqual({
      commits: null,
      branches: null,
      remotes: null,
    });
    expect(
      WorkspaceSessionSchema.safeParse({
        ...legacySourceControl,
        sidebar: {
          ...legacySourceControl.sidebar,
          sourceControl: { ...legacySourceControl.sidebar.sourceControl, historyViewMode: 'list' },
        },
      }).success,
    ).toBeTrue();
    expect(
      WorkspaceSessionSchema.safeParse({
        ...legacySourceControl,
        sidebar: {
          ...legacySourceControl.sidebar,
          sourceControl: { ...legacySourceControl.sidebar.sourceControl, historyViewMode: 'grid' },
        },
      }).success,
    ).toBeFalse();
    expect(
      WorkspaceSessionSchema.safeParse({
        ...legacySourceControl,
        sidebar: {
          ...legacySourceControl.sidebar,
          sourceControl: {
            ...legacySourceControl.sidebar.sourceControl,
            sectionHeights: { commits: 159, branches: null, remotes: null },
          },
        },
      }).success,
    ).toBeFalse();
    expect(
      WorkspaceSessionSchema.safeParse({
        ...workspaceSession,
        sidebar: { ...workspaceSession.sidebar, width: 900 },
      }).success,
    ).toBeTrue();
    expect(
      WorkspaceSessionSchema.safeParse({
        ...workspaceSession,
        sidebar: { ...workspaceSession.sidebar, width: 239 },
      }).success,
    ).toBeFalse();
    expect(
      ApplicationSessionSchema.safeParse({
        schemaVersion: 1,
        currentProjectId: null,
        currentWorkspaceId: null,
        currentView: 'standalone-chat',
        standaloneChatStatus: 'placeholder',
        updatedAt: '2026-01-01T00:00:00.000Z',
      }).success,
    ).toBeTrue();
  });

  test('preserves Provider model defaults, reasoning efforts, and service tiers', () => {
    expect(
      ProviderModelSchema.parse({
        id: 'gpt-5',
        name: 'GPT-5',
        isDefault: true,
        supported: 'ignored',
        reasoningEfforts: ['low', 'high'],
        defaultReasoningEffort: 'high',
        serviceTiers: ['fast'],
        defaultServiceTier: 'default',
      }),
    ).toMatchObject({
      isDefault: true,
      reasoningEfforts: ['low', 'high'],
      defaultReasoningEffort: 'high',
      serviceTiers: ['fast'],
      defaultServiceTier: 'default',
      availability: 'available',
    });
  });

  test('limits Renderer-visible Provider authentication metadata to presentation fields', () => {
    expect(
      ProviderAuthSchema.parse({
        status: 'authenticated',
        account: 'developer@example.com',
        label: 'ChatGPT Pro 5x Subscription',
        token: 'not-forwarded',
      }),
    ).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'ChatGPT Pro 5x Subscription',
    });
    expect(
      ProviderAuthSchema.safeParse({ status: 'authenticated', account: 'x'.repeat(321) }).success,
    ).toBeFalse();
    expect(ProviderAuthSchema.parse({ status: 'not_required' })).toEqual({
      status: 'not_required',
    });
  });

  test('keeps managed Provider account credentials out of Renderer-safe state', () => {
    const parsed = ProviderAccountStateSchema.parse({
      providerInstanceId: 'codex',
      provider: 'codex',
      activeAccountId: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
      systemDefault: { authStatus: 'unknown' },
      accounts: [
        {
          accountId: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
          providerInstanceId: 'codex',
          provider: 'codex',
          email: 'person@example.com',
          authStatus: 'authenticated',
          createdAt: '2026-09-26T00:00:00.000Z',
          updatedAt: '2026-09-26T00:00:00.000Z',
          lastAuthenticatedAt: '2026-09-26T00:00:00.000Z',
          authPath: '/secret/path',
          token: 'secret',
        },
      ],
    });
    expect(parsed.accounts[0]).not.toHaveProperty('authPath');
    expect(parsed.accounts[0]).not.toHaveProperty('token');
    expect(parsed.systemDefault).toEqual({
      authStatus: 'unknown',
      email: null,
      label: null,
    });
  });

  test('models managed Provider login cancellation and timeout as expected results', () => {
    expect(ProviderAccountLoginResultSchema.parse({ status: 'cancelled' })).toEqual({
      status: 'cancelled',
    });
    expect(ProviderAccountLoginResultSchema.parse({ status: 'timed_out' })).toEqual({
      status: 'timed_out',
    });
  });

  test('validates Renderer-safe account usage snapshots and refresh targets', () => {
    expect(
      ProviderAccountUsageSnapshotSchema.parse({
        providerInstanceId: 'codex',
        accountId: null,
        provider: 'codex',
        status: 'ok',
        session: {
          usedPercent: 42,
          windowMinutes: 300,
          resetsAt: '2026-09-29T05:00:00.000Z',
        },
        weekly: null,
        updatedAt: '2026-09-29T00:00:00.000Z',
        error: null,
      }),
    ).toMatchObject({ planType: null, resetCredits: null });
    expect(
      ProviderAccountUsageRefreshInputSchema.safeParse({
        accountId: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
      }).success,
    ).toBeFalse();
    expect(
      ProviderAccountUsageRefreshInputSchema.safeParse({
        providerInstanceId: 'codex',
        accountId: null,
      }).success,
    ).toBeTrue();
    const snapshot = ProviderAccountUsageSnapshotSchema.parse({
      providerInstanceId: 'codex',
      accountId: null,
      provider: 'codex',
      status: 'ok',
      session: null,
      weekly: null,
      resetCredits: {
        availableCount: 1,
        nextExpiresAt: '2026-10-01T00:00:00.000Z',
        availableCredits: [
          {
            grantedAt: '2026-09-01T00:00:00.000Z',
            expiresAt: '2026-10-01T00:00:00.000Z',
          },
        ],
        offerRevision: 'offer-revision',
      },
      updatedAt: '2026-09-29T00:00:00.000Z',
      error: null,
    });
    expect(
      CodexResetCreditConsumeInputSchema.parse({
        providerInstanceId: 'codex',
        accountId: null,
        offerRevision: 'offer-revision',
      }),
    ).toMatchObject({ accountId: null });
    expect(
      CodexResetCreditConsumeResultSchema.parse({
        status: 'completed',
        outcome: 'reset',
        snapshot,
      }),
    ).toMatchObject({ status: 'completed', outcome: 'reset' });
  });

  test('keeps Provider-native operations separate from generic settings requests', () => {
    expect(
      ProviderCapabilitiesSchema.safeParse({
        provider: 'codex',
        resume: true,
        features: ['thread.read'],
      }).success,
    ).toBeTrue();
    for (const provider of ['codex', 'claude', 'opencode', 'pi'] as const)
      expect(
        ProviderCapabilitiesSchema.safeParse({
          provider,
          resume: true,
          features: ['session.compact'],
        }).success,
      ).toBeTrue();
    expect(
      ProviderResumeCursorSchema.parse({
        provider: 'pi',
        sessionId: 'pi-1',
        sessionFile: '/tmp/pi.jsonl',
      }).provider,
    ).toBe('pi');
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'invalid-provider-url',
        method: 'provider.update',
        params: { patch: { instanceId: 'opencode', serverUrl: 'not-a-url' } },
      }).success,
    ).toBeFalse();
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'maintenance-command',
        method: 'provider.maintenance.prepare',
        params: {
          input: {
            instanceId: 'codex',
            action: 'update',
            methodId: 'npm-global',
            command: 'sh',
          },
        },
      }).success,
    ).toBeFalse();
  });

  test('rejects removed history rollback and turn file actions', () => {
    for (const action of ['revert.preview', 'revert.execute']) {
      expect(
        RuntimeRequestSchema.safeParse({
          kind: 'request',
          id: 'history-rollback',
          method: 'chat.action',
          params: {
            threadId: 'thread',
            input: { action, messageId: 'message', basedOnSequence: 1 },
          },
        }).success,
      ).toBeFalse();
    }
    for (const method of [
      'codex.thread.revert',
      'opencode.session.revert',
      'opencode.session.unrevert',
      'pi.session.navigateTree',
    ]) {
      expect(
        RuntimeRequestSchema.safeParse({
          kind: 'request',
          id: 'native-history-rollback',
          method,
          params: {
            threadId: 'thread',
            beforeTurnId: 'turn',
            messageId: 'message',
            entryId: 'entry',
          },
        }).success,
      ).toBeFalse();
    }
    for (const action of [
      'turn.files',
      'turn.files.retry',
      'turn.files.keep',
      'turn.files.undo.preview',
      'turn.files.undo.execute',
    ]) {
      expect(
        RuntimeRequestSchema.safeParse({
          kind: 'request',
          id: 'file-undo',
          method: 'chat.action',
          params: { threadId: 'thread', input: { action, turnId: 'turn', basedOnSequence: 1 } },
        }).success,
      ).toBeFalse();
    }
  });

  test('treats cancelled commit-message generation as a normal result', () => {
    expect(GenerateCommitMessageResultSchema.parse({ status: 'cancelled' })).toEqual({
      status: 'cancelled',
    });
    expect(
      GenerateCommitMessageResultSchema.parse({
        status: 'completed',
        message: 'Update docs',
      }),
    ).toEqual({
      status: 'completed',
      message: 'Update docs',
    });
  });

  test('validates protocol envelopes', () => {
    expect(RUNTIME_PROTOCOL_VERSION).toBe(2);
    expect(
      RuntimeReadyEventSchema.safeParse({
        type: 'runtime.ready',
        protocolVersion: RUNTIME_PROTOCOL_VERSION,
        runtimeInstanceId: 'runtime-1',
      }).success,
    ).toBeTrue();
    expect(
      RuntimeReadyEventSchema.safeParse({
        type: 'runtime.ready',
        protocolVersion: RUNTIME_PROTOCOL_VERSION + 1,
        runtimeInstanceId: 'runtime-1',
      }).success,
    ).toBeFalse();
    expect(
      RuntimeResponseSchema.safeParse({
        kind: 'response',
        id: '1',
        ok: false,
        error: { code: 'X', message: 'failed', retryable: false },
      }).success,
    ).toBeTrue();
    expect(RuntimeWireMessageSchema.safeParse(new Error('not clone safe')).success).toBeFalse();
  });

  test('keeps external application launch details out of the transport interface', () => {
    expect(
      AvailableExternalApplicationSchema.safeParse({
        id: 'zed',
        label: 'Zed',
        category: 'editor',
        iconDataUrl: null,
      }).success,
    ).toBeTrue();
    expect(
      AvailableExternalApplicationSchema.safeParse({
        id: 'zed',
        label: 'Zed',
        category: 'editor',
        iconDataUrl: null,
        command: '/bin/sh',
      }).success,
    ).toBeFalse();
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'open',
        method: 'files.resolveNativeTarget',
        params: {
          workspaceId: 'workspace-1',
          relativePath: 'src/index.ts',
          purpose: 'open',
        },
      }).success,
    ).toBeTrue();
    expect(
      OpenWithApplicationInputSchema.safeParse({
        workspaceId: 'workspace-1',
        relativePath: 'src/index.ts',
        applicationId: 'zed',
        command: '/bin/sh',
      }).success,
    ).toBeFalse();
  });

  test('rejects agent identities that could be interpreted as argv or control data', () => {
    const parse = (id: string) =>
      TerminalAgentProviderSessionSchema.safeParse({ key: 'session_id', id }).success;
    expect(parse('session-1')).toBeTrue();
    expect(parse('-resume')).toBeFalse();
    expect(parse('   ')).toBeFalse();
    expect(parse('session\ncommand')).toBeFalse();
  });
});

describe('browser keyboard contracts', () => {
  test('accepts only single combinations and rejects malformed modifiers and guest identifiers', () => {
    const step = { key: 'k', modifiers: ['meta'] };
    const policy = {
      recording: false,
      bindings: [{ id: 'tab.new', guest: true, chord: [step] }],
    };
    expect(BrowserShortcutPolicySchema.safeParse(policy).success).toBe(true);
    expect(
      BrowserShortcutPolicySchema.safeParse({
        ...policy,
        bindings: [{ ...policy.bindings[0], chord: [step, step] }],
      }).success,
    ).toBe(false);
    expect(
      BrowserShortcutPolicySchema.safeParse({
        ...policy,
        bindings: [{ ...policy.bindings[0], chord: [{ key: 'k', modifiers: ['invalid'] }] }],
      }).success,
    ).toBe(false);
    expect(
      BrowserShortcutEventSchema.safeParse({
        tabId: 'tab',
        webContentsId: -1,
        input: { key: 'k', metaKey: true, ctrlKey: false, altKey: false, shiftKey: false },
      }).success,
    ).toBe(false);
  });
});
