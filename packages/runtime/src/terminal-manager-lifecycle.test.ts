import { describe, expect, spyOn, test } from 'bun:test';
import { mkdtemp, rm, realpath } from 'node:fs/promises';
import { mkdirSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { TerminalHistoryStore } from './terminal-history.ts';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  ProviderAccountIdSchema,
  RuntimeInstanceIdSchema,
  TerminalPaneIdSchema,
  TerminalSessionIdSchema,
  TerminalSessionSchema,
  TerminalTabIdSchema,
  WorkspaceIdSchema,
  type ProviderInstanceId,
  type WorkspaceSession,
} from '@hearth/contracts';
import type { AgentHookUpdate } from './agent-session-bridge.ts';
import { createWorkspaceSession } from '@hearth/core';
import {
  shouldReplayPriorTerminalHistory,
  shouldRetainInactiveAgentRecovery,
  terminalTitleAfterAgentExit,
  TerminalManager,
  waitForExitOrTimeout,
} from './terminal-manager.ts';
import type { TerminalAgentRecoveryRecord } from './storage.ts';
import type { TerminalSpawnOptions } from './terminal-execution-target.ts';

test.each([
  [false, false],
  [true, false],
  [false, true],
  [true, true],
])(
  'Terminal recovery preserves launch configuration (launcher failure: %s, legacy: %s)',
  async (failLauncher, legacy) => {
    if (process.platform === 'win32') return;
    const directory = await mkdtemp(join(tmpdir(), 'hearth-provider-recovery-isolation-'));
    const previousHome = process.env.HOME;
    const legacyHome = join(directory, 'legacy-home');
    if (legacy) process.env.HOME = legacyHome;
    const workspaceId = WorkspaceIdSchema.parse('workspace-provider-env');
    const tabId = TerminalTabIdSchema.parse('tab-provider-env');
    const paneId = TerminalPaneIdSchema.parse('pane-provider-env');
    const accountId = ProviderAccountIdSchema.parse('11111111-1111-4111-8111-111111111111');
    let record: TerminalAgentRecoveryRecord = {
      workspaceId,
      tabId,
      paneId,
      agentKind: 'claude',
      providerSessionId: 'session-owned',
      cwd: directory,
      config: { CODEX_HOME: '/foreign-codex', CLAUDE_CONFIG_DIR: '/old-claude' },
      ...(legacy
        ? {}
        : {
            metadata: {
              providerInstanceId: 'claude-instance' as ProviderInstanceId,
              providerAccountId: accountId,
            },
          }),
      status: 'live',
      capturedAt: new Date().toISOString(),
      updatedAt: new Date().toISOString(),
    };
    const resolved: unknown[][] = [];
    let spawned: TerminalSpawnOptions | undefined;
    let registeredConfig: unknown;
    let registeredShellConfig: unknown;
    let cleared = false;
    let spawnCount = 0;
    let preparedMcp = 0;
    let releasedMcp = 0;
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-provider-env'),
      {
        getWorkspace: () => ({ id: workspaceId, path: directory, availability: 'available' }),
        getTerminalAgentRecovery: () => record,
        saveTerminalAgentRecovery: (next: TerminalAgentRecoveryRecord) => {
          record = next;
        },
        listWorkspaceSessions: () => [],
      } as never,
      { publish() {} } as never,
      {} as never,
      directory,
      {
        forgetProviderHooks() {},
        prepareProviderHooks() {},
        getConfigurationEnvironment: () => ({ CODEX_HOME: '/foreign-codex' }),
        getLaunchEnvironment: () => ({ CODEX_HOME: '/foreign-codex' }),
        getProviderLaunchEnvironment: () => ({}),
        clearProviderIdentity() {
          cleared = true;
        },
        preserveRecoveryOnEnd() {},
        resolveExecutable: () => (legacy ? '/custom/claude' : undefined),
        register: (input: { config: unknown; shellConfig: unknown }) => {
          registeredConfig = input.config;
          registeredShellConfig = input.shellConfig;
          return undefined;
        },
        unregister() {},
      } as never,
      async (instance, cwd, account, purpose) => {
        await new Promise((resolve) => setTimeout(resolve, 10));
        resolved.push([instance, cwd, account, purpose]);
        return {
          agent: 'claude',
          accountId,
          executable: '/custom/claude',
          args: purpose === 'resume' ? [] : ['--dangerously-skip-permissions'],
          environment: {
            PATH: '/usr/bin',
            HOME: '/instance-home',
            CLAUDE_CONFIG_DIR: '/original-account',
            INSTANCE_TOKEN: 'fake-bound',
          },
        };
      },
      async (_instance, launch) => {
        preparedMcp++;
        let released = false;
        return {
          ...launch,
          args: [...launch.args, '--mcp-fixture'],
          releaseMcp() {
            if (!released) releasedMcp++;
            released = true;
          },
        };
      },
    );
    const internals = manager as unknown as {
      adapters: Map<string, unknown>;
      sessions: Map<string, { session: { state: string } }>;
    };
    internals.adapters.set('local', {
      kind: 'local',
      spawn: async (_input: unknown, _cwd: unknown, options: TerminalSpawnOptions) => {
        spawned = options;
        if (failLauncher && ++spawnCount === 1) throw new Error('fake launcher failure');
        return {
          identity: { pid: 100, creationTime: 1 },
          ownershipScope: { kind: 'windows-job', id: 'job:test' },
          target: { kind: 'local' },
          shellName: 'sh',
          commandMarkers: false,
          resolveCwd: async () => directory,
          inspectClose: async () => ({ requiresConfirmation: false }),
          inspectForeground: async () => ({ kind: 'shell' }),
          onData: () => () => {},
          onExit: () => () => {},
          write() {},
          resize() {},
          pause() {},
          resume() {},
          clear() {},
          releaseAgentLaunch() {},
          signal() {},
          releaseOwnershipHelper() {},
        };
      },
    });
    let sessionId: string | undefined;
    try {
      const created = await manager.create({
        workspaceId,
        tabId,
        paneId,
        target: { kind: 'local' },
        cwd: { kind: 'workspace' },
        cols: 80,
        rows: 24,
      });
      sessionId = created.session.id;
      expect(resolved).toEqual(legacy ? [] : [['claude-instance', directory, accountId, 'resume']]);
      expect(preparedMcp).toBe(legacy ? 0 : 1);
      if (failLauncher) {
        expect(releasedMcp).toBe(legacy ? 0 : 1);
        expect(cleared).toBeTrue();
        expect(spawnCount).toBe(2);
        expect(spawned?.agentLaunch).toBeUndefined();
        expect(created.session.providerInstanceId).toBeUndefined();
        expect(created.session.agent).toBeUndefined();
        expect((internals.sessions.get(sessionId) as any).providerAccount).toBeUndefined();
        expect(record.status).toBe('failed');
        return;
      }
      expect(spawned?.replaceEnvironment).toBe(true);
      if (legacy) {
        expect(spawned?.environment?.HOME).toBe(legacyHome);
        expect(spawned?.environment?.CLAUDE_CONFIG_DIR).toBe('/old-claude');
        expect(spawned?.environment?.CODEX_HOME).toBeUndefined();
      } else {
        expect(spawned?.environment).toEqual({
          PATH: '/usr/bin',
          HOME: '/instance-home',
          CLAUDE_CONFIG_DIR: '/original-account',
          INSTANCE_TOKEN: 'fake-bound',
        });
      }
      expect(spawned?.agentLaunch).toEqual({
        agent: 'claude',
        executable: '/custom/claude',
        args: legacy
          ? ['--resume', 'session-owned']
          : ['--mcp-fixture', '--resume', 'session-owned'],
      });
      const home = legacy ? legacyHome : '/instance-home';
      expect(registeredConfig).toEqual({
        CLAUDE_CONFIG_DIR: legacy ? '/old-claude' : '/original-account',
      });
      expect(registeredShellConfig).toEqual({
        CODEX_HOME: join(home, '.codex'),
        CLAUDE_CONFIG_DIR: legacy ? '/old-claude' : '/original-account',
        OPENCODE_CONFIG_DIR: join(home, '.config', 'opencode'),
        PI_CODING_AGENT_DIR: join(home, '.pi', 'agent'),
      });
      expect(record.metadata?.providerAccountId).toBe(legacy ? undefined : accountId);
    } finally {
      try {
        if (sessionId) internals.sessions.get(sessionId)!.session.state = 'exited';
        await manager.closeAll();
        expect(releasedMcp).toBe(legacy ? 0 : 1);
        await rm(directory, { recursive: true, force: true });
      } finally {
        if (previousHome === undefined) delete process.env.HOME;
        else process.env.HOME = previousHome;
      }
    }
  },
);

describe('Terminal close lifecycle', () => {
  test('does not let an in-flight process audit delete the shutdown checkpoint', async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-recovery-shutdown-'));
    let record: TerminalAgentRecoveryRecord | undefined = {
      workspaceId: 'workspace-1',
      tabId: 'tab-1',
      paneId: 'pane-1',
      agentKind: 'codex',
      providerSessionId: 'conversation-1',
      cwd: directory,
      config: {},
      status: 'live',
      capturedAt: new Date().toISOString(),
      updatedAt: new Date().toISOString(),
    };
    let finishAudit!: (value: { requiresConfirmation: boolean }) => void;
    const inspection = new Promise<{ requiresConfirmation: boolean }>((resolve) => {
      finishAudit = resolve;
    });
    let inspections = 0;
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      {
        getTerminalAgentRecovery: () => record,
        saveTerminalAgentRecovery: (next: TerminalAgentRecoveryRecord) => {
          record = next;
        },
        deleteTerminalAgentRecovery: () => {
          record = undefined;
        },
        listWorkspaceSessions: () => [],
      } as never,
      { publish: () => undefined } as never,
      {} as never,
      directory,
      { preserveRecoveryOnEnd: () => undefined } as never,
      () => {
        throw new Error('No new launch is expected during shutdown.');
      },
    );
    const internals = manager as unknown as {
      sessions: Map<string, unknown>;
      auditAgentRecoveryRecords(): Promise<void>;
    };
    internals.sessions.set('terminal-1', {
      session: {
        id: 'terminal-1',
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        target: { kind: 'local' },
        state: 'running',
      },
      process: {
        inspectClose: () =>
          ++inspections === 1 ? inspection : Promise.resolve({ requiresConfirmation: true }),
      },
    });
    // Simulate successful teardown while the older process inspection is still pending.
    manager.close = async ({ sessionId }) => {
      internals.sessions.clear();
      return { sessionId, state: 'exited', forced: false };
    };
    try {
      const audit = internals.auditAgentRecoveryRecords();
      await manager.shutdownAll();
      expect(record?.status).toBe('quit');
      finishAudit({ requiresConfirmation: false });
      await audit;
      expect(record).toMatchObject({ status: 'quit', providerSessionId: 'conversation-1' });
      await manager.closeAll();
      expect(record?.providerSessionId).toBe('conversation-1');
    } finally {
      finishAudit({ requiresConfirmation: false });
      internals.sessions.clear();
      await manager.closeAll();
      await rm(directory, { recursive: true, force: true });
    }
  });

  test('keeps a Provider launch transient and removes it when the unopened Tab closes', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-provider-terminal');
    let workspaceSession = createWorkspaceSession(workspaceId);
    const historyDirectory = await mkdtemp(join(tmpdir(), 'hearth-provider-terminal-'));
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      {
        getWorkspace: () => ({ id: workspaceId, availability: 'available' }),
        listWorkspaceSessions: () => [],
        deleteTerminalAgentRecovery: () => undefined,
      } as never,
      { publish: () => undefined } as never,
      {} as never,
      historyDirectory,
      {} as never,
      () => {
        throw new Error('The launch should not be resolved before Terminal attach.');
      },
    );
    const tabId = TerminalTabIdSchema.parse('terminal-provider');
    const paneId = TerminalPaneIdSchema.parse('pane-provider');
    try {
      const result = manager.createProviderTab(
        {
          workspaceId,
          tabId,
          paneId,
          targetGroupId: workspaceSession.focusedGroupId,
          providerInstanceId: 'codex' as ProviderInstanceId,
        },
        {
          getWorkspace: () => workspaceSession,
          updateWorkspace: (next: WorkspaceSession) => (workspaceSession = next),
        } as never,
        'Codex',
      );

      expect(result.workspaceSession.tabs[0]).toMatchObject({
        id: tabId,
        title: 'Codex',
        kind: 'terminal',
      });
      expect(
        (manager as unknown as { pendingProviderLaunches: Map<string, unknown> })
          .pendingProviderLaunches.size,
      ).toBe(1);

      await manager.closeTab({ workspaceId, tabId, confirmedRunningProcess: false });
      expect(
        (manager as unknown as { pendingProviderLaunches: Map<string, unknown> })
          .pendingProviderLaunches.size,
      ).toBe(0);
    } finally {
      await manager.closeAll();
      await rm(historyDirectory, { recursive: true, force: true });
    }
  });

  test('finishes a pending Script run when its unopened Tab closes', async () => {
    const historyDirectory = await mkdtemp(join(tmpdir(), 'hearth-script-terminal-close-'));
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      { listWorkspaceSessions: () => [], deleteTerminalAgentRecovery: () => undefined } as never,
      { publish: () => undefined } as never,
      {} as never,
      historyDirectory,
      {} as never,
      () => {
        throw new Error('No launch is expected.');
      },
    );
    const workspaceId = WorkspaceIdSchema.parse('workspace-script-close');
    const tabId = TerminalTabIdSchema.parse('terminal-script-close');
    const paneId = TerminalPaneIdSchema.parse('pane-script-close');
    const finished: string[] = [];
    manager.setScriptLifecycle({
      started: () => undefined,
      finished: (runId) => finished.push(runId),
    });
    manager.registerScriptLaunch({
      workspaceId,
      tabId,
      paneId,
      runId: 'run-script-close',
      command: 'bun run check',
    });
    try {
      await manager.closeTab({ workspaceId, tabId, confirmedRunningProcess: false });
      expect(finished).toEqual(['run-script-close']);
    } finally {
      await manager.closeAll();
      await rm(historyDirectory, { recursive: true, force: true });
    }
  });

  test('clears a pending Script run when Terminal setup fails before spawn', async () => {
    const historyDirectory = await mkdtemp(join(tmpdir(), 'hearth-script-terminal-failure-'));
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      {
        getWorkspace: () => undefined,
        getTerminalAgentRecovery: () => undefined,
        listWorkspaceSessions: () => [],
      } as never,
      { publish: () => undefined } as never,
      {} as never,
      historyDirectory,
      {} as never,
      () => {
        throw new Error('No launch is expected.');
      },
    );
    const workspaceId = WorkspaceIdSchema.parse('workspace-script-failure');
    const tabId = TerminalTabIdSchema.parse('terminal-script-failure');
    const paneId = TerminalPaneIdSchema.parse('pane-script-failure');
    const finished: string[] = [];
    manager.setScriptLifecycle({
      started: () => undefined,
      finished: (runId) => finished.push(runId),
    });
    manager.registerScriptLaunch({
      workspaceId,
      tabId,
      paneId,
      runId: 'run-script-failure',
      command: 'bun run check',
    });
    try {
      await expect(
        manager.create({
          workspaceId,
          tabId,
          paneId,
          target: { kind: 'local' },
          cwd: { kind: 'workspace' },
          cols: 80,
          rows: 24,
        }),
      ).rejects.toThrow('Terminal workspace directory is unavailable.');
      expect(finished).toEqual(['run-script-failure']);
      expect(
        (manager as unknown as { pendingScriptLaunches: Map<string, unknown> })
          .pendingScriptLaunches.size,
      ).toBe(0);
    } finally {
      await manager.closeAll();
      await rm(historyDirectory, { recursive: true, force: true });
    }
  });

  test.each(['.', 'packages/app'])(
    'launches commands in %s and waits for the initial prompt before submission',
    async (workingDirectory) => {
      const directory = await mkdtemp(join(tmpdir(), 'hearth-script-cmd-prompt-'));
      const workspaceId = WorkspaceIdSchema.parse('workspace-script-cmd');
      const tabId = TerminalTabIdSchema.parse('terminal-script-cmd');
      const paneId = TerminalPaneIdSchema.parse('pane-script-cmd');
      mkdirSync(join(directory, 'packages/app'), { recursive: true });
      let spawnedCwd: string | undefined;
      const writes: string[] = [];
      const started: string[] = [];
      const finished: string[] = [];
      let emitData: (data: string) => void = () => undefined;
      const manager = new TerminalManager(
        RuntimeInstanceIdSchema.parse('runtime-test'),
        {
          getWorkspace: () => ({ id: workspaceId, path: directory, availability: 'available' }),
          getTerminalAgentRecovery: () => undefined,
          listWorkspaceSessions: () => [],
        } as never,
        { publish: () => undefined } as never,
        {} as never,
        directory,
        {
          forgetProviderHooks() {},
          prepareProviderHooks() {},
          getConfigurationEnvironment: () => ({}),
          getLaunchEnvironment: () => ({}),
          register: () => undefined,
          unregister: () => undefined,
        } as never,
        () => {
          throw new Error('No Provider launch is expected.');
        },
      );
      const internals = manager as unknown as {
        adapters: Map<
          string,
          { kind: 'local'; spawn(input: unknown, cwd: string): Promise<unknown> }
        >;
        sessions: Map<string, unknown>;
      };
      internals.adapters.set('local', {
        kind: 'local',
        spawn: async (_input, cwd) => {
          spawnedCwd = cwd;
          return {
            identity: { pid: 100, creationTime: 1 },
            ownershipScope: { kind: 'windows-job', id: 'job:test' },
            target: { kind: 'local' },
            shellName: 'cmd.exe',
            commandMarkers: false,
            resolveCwd: async () => directory,
            inspectClose: async () => ({ requiresConfirmation: false }),
            inspectForeground: async () => ({ kind: 'shell' as const }),
            onData: (listener: (data: string) => void) => {
              emitData = listener;
              return () => undefined;
            },
            onExit: () => () => undefined,
            write: (data: string) => writes.push(data),
            resize: () => undefined,
            pause: () => undefined,
            resume: () => undefined,
            clear: () => undefined,
            releaseAgentLaunch: () => undefined,
            signal: () => undefined,
            releaseOwnershipHelper: () => undefined,
          };
        },
      });
      manager.setScriptLifecycle({
        started: (runId) => started.push(runId),
        finished: (runId) => finished.push(runId),
      });
      manager.registerScriptLaunch({
        workspaceId,
        tabId,
        paneId,
        runId: 'run-script-cmd',
        command: 'echo ready',
        workingDirectory,
      });
      try {
        const created = await manager.create({
          workspaceId,
          tabId,
          paneId,
          target: { kind: 'local' },
          cwd: { kind: 'workspace' },
          cols: 80,
          rows: 24,
        });

        expect(spawnedCwd).toBe(await realpath(join(directory, workingDirectory)));
        emitData('\x1b]133;D\x1b\\');
        expect(writes).toEqual([]);
        expect(finished).toEqual([]);

        emitData('\x1b]133;A\x1b\\');
        expect(writes).toEqual(['echo ready\r']);
        expect(started).toEqual(['run-script-cmd']);

        emitData('\x1b]133;D\x1b\\');
        expect(finished).toEqual(['run-script-cmd']);
        await manager.getSnapshot({ sessionId: created.session.id });
      } finally {
        internals.sessions.clear();
        await manager.closeAll();
        await rm(directory, { recursive: true, force: true });
      }
    },
  );

  test('projects Provider CLI panes into the shared Sidebar summary shape', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-provider-summary');
    let workspaceSession = createWorkspaceSession(workspaceId);
    const historyDirectory = await mkdtemp(join(tmpdir(), 'hearth-provider-summary-'));
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      {
        getWorkspace: () => ({ id: workspaceId, availability: 'available' }),
        listWorkspaceSessions: () => [],
      } as never,
      { publish: () => undefined } as never,
      {} as never,
      historyDirectory,
      {} as never,
      () => {
        throw new Error('No launch is expected.');
      },
    );
    const tabId = TerminalTabIdSchema.parse('terminal-summary');
    const paneId = TerminalPaneIdSchema.parse('pane-summary');
    const sessionId = TerminalSessionIdSchema.parse('session-summary');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const completedAt = '2026-01-01T00:02:00.000Z';
    workspaceSession = manager.createProviderTab(
      {
        workspaceId,
        tabId,
        paneId,
        targetGroupId: workspaceSession.focusedGroupId,
        providerInstanceId: 'codex-work' as ProviderInstanceId,
      },
      {
        getWorkspace: () => workspaceSession,
        updateWorkspace: (next: WorkspaceSession) => (workspaceSession = next),
      } as never,
      'Codex Work',
    ).workspaceSession;
    const session = TerminalSessionSchema.parse({
      id: sessionId,
      runtimeInstanceId: 'runtime-test',
      workspaceId,
      tabId,
      paneId,
      target: { kind: 'local' },
      state: 'running',
      cols: 80,
      rows: 24,
      cwd: '/workspace',
      providerInstanceId: 'codex-work',
      createdAt,
      agent: {
        kind: 'codex',
        activity: 'done',
        generation: 2,
        statusSequence: 7,
        updatedAt: completedAt,
        completedAt,
        chatTitle: 'Review changes',
      },
    });
    (manager as unknown as { sessions: Map<string, { session: typeof session }> }).sessions.set(
      sessionId,
      { session },
    );

    expect(manager.listAgentSummaries([workspaceSession])).toEqual([
      expect.objectContaining({
        kind: 'terminal',
        sessionId,
        title: 'Review changes',
        executionLive: true,
        providerKind: 'codex',
        providerInstanceId: 'codex-work',
        activity: 'done',
        completionId: `2:${completedAt}`,
        statusSequence: 7,
      }),
    ]);
    session.agent!.replayed = true;
    expect(manager.listAgentSummaries([workspaceSession])[0]?.executionLive).toBe(false);
    (manager as unknown as { sessions: Map<string, unknown> }).sessions.clear();
    await manager.closeAll();
    await rm(historyDirectory, { recursive: true, force: true });
  });

  test('clears visible Agent activity when status hooks are disabled', async () => {
    const historyDirectory = await mkdtemp(join(tmpdir(), 'hearth-provider-suspended-'));
    const events: unknown[] = [];
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      { listWorkspaceSessions: () => [] } as never,
      { publish: (event: unknown) => events.push(event) } as never,
      {} as never,
      historyDirectory,
      {} as never,
      () => {
        throw new Error('No launch is expected.');
      },
    );
    const session = TerminalSessionSchema.parse({
      id: 'session-suspended',
      runtimeInstanceId: 'runtime-test',
      workspaceId: 'workspace-suspended',
      tabId: 'terminal-suspended',
      paneId: 'pane-suspended',
      target: { kind: 'local' },
      state: 'running',
      cols: 80,
      rows: 24,
      cwd: '/workspace',
      createdAt: '2026-01-01T00:00:00.000Z',
      agent: {
        kind: 'codex',
        activity: 'waiting-input',
        generation: 2,
        statusSequence: 4,
        updatedAt: '2026-01-01T00:01:00.000Z',
      },
    });
    const sessions = (manager as unknown as { sessions: Map<string, { session: typeof session }> })
      .sessions;
    sessions.set(session.id, { session });
    try {
      manager.suspendAgentStatusUpdates();
      expect(sessions.get(session.id)?.session.agent).toMatchObject({
        activity: 'unknown',
        generation: 2,
        statusSequence: 5,
      });
      expect(events).toHaveLength(1);
      expect(events[0]).toMatchObject({
        type: 'terminal.sessionChanged',
        session: { id: session.id, agent: { activity: 'unknown' } },
      });
    } finally {
      sessions.clear();
      await manager.closeAll();
      await rm(historyDirectory, { recursive: true, force: true });
    }
  });

  test('keeps completion and response timestamps stable during transcript enrichment', async () => {
    const historyDirectory = await mkdtemp(join(tmpdir(), 'hearth-provider-completion-'));
    let onAgentUpdate: ((update: AgentHookUpdate) => void) | undefined;
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      { listWorkspaceSessions: () => [] } as never,
      { publish: () => undefined } as never,
      {} as never,
      historyDirectory,
      {
        onUpdate: (listener: (update: AgentHookUpdate) => void) => {
          onAgentUpdate = listener;
        },
      } as never,
      () => {
        throw new Error('No launch is expected.');
      },
    );
    const session = TerminalSessionSchema.parse({
      id: 'session-completion',
      runtimeInstanceId: 'runtime-test',
      workspaceId: 'workspace-completion',
      tabId: 'terminal-completion',
      paneId: 'pane-completion',
      target: { kind: 'local' },
      state: 'running',
      cols: 80,
      rows: 24,
      cwd: '/workspace',
      createdAt: '2026-01-01T00:00:00.000Z',
      agent: {
        kind: 'codex',
        activity: 'working',
        generation: 1,
        statusSequence: 1,
        updatedAt: '2026-01-01T00:01:00.000Z',
      },
    });
    const sessions = (
      manager as unknown as {
        sessions: Map<
          string,
          {
            session: typeof session;
            bridgeToken: string;
            shellName: string;
            process: { commandMarkers: boolean };
          }
        >;
      }
    ).sessions;
    sessions.set(session.id, {
      session,
      bridgeToken: 'bridge-token',
      shellName: 'zsh',
      process: { commandMarkers: true },
    });
    const responseAt = '2026-01-01T00:02:00.000Z';

    onAgentUpdate?.({
      token: 'bridge-token',
      kind: 'codex',
      activity: 'done',
      lastAssistantMessage: 'Done.',
      lastAssistantMessageAt: responseAt,
      ended: false,
    });
    const first = manager.listAgentSummaries([
      createWorkspaceSession(WorkspaceIdSchema.parse('workspace-completion')),
    ])[0];
    onAgentUpdate?.({
      token: 'bridge-token',
      kind: 'codex',
      activity: 'done',
      lastAssistantMessage: 'Done.',
      lastAssistantMessageAt: '2026-01-01T00:03:00.000Z',
      ended: false,
    });
    const enriched = manager.listAgentSummaries([
      createWorkspaceSession(WorkspaceIdSchema.parse('workspace-completion')),
    ])[0];

    expect(first?.completionId).toBeTruthy();
    expect(enriched?.completionId).toBe(first?.completionId);
    expect(first?.lastResponseAt).toBe(responseAt);
    expect(enriched?.lastResponseAt).toBe(responseAt);
    onAgentUpdate?.({
      token: 'bridge-token',
      kind: 'codex',
      activity: 'idle',
      metadataOnly: true,
      modelId: 'updated-model',
      ended: false,
    });
    const metadataOnly = manager.listAgentSummaries([
      createWorkspaceSession(WorkspaceIdSchema.parse('workspace-completion')),
    ])[0];
    expect(metadataOnly?.activity).toBe('done');
    expect(metadataOnly?.modelId).toBe('updated-model');
    expect(metadataOnly?.lastResponseAt).toBe(responseAt);

    onAgentUpdate?.({
      token: 'bridge-token',
      kind: 'codex',
      activity: 'working',
      replayed: true,
      ended: false,
    });
    onAgentUpdate?.({
      token: 'bridge-token',
      kind: 'codex',
      activity: 'idle',
      metadataOnly: true,
      modelId: 'new-model',
      ended: false,
    });
    expect(
      manager.listAgentSummaries([
        createWorkspaceSession(WorkspaceIdSchema.parse('workspace-completion')),
      ])[0]?.executionLive,
    ).toBe(false);
    onAgentUpdate?.({ token: 'bridge-token', kind: 'codex', activity: 'working', ended: false });
    expect(
      manager.listAgentSummaries([
        createWorkspaceSession(WorkspaceIdSchema.parse('workspace-completion')),
      ])[0]?.executionLive,
    ).toBe(true);

    sessions.clear();
    await manager.closeAll();
    await rm(historyDirectory, { recursive: true, force: true });
  });

  test('preserves an early rename through initial identity and clears it on conversation or Provider changes', async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-agent-identity-'));
    let update!: (input: AgentHookUpdate) => void;
    const manager = new TerminalManager(
      RuntimeInstanceIdSchema.parse('runtime-test'),
      { listWorkspaceSessions: () => [] } as never,
      { publish: () => undefined } as never,
      {} as never,
      directory,
      {
        onUpdate: (listener: typeof update) => {
          update = listener;
        },
        resolveSessionTitle: async () => undefined,
      } as never,
      () => {
        throw new Error('Unexpected launch');
      },
    );
    const session = TerminalSessionSchema.parse({
      id: 'identity-session',
      runtimeInstanceId: 'runtime-test',
      workspaceId: 'identity-workspace',
      tabId: 'identity-tab',
      paneId: 'identity-pane',
      target: { kind: 'local' },
      state: 'running',
      cols: 80,
      rows: 24,
      cwd: directory,
      createdAt: new Date(0).toISOString(),
      agent: {
        kind: 'codex',
        activity: 'working',
        generation: 1,
        statusSequence: 1,
        updatedAt: new Date(0).toISOString(),
      },
    });
    const sessions = (
      manager as unknown as {
        sessions: Map<
          string,
          {
            session: typeof session;
            bridgeToken: string;
            shellName: string;
            process: { commandMarkers: boolean };
          }
        >;
      }
    ).sessions;
    sessions.set(session.id, {
      session,
      bridgeToken: 'identity-token',
      shellName: 'zsh',
      process: { commandMarkers: true },
    });
    const workspace = createWorkspaceSession(session.workspaceId);
    try {
      await manager.manageAgent({ sessionId: session.id, action: 'rename', title: 'User title' }, {
        getWorkspace: () => workspace,
      } as never);
      update({
        token: 'identity-token',
        kind: 'codex',
        activity: 'working',
        providerSessionId: 'first',
        ended: false,
      });
      expect(manager.listAgentSummaries([workspace])[0]?.title).toBe('User title');
      update({
        token: 'identity-token',
        kind: 'codex',
        activity: 'working',
        providerSessionId: 'second',
        ended: false,
      });
      expect(sessions.get(session.id)?.session.agent?.customTitle).toBeUndefined();
      await manager.manageAgent(
        {
          sessionId: session.id,
          providerSessionId: 'second',
          action: 'rename',
          title: 'Second title',
        },
        { getWorkspace: () => workspace } as never,
      );
      update({
        token: 'identity-token',
        kind: 'claude',
        activity: 'working',
        providerSessionId: 'second',
        ended: false,
      });
      expect(sessions.get(session.id)?.session.agent?.customTitle).toBeUndefined();
    } finally {
      sessions.clear();
      await manager.closeAll();
      await rm(directory, { recursive: true, force: true });
    }
  });

  test('returns immediately when the process has already exited', async () => {
    const startedAt = performance.now();
    expect(await waitForExitOrTimeout(Promise.resolve(), 2_000)).toBe(true);
    expect(performance.now() - startedAt).toBeLessThan(100);
  });

  test('reports a process that remains alive through the grace period', async () => {
    expect(await waitForExitOrTimeout(new Promise<void>(() => {}), 5)).toBe(false);
  });

  test('retains unfinished recovery points for the next Runtime but not normal inactive sessions', () => {
    expect(shouldRetainInactiveAgentRecovery('failed')).toBeTrue();
    expect(shouldRetainInactiveAgentRecovery('claimed')).toBeTrue();
    expect(shouldRetainInactiveAgentRecovery('live')).toBeFalse();
    expect(shouldRetainInactiveAgentRecovery('quit')).toBeFalse();
  });

  test('lets a Provider-native resume redraw its conversation without replaying prior ANSI', () => {
    expect(shouldReplayPriorTerminalHistory(true, false)).toBeFalse();
    expect(shouldReplayPriorTerminalHistory(true, true)).toBeTrue();
    expect(shouldReplayPriorTerminalHistory(false, false)).toBeTrue();
  });

  test('keeps a shell title and replaces an absent or Provider-owned title after Agent exit', () => {
    expect(terminalTitleAfterAgentExit('zsh in hearth', 'codex', 'zsh', '/work/hearth')).toBe(
      'zsh in hearth',
    );
    expect(terminalTitleAfterAgentExit('Codex', 'codex', 'zsh', '/work/hearth')).toBe(
      'zsh in hearth',
    );
    expect(terminalTitleAfterAgentExit(undefined, 'codex', '/bin/zsh', '/work/hearth')).toBe(
      'zsh in hearth',
    );
  });
});

test('publishes live Terminal output despite another pane failing history eviction', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-terminal-history-failure-'));
  const workspaceId = WorkspaceIdSchema.parse('workspace-history-failure');
  const tabId = TerminalTabIdSchema.parse('tab-history-failure');
  const paneId = TerminalPaneIdSchema.parse('pane-history-failure');
  let emitData: (data: string) => void = () => {};
  const events: Array<{ type: string; data?: string; sequence?: number; byteLength?: number }> = [];
  const manager = new TerminalManager(
    RuntimeInstanceIdSchema.parse('runtime-history-failure'),
    {
      getWorkspace: () => ({ id: workspaceId, path: directory, availability: 'available' }),
      getTerminalAgentRecovery: () => undefined,
      listWorkspaceSessions: () => [],
    } as never,
    { publish: (event: { type: string }) => events.push(event) } as never,
    {} as never,
    directory,
    {
      forgetProviderHooks() {},
      prepareProviderHooks() {},
      getConfigurationEnvironment: () => ({}),
      getLaunchEnvironment: () => ({}),
      register: () => undefined,
      unregister: () => undefined,
    } as never,
    () => {
      throw new Error('No Provider launch expected.');
    },
  );
  const internals = manager as unknown as {
    adapters: Map<string, unknown>;
    sessions: Map<string, { session: { state: string } }>;
    history: TerminalHistoryStore;
  };
  internals.history.close();
  internals.history = new TerminalHistoryStore(directory, { memoryLimitBytes: 8 });
  internals.adapters.set('local', {
    kind: 'local',
    spawn: async () => ({
      identity: { pid: 100, creationTime: 1 },
      ownershipScope: { kind: 'windows-job', id: 'job:history-test' },
      target: { kind: 'local' },
      shellName: 'cmd.exe',
      commandMarkers: false,
      resolveCwd: async () => directory,
      inspectClose: async () => ({ requiresConfirmation: false }),
      inspectForeground: async () => ({ kind: 'shell' }),
      onData: (listener: (data: string) => void) => {
        emitData = listener;
        return () => {};
      },
      onExit: () => () => {},
      write: () => {},
      resize: () => {},
      pause: () => {},
      resume: () => {},
      clear: () => {},
      releaseAgentLaunch: () => {},
      signal: () => {},
      releaseOwnershipHelper: () => {},
    }),
  });
  const report = spyOn(console, 'error').mockImplementation(() => {});
  let createdId: string | undefined;
  const blockedKey = createHash('sha256').update(`${workspaceId}\0blocked-pane`).digest('hex');
  const blockedPath = join(directory, `${blockedKey}.ansi`);
  try {
    const created = await manager.create({
      workspaceId,
      tabId,
      paneId,
      target: { kind: 'local' },
      cwd: { kind: 'workspace' },
      cols: 80,
      rows: 24,
    });
    createdId = created.session.id;
    mkdirSync(blockedPath);
    internals.history.append(workspaceId, 'blocked-pane', '12345678');
    emitData('b');
    emitData('c');
    const snapshot = await manager.getSnapshot({ sessionId: created.session.id });
    expect(snapshot.ansi).toBe('bc');
    expect(snapshot.throughSequence).toBe(1);
    const data = events.filter((event) => event.type === 'terminal.data');
    expect(data.map((event) => event.data).join('')).toBe('bc');
    expect(data.map((event) => event.sequence)).toEqual([1]);
    expect(data[0]?.byteLength).toBe(2);
    expect(report).toHaveBeenCalledTimes(1);
    await rm(blockedPath, { recursive: true });
    internals.history.flush();
    expect(internals.history.read(workspaceId, 'blocked-pane')).toBe('12345678');
    expect(internals.history.read(workspaceId, paneId)).toBe('bc');
  } finally {
    await rm(blockedPath, { recursive: true, force: true });
    if (createdId) internals.sessions.get(createdId)!.session.state = 'exited';
    await manager.closeAll();
    report.mockRestore();
    await rm(directory, { recursive: true, force: true });
  }
});

test('rejects unreadable recovery history before allocating a Terminal process', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-terminal-history-read-failure-'));
  const workspaceId = WorkspaceIdSchema.parse('workspace-unreadable-history');
  const paneId = TerminalPaneIdSchema.parse('pane-unreadable-history');
  const manager = new TerminalManager(
    RuntimeInstanceIdSchema.parse('runtime-unreadable-history'),
    {
      getWorkspace: () => ({ id: workspaceId, path: directory, availability: 'available' }),
      getTerminalAgentRecovery: () => undefined,
      listWorkspaceSessions: () => [],
    } as never,
    { publish: () => {} } as never,
    {} as never,
    directory,
    {} as never,
    () => {
      throw new Error('No Provider launch expected.');
    },
  );
  const spawn = () => {
    throw new Error('Unexpected Terminal allocation.');
  };
  const adapter = { kind: 'local', spawn };
  (manager as unknown as { adapters: Map<string, unknown> }).adapters.set('local', adapter);
  const allocation = spyOn(adapter, 'spawn');
  const key = createHash('sha256').update(`${workspaceId}\0${paneId}`).digest('hex');
  mkdirSync(join(directory, `${key}.ansi`));
  try {
    await expect(
      manager.create({
        workspaceId,
        tabId: TerminalTabIdSchema.parse('tab-unreadable-history'),
        paneId,
        target: { kind: 'local' },
        cwd: { kind: 'workspace' },
        cols: 80,
        rows: 24,
      }),
    ).rejects.toThrow();
    expect(allocation).not.toHaveBeenCalled();
  } finally {
    allocation.mockRestore();
    await rm(join(directory, `${key}.ansi`), { recursive: true });
    await manager.closeAll();
    await rm(directory, { recursive: true, force: true });
  }
});

test('removes account recovery after session cleanup even when history persistence fails', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-account-history-failure-'));
  const workspaceId = WorkspaceIdSchema.parse('workspace-account-history');
  const tabId = TerminalTabIdSchema.parse('tab-account-history');
  const paneId = TerminalPaneIdSchema.parse('pane-account-history');
  const instanceId = 'provider-account-history' as ProviderInstanceId;
  const accountId = ProviderAccountIdSchema.parse('00000000-0000-4000-8000-000000000001');
  let recoveryPresent = true;
  let modelDisposed = false;
  let bridgeUnregistered = false;
  const manager = new TerminalManager(
    RuntimeInstanceIdSchema.parse('runtime-account-history'),
    {
      listWorkspaceSessions: () => [],
      deleteTerminalAgentRecovery: (workspace: string, tab: string, pane: string) => {
        expect([workspace, tab, pane]).toEqual([workspaceId, tabId, paneId]);
        recoveryPresent = false;
      },
    } as never,
    { publish: () => {} } as never,
    {} as never,
    directory,
    { forgetProviderHooks() {}, unregister: () => (bridgeUnregistered = true) } as never,
    () => {
      throw new Error('No Provider launch expected.');
    },
  );
  const internals = manager as unknown as {
    sessions: Map<string, unknown>;
    sessionsByPane: Map<string, string>;
    history: TerminalHistoryStore;
  };
  const sessionId = 'session-account-history';
  const paneKey = `${workspaceId}\0${tabId}\0${paneId}`;
  internals.sessions.set(sessionId, {
    session: { id: sessionId, workspaceId, tabId, paneId, state: 'exited' },
    providerAccount: { instanceId, accountId },
    disposeData: () => {},
    disposeExit: () => {},
    disposeTitle: () => {},
    model: { dispose: () => (modelDisposed = true) },
    process: { releaseOwnershipHelper: () => {} },
  });
  internals.sessionsByPane.set(paneKey, sessionId);
  internals.history.setActive(workspaceId, paneId, true);
  internals.history.append(workspaceId, paneId, 'retained pending output');
  const key = createHash('sha256').update(`${workspaceId}\0${paneId}`).digest('hex');
  const blockedPath = join(directory, `${key}.ansi`);
  mkdirSync(blockedPath);
  const report = spyOn(console, 'error').mockImplementation(() => {});
  try {
    await manager.closeProviderAccount(instanceId, accountId);
    expect(recoveryPresent).toBeFalse();
    expect(modelDisposed).toBeTrue();
    expect(bridgeUnregistered).toBeTrue();
    expect(internals.sessions.size).toBe(0);
    expect(internals.sessionsByPane.has(paneKey)).toBeFalse();
    expect(report).toHaveBeenCalledTimes(1);
    await rm(blockedPath, { recursive: true });
    expect(internals.history.read(workspaceId, paneId)).toBe('retained pending output');
    internals.history.flush();
    const restored = new TerminalHistoryStore(directory);
    try {
      expect(restored.read(workspaceId, paneId)).toBe('retained pending output');
    } finally {
      restored.close();
    }
  } finally {
    await rm(blockedPath, { recursive: true, force: true });
    await manager.closeAll();
    report.mockRestore();
    await rm(directory, { recursive: true, force: true });
  }
});
