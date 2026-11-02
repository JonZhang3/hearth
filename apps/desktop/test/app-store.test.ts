import { afterEach, describe, expect, test } from 'bun:test';
import { useSshWorkspaceState } from '../src/renderer/store/ssh-workspace-state';
import {
  ChatMessageSchema,
  ChatQueuedMessageSchema,
  WorkspaceAgentSummarySchema,
  ScriptRunSchema,
  ScriptRunsChangedEventSchema,
} from '@hearth/contracts';
import type {
  ApplicationSession,
  BrowserTab,
  ChatAgentDescriptor,
  ChatMessageId,
  ChatTab,
  ChatThreadSnapshot,
  FileDiskBaseline,
  FileTab,
  GitDiffTab,
  ProjectWithWorkspaces,
  ProviderChangedEvent,
  ProviderInstanceId,
  ProviderSettingsEntry,
  RuntimeMode,
  TerminalSession,
  ThreadId,
  WorkspaceAgentSummary,
  WorkspaceId,
  WorkspaceSession,
} from '@hearth/contracts';
import {
  normalizeWorkspaceSession,
  createTerminalTab,
  createWorkspaceSession,
  insertWorkspacePreviewTab,
  insertWorkspaceTab,
  moveWorkspaceTab,
  removeWorkspaceTabFromSession,
} from '@hearth/core';

import {
  hasOperationalCommitMessageModel,
  readLanguagePreference,
  resolveLanguagePreference,
  isAgentPaneVisible,
  selectWorkspaceBrowserReferences,
  useAppStore,
  isChatComposerSubmitting,
} from '../src/renderer/store/app-store';
import {
  useAgentNavigation,
  type WorkspaceAgentNavigation,
} from '../src/renderer/store/agent-navigation';

const WORKSPACE_ID = 'workspace-files' as WorkspaceId;
const BASELINE: FileDiskBaseline = { kind: 'existing', mtime: 1, size: 4, etag: '1-4' };
const NEXT_BASELINE: FileDiskBaseline = { kind: 'existing', mtime: 2, size: 8, etag: '2-8' };
const CHAT_THREAD_ID = 'thread-chat-store' as ThreadId;

describe('Workspace selection during SSH authentication', () => {
  test('clears the pending selection after host authentication fails', async () => {
    const previous = useAppStore.getState();
    const project = terminalProject();
    const workspace = project.workspaces[0]!;
    useAppStore.setState({
      application: { ...previous.application!, currentWorkspaceId: null, currentView: 'workspace' },
      workspaceSession: undefined,
      workspaceSessions: {},
      loadWorkspaceProviders: async () => {
        expect(useAppStore.getState().selectingWorkspaceId).toBe(workspace.id);
        throw new Error('SSH authentication failed');
      },
    });
    try {
      await expect(useAppStore.getState().selectWorkspace(workspace)).rejects.toThrow(
        'SSH authentication failed',
      );
      expect(useAppStore.getState().selectingWorkspaceId).toBeUndefined();
    } finally {
      useAppStore.setState(previous);
    }
  });

  test('returning to the current local Workspace cancels a pending remote selection', async () => {
    const previous = useAppStore.getState();
    const project = terminalProject();
    const local = project.workspaces[0]!;
    const remote = { ...local, id: 'pending-remote-selection' as WorkspaceId };
    let finish!: () => void;
    const authentication = new Promise<void>((resolve) => {
      finish = resolve;
    });
    useAppStore.setState({
      application: {
        ...previous.application!,
        currentWorkspaceId: local.id,
        currentView: 'workspace',
      },
      workspaceSession: createWorkspaceSession(local.id),
      loadWorkspaceProviders: () => authentication,
    });
    try {
      const selecting = useAppStore.getState().selectWorkspace(remote);
      await new Promise((resolve) => setTimeout(resolve, 0));
      expect(useAppStore.getState().selectingWorkspaceId).toBe(remote.id);
      await useAppStore.getState().selectWorkspace(local);
      expect(useAppStore.getState().selectingWorkspaceId).toBeUndefined();
      finish();
      await selecting;
      expect(useAppStore.getState().application?.currentWorkspaceId).toBe(local.id);
    } finally {
      finish();
      useAppStore.setState(previous);
    }
  });
});

describe('Workspace Browser reference selector', () => {
  test('keeps unmatched and missing Workspace snapshots referentially stable', () => {
    const missingFirst = selectWorkspaceBrowserReferences({}, WORKSPACE_ID);
    const missingSecond = selectWorkspaceBrowserReferences({}, WORKSPACE_ID);
    const otherWorkspace = {
      ...chatSession().session,
      workspaceId: 'workspace-other' as WorkspaceId,
      browser: { pendingReferences: [], recentEntries: [] },
    };

    expect(missingFirst).toBe(missingSecond);
    expect(
      selectWorkspaceBrowserReferences({ workspaceSession: otherWorkspace }, WORKSPACE_ID),
    ).toBe(missingFirst);
  });

  test('returns the active Workspace Browser reference array without copying it', () => {
    const pendingReferences = [
      {
        id: 'reference-1',
        url: 'https://example.com',
        selector: '#content',
        tagName: 'main',
        text: 'Content',
        createdAt: new Date(0).toISOString(),
      },
    ];
    const session = {
      ...chatSession().session,
      browser: { pendingReferences, recentEntries: [] },
    };

    expect(selectWorkspaceBrowserReferences({ workspaceSession: session }, WORKSPACE_ID)).toBe(
      pendingReferences,
    );
  });
});

describe('Workspace Sidebar updates', () => {
  test('reactivates a device tab after switching to either fixed Sidebar tool', async () => {
    const previousWindow = globalThis.window;
    const previousState = useAppStore.getState();
    const deviceTab = {
      id: 'simulator-sidebar',
      kind: 'simulator' as const,
      title: 'Devices',
      status: 'ready' as const,
      workspaceId: WORKSPACE_ID,
      threadId: CHAT_THREAD_ID,
      createdAt: new Date(0).toISOString(),
    };
    const session = moveWorkspaceTab(
      insertWorkspaceTab(createWorkspaceSession(WORKSPACE_ID), deviceTab),
      deviceTab.id,
      { kind: 'sidebar' },
    );
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { updateWorkspaceSession: async (next: WorkspaceSession) => next } },
    });
    try {
      useAppStore.setState({ workspaceSession: session, workspaceAgentSummaries: [] });
      for (const tool of ['file-explorer', 'source-control'] as const) {
        await useAppStore.getState().setWorkspaceSidebarTool(tool);
        expect(useAppStore.getState().workspaceSession?.sidebar.activeTabId).toBeNull();
        expect(useAppStore.getState().workspaceSession?.activeTabId).toBe(deviceTab.id);

        await useAppStore.getState().activateTab(deviceTab.id);

        expect(useAppStore.getState().workspaceSession?.sidebar.activeTabId).toBe(deviceTab.id);
      }
    } finally {
      useAppStore.setState(previousState);
      if (previousWindow === undefined) delete (globalThis as { window?: Window }).window;
      else
        Object.defineProperty(globalThis, 'window', { configurable: true, value: previousWindow });
    }
  });

  test('skips persistence when the selected tool is already active', async () => {
    const previous = globalThis.window;
    const session = createWorkspaceSession(WORKSPACE_ID);
    let writes = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            writes += 1;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: session });

      await useAppStore.getState().setWorkspaceSidebarTool(session.sidebar.activeTool);

      expect(writes).toBe(0);
      expect(useAppStore.getState().workspaceSession).toBe(session);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('creates and activates main or Sidebar Tabs and tools without refreshing Agent navigation', async () => {
    const previous = globalThis.window;
    const createdAt = new Date(0).toISOString();
    const mainTab: BrowserTab = {
      id: 'browser-main',
      kind: 'browser',
      title: 'Main',
      status: 'ready',
      workspaceId: WORKSPACE_ID,
      url: 'about:blank',
      profileId: 'default',
      viewport: { mode: 'fill' },
      zoom: 1,
      colorScheme: 'system',
      createdAt,
    };
    const sidebarTab: BrowserTab = { ...mainTab, id: 'browser-sidebar', title: 'Sidebar' };
    const base = withTabs(createWorkspaceSession(WORKSPACE_ID), [mainTab, sidebarTab], mainTab.id);
    const session = moveWorkspaceTab(base, sidebarTab.id, { kind: 'sidebar' });
    let writes = 0;
    let agentSnapshotReads = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            writes += 1;
            return next;
          },
          getAgentNavigationSnapshot: async () => {
            agentSnapshotReads += 1;
            return { runtimeInstanceId: 'runtime-test', sequence: 0, items: [] };
          },
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: session,
        workspaceAgentSummaries: [],
        workspaceAgentSummariesLoading: false,
      });

      await useAppStore.getState().activateTab(mainTab.id);
      await useAppStore.getState().activateTab(sidebarTab.id);
      await useAppStore.getState().setWorkspaceSidebarTool('source-control');
      await useAppStore.getState().createTab('browser');

      expect(writes).toBe(4);
      expect(agentSnapshotReads).toBe(0);
      expect(useAppStore.getState().workspaceAgentSummariesLoading).toBe(false);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });
});

function chatSnapshot(
  sequence = 0,
  draft = '',
  status: ChatThreadSnapshot['thread']['status'] = 'idle',
): ChatThreadSnapshot {
  const createdAt = new Date(0).toISOString();
  return {
    snapshotSequence: sequence,
    thread: {
      id: CHAT_THREAD_ID,
      workspaceId: WORKSPACE_ID,
      title: 'New Chat',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status,
      activeTurnId: null,
      draft,
      draftRevision: sequence,
      createdAt,
      updatedAt: createdAt,
    },
    messages: [],
    activities: [],
  };
}

function chatSession(): { session: WorkspaceSession; tab: ChatTab } {
  const tab: ChatTab = {
    id: 'chat-tab',
    kind: 'chat',
    title: 'New Chat',
    status: 'ready',
    workspaceId: WORKSPACE_ID,
    threadId: CHAT_THREAD_ID,
    createdAt: new Date(0).toISOString(),
  };
  return {
    tab,
    session: insertWorkspaceTab(createWorkspaceSession(WORKSPACE_ID), tab),
  };
}

function fileSession(draft?: string): { session: WorkspaceSession; tab: FileTab } {
  const tab: FileTab = {
    id: 'file-tab',
    kind: 'file',
    title: 'file.ts',
    status: 'ready',
    workspaceId: WORKSPACE_ID,
    relativePath: 'file.ts',
    viewMode: 'source',
    dirtyDraftContent: draft,
    createdAt: new Date(0).toISOString(),
  };
  return {
    tab,
    session: insertWorkspaceTab(createWorkspaceSession(WORKSPACE_ID), tab),
  };
}

function gitDiffSession(): { session: WorkspaceSession; tab: GitDiffTab } {
  const tab: GitDiffTab = {
    id: 'git-diff-tab',
    kind: 'git-diff',
    title: 'file.ts',
    status: 'ready',
    workspaceId: WORKSPACE_ID,
    source: { kind: 'status', area: 'unstaged', path: 'file.ts' },
    createdAt: new Date(0).toISOString(),
  };
  return {
    tab,
    session: insertWorkspaceTab(createWorkspaceSession(WORKSPACE_ID), tab),
  };
}

/** Replaces a fixture's content Tabs while preserving a valid single-Group layout. */
function withTabs(
  session: WorkspaceSession,
  tabs: WorkspaceSession['tabs'],
  activeTabId = tabs[0]?.id ?? null,
): WorkspaceSession {
  const group = session.tabGroups[0]!;
  return {
    ...session,
    tabs,
    activeTabId,
    focusedGroupId: group.id,
    tabGroups: [{ ...group, tabIds: tabs.map((tab) => tab.id), activeTabId }],
    mainLayout: { kind: 'leaf', groupId: group.id },
    sidebar: { ...session.sidebar, tabIds: [], activeTabId: null },
  };
}

function deferred(): { promise: Promise<void>; resolve: () => void } {
  let resolve!: () => void;
  const promise = new Promise<void>((next) => {
    resolve = next;
  });
  return { promise, resolve };
}

function deferredValue<T>(): { promise: Promise<T>; resolve: (value: T) => void } {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((next) => {
    resolve = next;
  });
  return { promise, resolve };
}

/** Creates a complete Terminal Session fixture for realtime and hydration tests. */
function terminalRuntimeSession(input: {
  activity?: NonNullable<TerminalSession['agent']>['activity'];
  id: string;
  paneId?: string;
  replayed?: boolean;
  statusSequence?: number;
  tabId?: string;
}): TerminalSession {
  const createdAt = new Date(0).toISOString();
  return {
    id: input.id as TerminalSession['id'],
    runtimeInstanceId: 'runtime-terminal-test' as TerminalSession['runtimeInstanceId'],
    workspaceId: WORKSPACE_ID as TerminalSession['workspaceId'],
    tabId: (input.tabId ?? 'terminal-tab') as TerminalSession['tabId'],
    paneId: (input.paneId ?? 'terminal-pane') as TerminalSession['paneId'],
    target: { kind: 'local' },
    state: 'running',
    cols: 80,
    rows: 24,
    cwd: '/workspace',
    ...(input.activity
      ? {
          agent: {
            kind: 'codex',
            activity: input.activity,
            generation: 1,
            statusSequence: input.statusSequence ?? 1,
            updatedAt: createdAt,
            ...(input.replayed ? { replayed: true } : {}),
          },
        }
      : {}),
    createdAt,
  };
}

/** Projects a Terminal fixture into the lightweight Agent summary used by Sidebar receipts. */
function terminalAgentSummary(
  session: TerminalSession,
  completionId: string | null,
): WorkspaceAgentSummary {
  return {
    kind: 'terminal',
    workspaceId: WORKSPACE_ID,
    tabId: session.tabId,
    paneId: session.paneId,
    sessionId: session.id,
    title: 'Codex',
    providerKind: 'codex',
    providerInstanceId: null,
    activity: session.agent?.activity ?? 'idle',
    createdAt: session.createdAt,
    updatedAt: session.agent?.updatedAt ?? session.createdAt,
    lastResponseAt: null,
    completionId,
    statusSequence: session.agent?.statusSequence ?? 0,
  };
}

/** Creates the application snapshot needed by Terminal pane visibility tests. */
function terminalApplication(
  currentView: ApplicationSession['currentView'] = 'workspace',
): ApplicationSession {
  return {
    schemaVersion: 1,
    currentProjectId: null,
    currentWorkspaceId: WORKSPACE_ID,
    currentView,
    standaloneChatStatus: 'placeholder',
    updatedAt: new Date(0).toISOString(),
  };
}

/** Creates the Project tree used to resolve notification targets back to a Workspace. */
function terminalProject(): ProjectWithWorkspaces {
  const createdAt = new Date(0).toISOString();
  return {
    project: {
      id: 'project-terminal-test' as ProjectWithWorkspaces['project']['id'],
      name: 'Terminal test',
      rootPath: '/workspace',
      vcs: 'git',
      createdAt,
      updatedAt: createdAt,
    },
    workspaces: [
      {
        id: WORKSPACE_ID,
        projectId: 'project-terminal-test' as ProjectWithWorkspaces['project']['id'],
        path: '/workspace',
        branch: 'main',
        head: '0000000',
        isMainWorktree: true,
        availability: 'available',
      },
    ],
  };
}

function installFileWindow(writeText: () => Promise<void>): {
  writes: string[];
  restore: () => void;
} {
  const previous = globalThis.window;
  const writes: string[] = [];
  const stub = {
    hearth: {
      files: {
        writeTextConditional: async (
          _workspaceId: WorkspaceId,
          _relativePath: string,
          content: string,
        ) => {
          writes.push(content);
          await writeText();
          return {
            status: 'saved' as const,
            result: {
              relativePath: 'file.ts',
              size: content.length,
              mtime: 2,
              modifiedAt: new Date().toISOString(),
              etag: `2-${content.length}`,
            },
          };
        },
      },
      updateWorkspaceSession: async (session: WorkspaceSession) => session,
    },
  };
  Object.defineProperty(globalThis, 'window', { configurable: true, value: stub });
  return {
    writes,
    restore: () => {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    },
  };
}

afterEach(() => {
  useAppStore.setState({
    projects: [],
    application: undefined,
    workspaceSession: undefined,
    workspaceSessions: {},
    pendingTabClosures: {},
    terminalSessions: {},
    workspaceAgentSummaries: [],
    agentCompletionReadIds: {},
    fileWorkingCopies: {},
    chatThreads: {},
    chatScrollByThread: {},
    chatCloseConfirmation: undefined,
    activeView: 'workbench',
    fileCloseConfirmation: undefined,
    applicationCloseConfirmation: false,
    applicationCloseRequest: undefined,
    workspaceError: undefined,
    availableExternalApplications: [],
    externalApplicationsLoading: false,
    externalApplicationsError: undefined,
    defaultExternalApplicationId: null,
  });
  useAgentNavigation.setState({ workspaces: {} });
});

describe('Durable Composer lifecycle', () => {
  function bridge(mode: 'starting' | 'queued' = 'starting') {
    const previous = globalThis.window;
    let snapshot = chatSnapshot();
    snapshot.thread.composerSubmissions = [];
    const commands = new Map<string, import('@hearth/contracts').ChatSendInput>();
    const records = new Map<string, import('@hearth/contracts').ChatComposerSubmission>();
    const calls: import('@hearth/contracts').ChatSendInput[] = [];
    const close: boolean[] = [];
    const publish = () => {
      snapshot = {
        ...snapshot,
        snapshotSequence: snapshot.snapshotSequence + 1,
        thread: {
          ...snapshot.thread,
          composerSubmissions: [...records.values()].filter(
            (record) =>
              ['preparing', 'queued', 'starting'].includes(record.status) ||
              record.recovery === 'pending',
          ),
        },
      };
      useAppStore.getState().applyChatUpdated({
        eventId: crypto.randomUUID(),
        type: 'chat.updated',
        createdAt: snapshot.thread.updatedAt,
        workspaceId: WORKSPACE_ID,
        threadId: CHAT_THREAD_ID,
        sequence: snapshot.snapshotSequence,
        thread: snapshot.thread,
        messages: snapshot.messages,
        summaryChange: 'immediate',
      });
    };
    const register = (input: import('@hearth/contracts').ChatSendInput) => {
      calls.push(input);
      if (!commands.has(input.commandId)) {
        commands.set(input.commandId, structuredClone(input));
        records.set(input.commandId, {
          ...input,
          status: mode,
          wasQueued: mode === 'queued',
          dispatched: false,
        });
        snapshot.thread = {
          ...snapshot.thread,
          draft: '',
          draftDocument: undefined,
          draftRevision: snapshot.thread.draftRevision + 1,
        };
        publish();
      }
      return {
        commandId: input.commandId,
        sequence: snapshot.snapshotSequence,
        disposition: 'preparing' as const,
      };
    };
    const chat = {
      send: async (input: import('@hearth/contracts').ChatSendInput) => register(input),
      getSubmission: async (input: import('@hearth/contracts').ChatSubmissionKey) => ({
        submission: records.get(input.commandId) ?? null,
        snapshot,
      }),
      getThread: async () => snapshot,
      updateDraft: async (input: import('@hearth/contracts').ChatDraftUpdateInput) => {
        snapshot.thread = {
          ...snapshot.thread,
          draft: input.draft,
          draftDocument: input.document,
          draftRevision: snapshot.thread.draftRevision + 1,
        };
        publish();
        return snapshot;
      },
      restoreSubmission: async (input: import('@hearth/contracts').ChatSubmissionRestoreInput) => {
        const record = records.get(input.commandId)!;
        if (!input.retain) {
          const original = commands.get(input.commandId)!.composerDraft!;
          expect(input.expectedDraftRevision).toBe(snapshot.thread.draftRevision);
          snapshot.thread = {
            ...snapshot.thread,
            draft: original.text,
            draftDocument: original.document,
            draftRevision: snapshot.thread.draftRevision + 1,
            failedComposerMessageIds: [record.messageId],
          };
        }
        records.set(record.commandId, {
          ...record,
          recovery: input.retain ? 'retained' : 'restored',
        });
        publish();
        return snapshot;
      },
      cancelSubmission: async (input: import('@hearth/contracts').ChatSendInput) => {
        register(input);
        const record = records.get(input.commandId)!;
        records.set(input.commandId, { ...record, status: 'cancelled', recovery: 'pending' });
        publish();
        return snapshot;
      },
      interrupt: async () => {
        snapshot.thread = { ...snapshot.thread, status: 'interrupted' };
        publish();
        return snapshot;
      },
    };
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat,
          listDirtyWorkspaceDrafts: async () => [],
          lifecycle: { respondToClose: (_id: number, proceed: boolean) => close.push(proceed) },
        },
      },
    });
    useAppStore.setState({
      chatThreads: {
        [CHAT_THREAD_ID]: {
          snapshot,
          draft: '  Original  ',
          draftDirty: true,
          draftSaving: false,
          loading: false,
          status: 'idle',
          observedSequence: 0,
        },
      },
    });
    const settle = (status: 'started' | 'failed') => {
      const record = [...records.values()][0]!;
      records.set(record.commandId, {
        ...record,
        status,
        ...(status === 'failed' ? { recovery: 'pending' as const, error: 'Startup failed' } : {}),
      });
      snapshot.messages = [
        ChatMessageSchema.parse({
          id: record.messageId,
          threadId: CHAT_THREAD_ID,
          content: record.content,
          status: status === 'failed' ? 'failed' : 'done',
          turnId: status === 'started' ? 'confirmed-turn' : undefined,
          role: 'user',
          createdAt: record.createdAt,
          updatedAt: record.createdAt,
        }),
      ];
      publish();
    };
    return {
      chat,
      calls,
      commands,
      records,
      close,
      register,
      settle,
      snapshot: () => snapshot,
      restore: () => {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      },
    };
  }
  const tick = async () => {
    for (let i = 0; i < 20; i++) await Promise.resolve();
  };

  test('autosaves new input when enqueue events precede the send receipt', async () => {
    const f = bridge('queued');
    const reply = deferredValue<Awaited<ReturnType<typeof f.chat.send>>>();
    try {
      let receipt: Awaited<ReturnType<typeof f.chat.send>>;
      f.chat.send = async (input) => {
        receipt = f.register(input);
        return reply.promise;
      };
      const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      await tick();
      expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
        false,
      );
      const writes: string[] = [];
      const save = f.chat.updateDraft;
      f.chat.updateDraft = async (input) => {
        writes.push(input.draft);
        if (writes.length > 2) throw new Error('Repeated draft write');
        return save(input);
      };
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'New draft');
      await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      expect(writes).toEqual(['New draft']);
      expect(f.snapshot().thread.draft).toBe('New draft');
      reply.resolve(receipt!);
      await sending;
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('New draft');
    } finally {
      f.restore();
    }
  });

  for (const unavailable of [false, true])
    test(`reconciles a committed recovery with a lost response (query unavailable: ${unavailable})`, async () => {
      const f = bridge();
      try {
        await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
        const restore = f.chat.restoreSubmission;
        const query = f.chat.getSubmission;
        let offline = unavailable;
        f.chat.restoreSubmission = async (input) => {
          if (offline && [...f.records.values()][0]?.recovery === 'restored')
            throw new Error('Offline');
          if ([...f.records.values()][0]?.recovery !== 'restored') await restore(input);
          throw new Error('Response lost');
        };
        f.chat.getSubmission = async (input) => {
          if (offline) throw new Error('Offline');
          return query(input);
        };
        f.settle('failed');
        await tick();
        if (unavailable) {
          expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
            true,
          );
          useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'Must not overwrite');
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
          offline = false;
          await new Promise((resolve) => setTimeout(resolve, 1100));
        }
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('  Original  ');
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.messages).toEqual([]);
        expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
          false,
        );
      } finally {
        f.restore();
      }
    });

  for (const saving of [false, true])
    test(`persists a local clear before recovering a queue failure (save in flight: ${saving})`, async () => {
      const f = bridge('queued');
      const gate = deferredValue<void>();
      try {
        await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
        useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'Deleted draft');
        await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
        const save = f.chat.updateDraft;
        const restore = f.chat.restoreSubmission;
        const calls: string[] = [];
        f.chat.updateDraft = async (input) => {
          calls.push(`save:${input.draft}`);
          if (saving) await gate.promise;
          return save(input);
        };
        f.chat.restoreSubmission = async (input) => {
          calls.push(input.retain ? 'retain' : 'restore');
          if (!input.retain && f.snapshot().thread.draft) throw new Error('CHAT_DRAFT_BUSY');
          return restore(input);
        };
        useAppStore.getState().setChatDraft(CHAT_THREAD_ID, '');
        const flushing = saving ? useAppStore.getState().flushChatDraft(CHAT_THREAD_ID) : undefined;
        f.settle('failed');
        await tick();
        if (saving) {
          expect(calls).toEqual(['save:']);
          gate.resolve();
          await flushing;
          await tick();
        }
        expect(calls).toEqual(['save:', 'restore']);
        const current = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!;
        expect(current.draft).toBe('  Original  ');
        expect(current.draftDirty).toBe(false);
        expect(current.snapshot?.messages).toEqual([]);
        expect(f.snapshot().thread.draft).toBe('  Original  ');
        expect([...f.records.values()][0]?.recovery).toBe('restored');
      } finally {
        gate.resolve();
        f.restore();
      }
    });

  test('keeps direct sends disabled after persistence until Provider startup', async () => {
    const f = bridge();
    try {
      await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
        true,
      );
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'Too early');
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
      f.settle('started');
      expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
        false,
      );
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'Next');
      await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      expect(f.snapshot().thread.draft).toBe('Next');
    } finally {
      f.restore();
    }
  });

  for (const reload of [false, true])
    test(`restores a durable startup failure after reload: ${reload}`, async () => {
      const f = bridge();
      try {
        await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
        if (reload) {
          useAppStore.setState({ chatThreads: {} });
          await useAppStore.getState().loadChatThread(CHAT_THREAD_ID);
        }
        f.settle('failed');
        await tick();
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('  Original  ');
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.messages).toEqual([]);
        expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
          false,
        );
      } finally {
        f.restore();
      }
    });

  for (const newer of [false, true])
    test(`queue startup failure preserves newer input: ${newer}`, async () => {
      const f = bridge('queued');
      try {
        await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
        expect(
          useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.optimisticMessage,
        ).toBeUndefined();
        expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
          false,
        );
        if (newer) useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'New draft');
        f.settle('failed');
        await tick();
        const current = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!;
        expect(current.draft).toBe(newer ? 'New draft' : '  Original  ');
        expect(current.snapshot?.messages.length).toBe(newer ? 1 : 0);
        await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      } finally {
        f.restore();
      }
    });

  test('reconciles a timeout with the same command instead of creating a second submission', async () => {
    const f = bridge();
    try {
      let first = true;
      f.chat.send = async (input) => {
        if (first) {
          first = false;
          f.calls.push(input);
          throw new Error('Transport timed out');
        }
        return f.register(input);
      };
      await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      expect(f.calls.length).toBe(2);
      expect(new Set(f.calls.map((input) => input.commandId)).size).toBe(1);
      expect(f.commands.size).toBe(1);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
      f.settle('started');
    } finally {
      f.restore();
    }
  });

  test('application close checkpoints an unacknowledged submission before approving shutdown', async () => {
    const f = bridge();
    const reply = deferredValue<Awaited<ReturnType<typeof f.chat.send>>>();
    try {
      let first = true;
      f.chat.send = async (input) => {
        if (first) {
          first = false;
          return reply.promise;
        }
        return f.register(input);
      };
      const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      await tick();
      await useAppStore.getState().requestApplicationClose({ requestId: 321, isQuitting: true });
      expect(f.commands.size).toBe(1);
      expect([...f.commands.values()][0]?.composerDraft?.text).toBe('  Original  ');
      expect(f.close).toEqual([true]);
      const input = [...f.commands.values()][0]!;
      reply.resolve({
        commandId: input.commandId,
        sequence: f.snapshot().snapshotSequence,
        disposition: 'preparing',
      });
      await sending;
    } finally {
      f.restore();
    }
  });

  test('an uncertain Stop retries cancellation without resending the message', async () => {
    const f = bridge();
    const save = deferredValue<ChatThreadSnapshot>();
    try {
      f.chat.updateDraft = async () => save.promise;
      const send = f.chat.send;
      let sends = 0;
      f.chat.send = async (input) => {
        sends += 1;
        return send(input);
      };
      const cancel = f.chat.cancelSubmission;
      let attempts = 0;
      f.chat.cancelSubmission = async (input) => {
        if (++attempts === 1) throw new Error('Transport timed out');
        return cancel(input);
      };
      const saving = useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      const stopping = useAppStore.getState().interruptChatThread(CHAT_THREAD_ID);
      save.resolve(f.snapshot());
      await Promise.all([saving, sending, stopping]);
      expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
        true,
      );
      await useAppStore.getState().flushAllChatDrafts();
      await tick();
      expect(attempts).toBe(2);
      expect(sends).toBe(0);
      expect([...f.records.values()][0]?.status).toBe('cancelled');
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('  Original  ');
    } finally {
      f.restore();
    }
  });

  test('Stop cancels before a pending draft save can release the send', async () => {
    const f = bridge();
    const save = deferredValue<ChatThreadSnapshot>();
    try {
      f.chat.updateDraft = async () => save.promise;
      const saving = useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      const stopping = useAppStore.getState().interruptChatThread(CHAT_THREAD_ID);
      save.resolve(f.snapshot());
      await saving;
      await sending;
      await stopping;
      await tick();
      expect([...f.records.values()][0]?.status).toBe('cancelled');
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('  Original  ');
      expect(isChatComposerSubmitting(useAppStore.getState().chatThreads[CHAT_THREAD_ID])).toBe(
        false,
      );
    } finally {
      f.restore();
    }
  });
});

describe('Renderer application store', () => {
  for (const status of ['running', 'idle'] as const) {
    test(`keeps queue registration out of Timeline when the active Turn becomes ${status}`, async () => {
      const previous = globalThis.window;
      const reply = deferredValue<{
        commandId: string;
        sequence: number;
        disposition: 'preparing';
      }>();
      const initial = chatSnapshot(0, '', 'running');
      let backend = initial;
      const scroll = { followOutput: false, anchorId: 'old-message', anchorOffset: 42 };
      let sent: import('@hearth/contracts').ChatSendInput | undefined;
      const observed: unknown[] = [];
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            chat: {
              send: async (input: import('@hearth/contracts').ChatSendInput) => {
                sent = input;
                backend = chatSnapshot(1, '', status);
                backend.thread.composerSubmissions = [
                  { ...input, status: 'preparing', wasQueued: false, dispatched: false },
                ];
                useAppStore.getState().applyChatUpdated({
                  eventId: crypto.randomUUID(),
                  type: 'chat.updated',
                  createdAt: input.createdAt,
                  workspaceId: WORKSPACE_ID,
                  threadId: CHAT_THREAD_ID,
                  sequence: 1,
                  thread: backend.thread,
                  summaryChange: 'none',
                });
                return reply.promise;
              },
              getThread: async () => backend,
              getSubmission: async () => ({
                snapshot: backend,
                submission: backend.thread.composerSubmissions?.[0],
              }),
            },
          },
        },
      });
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: initial,
            draft: 'Next task',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'running',
            observedSequence: 0,
          },
        },
        chatScrollByThread: { [CHAT_THREAD_ID]: scroll },
      });
      const unsubscribe = useAppStore.subscribe((state) => {
        observed.push(state.chatThreads[CHAT_THREAD_ID]?.optimisticMessage);
      });
      try {
        const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
        while (!sent) await Promise.resolve();
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.queuedComposerMessageId).toBe(
          sent.messageId,
        );
        expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toBe(scroll);
        reply.resolve({ commandId: sent.commandId, sequence: 1, disposition: 'preparing' });
        await sending;
        expect(
          useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.pendingComposerSend,
        ).toBeUndefined();
        // Another preparing event can arrive after the transport owner has been released.
        useAppStore.getState().applyChatUpdated({
          eventId: crypto.randomUUID(),
          type: 'chat.updated',
          createdAt: sent.createdAt,
          workspaceId: WORKSPACE_ID,
          threadId: CHAT_THREAD_ID,
          sequence: 2,
          thread: backend.thread,
          summaryChange: 'none',
        });
        backend = chatSnapshot(3, '', status);
        backend.thread.messageQueue = {
          paused: false,
          items: [ChatQueuedMessageSchema.parse(sent)],
        };
        backend.thread.composerSubmissions = [
          { ...sent, status: 'queued', wasQueued: true, dispatched: false },
        ];
        useAppStore.getState().applyChatUpdated({
          eventId: crypto.randomUUID(),
          type: 'chat.updated',
          createdAt: sent.createdAt,
          workspaceId: WORKSPACE_ID,
          threadId: CHAT_THREAD_ID,
          sequence: 3,
          thread: backend.thread,
          summaryChange: 'none',
        });
        expect(observed.every((message) => message === undefined)).toBe(true);
        expect(
          useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.queuedComposerMessageId,
        ).toBeUndefined();
        expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toBe(scroll);
        expect(
          useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.thread.messageQueue
            ?.items[0]?.content,
        ).toBe('Next task');
      } finally {
        unsubscribe();
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });
  }

  test('queues a running Chat submission without an optimistic Timeline message or scroll change', async () => {
    const previous = globalThis.window;
    const reply = deferredValue<{ commandId: string; sequence: number; disposition: 'queued' }>();
    const snapshot = chatSnapshot(0, '', 'running');
    const scroll = { followOutput: false, anchorId: 'old-message', anchorOffset: 42 };
    let sent: { content: string; allowQueue?: boolean } | undefined;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            send: async (input: { content: string; allowQueue?: boolean }) => {
              sent = input;
              return reply.promise;
            },
            getThread: async () => chatSnapshot(1, '', 'running'),
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot,
            draft: 'Next task',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'running',
            observedSequence: 0,
          },
        },
        chatScrollByThread: { [CHAT_THREAD_ID]: scroll },
      });
      const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.optimisticMessage).toBeUndefined();
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
      expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toBe(scroll);
      await Promise.resolve();
      await Promise.resolve();
      reply.resolve({ commandId: 'queued', sequence: 1, disposition: 'queued' });
      await sending;
      expect(sent).toMatchObject({ content: 'Next task', allowQueue: true });
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
      expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toBe(scroll);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  for (const stopFails of [false, true]) {
    for (const sendFails of [false, true]) {
      test(`retains pending send ownership across Stop (Stop fails: ${stopFails}, send fails: ${sendFails})`, async () => {
        const previous = globalThis.window;
        const save = deferredValue<ChatThreadSnapshot>();
        const sendStarted = deferredValue<void>();
        const reply = deferredValue<void>();
        const writes: string[] = [];
        let snapshot = chatSnapshot(0, '', 'running');
        Object.defineProperty(globalThis, 'window', {
          configurable: true,
          value: {
            hearth: {
              chat: {
                updateDraft: async ({ draft }: { draft: string }) => {
                  writes.push(draft);
                  if (writes.length === 1) return save.promise;
                  snapshot = chatSnapshot(snapshot.snapshotSequence + 1, draft);
                  return snapshot;
                },
                interrupt: async () => {
                  if (stopFails) throw new Error('Stop unavailable');
                  snapshot = chatSnapshot(1, 'Queued B');
                  return snapshot;
                },
                send: async () => {
                  sendStarted.resolve();
                  await reply.promise;
                  if (sendFails) throw new Error('Send unavailable');
                  snapshot = chatSnapshot(3);
                  return { commandId: 'sent', sequence: 3, disposition: 'started' };
                },
                getThread: async () => snapshot,
              },
            },
          },
        });
        try {
          useAppStore.setState({
            chatThreads: {
              [CHAT_THREAD_ID]: {
                snapshot,
                draft: 'Queued B',
                draftDirty: true,
                draftSaving: false,
                loading: false,
                status: 'running',
                observedSequence: 0,
              },
            },
          });
          const saving = useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
          const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
          await useAppStore.getState().interruptChatThread(CHAT_THREAD_ID);
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.mutation).toBe('send');
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
          useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'Premature draft');
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');

          snapshot = chatSnapshot(2, 'Queued B');
          save.resolve(snapshot);
          await saving;
          await sendStarted.promise;
          expect(writes).toEqual(['Queued B']);
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.mutation).toBe('send');
          reply.resolve();
          await sending;
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.mutation).toBeUndefined();
          expect(
            useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.pendingComposerSend,
          ).toBeUndefined();
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe(
            sendFails ? 'Queued B' : '',
          );

          useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'New draft C');
          await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
          expect(writes).toEqual(['Queued B', 'New draft C']);
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draftDirty).toBe(false);
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('New draft C');
        } finally {
          if (previous === undefined) delete (globalThis as { window?: Window }).window;
          else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
        }
      });
    }
  }

  for (const delivery of ['event', 'snapshot'] as const) {
    test(`anchors a dispatched queue message through ${delivery} without repeating on refresh`, async () => {
      const previous = globalThis.window;
      const message = ChatMessageSchema.parse({
        id: 'dispatched-queue',
        threadId: CHAT_THREAD_ID,
        ordinal: 5,
        role: 'user',
        source: 'user',
        stream: 'assistant',
        content: 'Next task',
        status: 'done',
        createdAt: new Date(10).toISOString(),
        updatedAt: new Date(10).toISOString(),
      });
      const before = chatSnapshot();
      before.thread.messageQueue = {
        paused: true,
        items: [
          ChatQueuedMessageSchema.parse({
            commandId: 'queued-command',
            messageId: message.id,
            content: message.content,
            createdAt: new Date(0).toISOString(),
          }),
        ],
      };
      const after = chatSnapshot(1, '', 'running');
      after.thread.messageQueue = { paused: false, items: [] };
      after.messages = [message];
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            chat: {
              queueAction: async () => structuredClone(after),
            },
          },
        },
      });
      try {
        useAppStore.setState({
          chatThreads: {
            [CHAT_THREAD_ID]: {
              snapshot: before,
              draft: '',
              draftDirty: false,
              draftSaving: false,
              loading: false,
              status: 'idle',
              observedSequence: 0,
            },
          },
          chatScrollByThread: {
            [CHAT_THREAD_ID]: { followOutput: false, anchorId: 'old', anchorOffset: 80 },
          },
        });
        const apply = async () => {
          if (delivery === 'snapshot')
            await useAppStore
              .getState()
              .manageChatMessageQueue({ threadId: CHAT_THREAD_ID, action: 'resume' });
          else
            useAppStore.getState().applyChatUpdated({
              eventId: `dispatch-${after.snapshotSequence}`,
              type: 'chat.updated',
              createdAt: message.createdAt,
              workspaceId: WORKSPACE_ID,
              threadId: CHAT_THREAD_ID,
              sequence: after.snapshotSequence,
              thread: after.thread,
              messages: after.messages,
              summaryChange: 'none',
            });
        };
        await apply();
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
          sendAnchorMessageId: message.id,
          sendStartedAt: message.createdAt,
        });
        expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toEqual({
          followOutput: true,
          anchorId: `message:${message.id}`,
          anchorOffset: -24,
        });
        const stopped = { followOutput: false, anchorId: 'reading-history', anchorOffset: 50 };
        useAppStore.setState({ chatScrollByThread: { [CHAT_THREAD_ID]: stopped } });
        after.snapshotSequence++;
        await apply();
        expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toBe(stopped);
      } finally {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });
  }

  test('removing a queued item without a user message does not change the scroll anchor', () => {
    const snapshot = chatSnapshot();
    snapshot.thread.messageQueue = {
      paused: true,
      items: [
        ChatQueuedMessageSchema.parse({
          commandId: 'remove-command',
          messageId: 'removed-item',
          content: 'Remove me',
          createdAt: new Date(0).toISOString(),
        }),
      ],
    };
    const scroll = { followOutput: false, anchorId: 'history', anchorOffset: 10 };
    useAppStore.setState({
      chatThreads: {
        [CHAT_THREAD_ID]: {
          snapshot,
          draft: '',
          draftDirty: false,
          draftSaving: false,
          loading: false,
          observedSequence: 0,
        },
      },
      chatScrollByThread: { [CHAT_THREAD_ID]: scroll },
    });
    useAppStore.getState().applyChatUpdated({
      eventId: 'removed',
      type: 'chat.updated',
      createdAt: new Date(1).toISOString(),
      workspaceId: WORKSPACE_ID,
      threadId: CHAT_THREAD_ID,
      sequence: 1,
      thread: { ...snapshot.thread, messageQueue: { paused: true, items: [] } },
      summaryChange: 'none',
    });
    expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toBe(scroll);
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.sendAnchorMessageId).toBeUndefined();
  });

  test('a late enqueue acknowledgment preserves the already dispatched message anchor', async () => {
    const previous = globalThis.window;
    let backend = chatSnapshot(0, '', 'running');
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            getThread: async () => backend,
            send: async (input: {
              commandId: string;
              messageId: ChatMessageId;
              content: string;
              createdAt: string;
            }) => {
              const publish = () =>
                useAppStore.getState().applyChatUpdated({
                  eventId: `race-${backend.snapshotSequence}`,
                  type: 'chat.updated',
                  createdAt: input.createdAt,
                  workspaceId: WORKSPACE_ID,
                  threadId: CHAT_THREAD_ID,
                  sequence: backend.snapshotSequence,
                  thread: backend.thread,
                  messages: backend.messages,
                  summaryChange: 'none',
                });
              backend = {
                ...backend,
                snapshotSequence: 1,
                thread: {
                  ...backend.thread,
                  messageQueue: {
                    paused: false,
                    items: [ChatQueuedMessageSchema.parse(input)],
                  },
                },
              };
              publish();
              backend = {
                ...backend,
                snapshotSequence: 2,
                thread: { ...backend.thread, messageQueue: { paused: false, items: [] } },
                messages: [
                  ChatMessageSchema.parse({
                    id: input.messageId,
                    threadId: CHAT_THREAD_ID,
                    ordinal: 1,
                    role: 'user',
                    source: 'user',
                    stream: 'assistant',
                    content: input.content,
                    status: 'done',
                    createdAt: input.createdAt,
                    updatedAt: input.createdAt,
                  }),
                ],
              };
              publish();
              return { commandId: input.commandId, sequence: 1, disposition: 'queued' };
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: backend,
            draft: 'Next task',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'running',
            observedSequence: 0,
          },
        },
        chatScrollByThread: { [CHAT_THREAD_ID]: { followOutput: false } },
      });
      await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      const messageId = backend.messages[0]!.id;
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.sendAnchorMessageId).toBe(
        messageId,
      );
      expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toEqual({
        followOutput: true,
        anchorId: `message:${messageId}`,
        anchorOffset: -24,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('retains a draft when queue acceptance fails', async () => {
    const previous = globalThis.window;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            send: async () => {
              throw new Error('Queue unavailable');
            },
            getThread: async () => chatSnapshot(1, 'Keep this', 'running'),
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(0, 'Keep this', 'running'),
            draft: 'Keep this',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'running',
            observedSequence: 0,
          },
        },
      });
      await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
        draft: 'Keep this',
        error: 'Queue unavailable',
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('does not clear a newer draft when an earlier queue submission is acknowledged', async () => {
    const previous = globalThis.window;
    const reply = deferredValue<{ commandId: string; sequence: number; disposition: 'queued' }>();
    let called = false;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            send: async () => {
              called = true;
              return reply.promise;
            },
            getThread: async () => chatSnapshot(1, '', 'running'),
            updateDraft: async ({ draft }: { draft: string }) => chatSnapshot(2, draft, 'running'),
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(0, '', 'running'),
            draft: 'First',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'running',
            observedSequence: 0,
          },
        },
      });
      const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      while (!called) await Promise.resolve();
      useAppStore.setState((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [CHAT_THREAD_ID]: {
            ...state.chatThreads[CHAT_THREAD_ID]!,
            draft: 'Later draft',
            draftDirty: true,
          },
        },
      }));
      reply.resolve({ commandId: 'queued', sequence: 1, disposition: 'queued' });
      await sending;
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('Later draft');
      await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  for (const fail of [false, true]) {
    test(`clears the complete Composer immediately while an older draft save finishes (send fails: ${fail})`, async () => {
      const previous = globalThis.window;
      const save = deferredValue<ChatThreadSnapshot>();
      const reply = deferredValue<{
        commandId: string;
        sequence: number;
        disposition: 'started';
      }>();
      const document = {
        version: 1 as const,
        contexts: [{ id: 'context', kind: 'file' as const, label: 'file.ts', path: '/file.ts' }],
        images: [],
        files: [],
      };
      let input:
        { content: string; expectedDraftRevision?: number; document?: unknown } | undefined;
      let writes = 0;
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            chat: {
              updateDraft: async () => {
                writes++;
                return save.promise;
              },
              send: async (value: typeof input) => {
                input = value;
                const result = await reply.promise;
                if (fail) throw new Error('Send unavailable');
                return result;
              },
              getThread: async () => chatSnapshot(3, 'stale Runtime draft'),
            },
          },
        },
      });
      try {
        useAppStore.setState({
          chatThreads: {
            [CHAT_THREAD_ID]: {
              snapshot: chatSnapshot(),
              draft: '  Hello  ',
              draftDocument: document,
              draftDirty: true,
              draftSaving: false,
              loading: false,
              status: 'idle',
              observedSequence: 0,
            },
          },
        });
        const saving = useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
        const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
        expect(input).toBeUndefined();
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
          draft: '',
          draftDirty: false,
          optimisticMessage: { content: 'Hello' },
        });
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draftDocument).toBeUndefined();
        const saved = chatSnapshot(1, '  Hello  ');
        save.resolve({ ...saved, thread: { ...saved.thread, draftDocument: document } });
        await saving;
        while (!input) await Promise.resolve();
        expect(writes).toBe(1);
        expect(input).toMatchObject({ content: 'Hello', expectedDraftRevision: 1 });
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
        reply.resolve({ commandId: 'sent', sequence: 2, disposition: 'started' });
        await sending;
        const current = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!;
        if (fail) {
          expect(current).toMatchObject({
            draft: '  Hello  ',
            draftDirty: true,
            error: 'Send unavailable',
          });
          expect(current.draftDocument).toEqual(document);
          expect(current.optimisticMessage).toBeUndefined();
          expect(current.composerSubmission).toBeUndefined();
          expect(current.sendAnchorMessageId).toBeUndefined();
        } else {
          expect(current.draft).toBe('');
          expect(current.draftDocument).toBeUndefined();
        }
      } finally {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });
  }

  for (const delivery of ['event', 'snapshot'] as const) {
    for (const started of [false, true]) {
      test(`handles a failed user message through ${delivery} (Provider started: ${started})`, async () => {
        const previous = globalThis.window;
        let message: import('@hearth/contracts').ChatMessage | undefined;
        let snapshot = chatSnapshot();
        const saved = deferredValue<ChatThreadSnapshot>();
        Object.defineProperty(globalThis, 'window', {
          configurable: true,
          value: {
            hearth: {
              chat: {
                send: async () => {
                  message = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.optimisticMessage!;
                  return { commandId: 'sent', sequence: 1, disposition: 'started' };
                },
                getThread: async () => snapshot,
                updateDraft: async (input: import('@hearth/contracts').ChatDraftUpdateInput) => {
                  snapshot = {
                    ...snapshot,
                    snapshotSequence: snapshot.snapshotSequence + 1,
                    thread: {
                      ...snapshot.thread,
                      draft: input.draft,
                      draftDocument: input.document,
                      draftRevision: input.expectedDraftRevision + 1,
                      failedComposerMessageIds: input.failedComposerMessageIds,
                    },
                  };
                  saved.resolve(snapshot);
                  return snapshot;
                },
              },
            },
          },
        });
        try {
          useAppStore.setState({
            chatThreads: {
              [CHAT_THREAD_ID]: {
                snapshot,
                draft: 'Try again',
                draftDirty: true,
                draftSaving: false,
                loading: false,
                status: 'idle',
                observedSequence: 0,
              },
            },
          });
          await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
          if (started) {
            message = {
              ...message!,
              turnId: 'accepted-turn' as NonNullable<
                import('@hearth/contracts').ChatMessage['turnId']
              >,
            };
            const accepted = chatSnapshot(1, '', 'running');
            useAppStore.getState().applyChatUpdated({
              eventId: 'provider-started',
              type: 'chat.updated',
              createdAt: accepted.thread.updatedAt,
              workspaceId: WORKSPACE_ID,
              threadId: CHAT_THREAD_ID,
              sequence: 1,
              thread: accepted.thread,
              messages: [message],
              summaryChange: 'immediate',
            });
            expect(
              useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.composerSubmission,
            ).toBeUndefined();
          }
          snapshot = {
            ...chatSnapshot(2, '', 'failed'),
            messages: [{ ...message!, status: 'failed' }],
          };
          if (delivery === 'event')
            useAppStore.getState().applyChatUpdated({
              eventId: 'startup-failed',
              type: 'chat.updated',
              createdAt: snapshot.thread.updatedAt,
              workspaceId: WORKSPACE_ID,
              threadId: CHAT_THREAD_ID,
              sequence: 2,
              thread: snapshot.thread,
              messages: snapshot.messages,
              summaryChange: 'immediate',
            });
          else {
            useAppStore.setState((state) => ({
              chatThreads: {
                ...state.chatThreads,
                [CHAT_THREAD_ID]: {
                  ...state.chatThreads[CHAT_THREAD_ID]!,
                  requiredSnapshotSequence: 2,
                },
              },
            }));
            await useAppStore.getState().loadChatThread(CHAT_THREAD_ID);
          }
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
            draft: started ? '' : 'Try again',
            draftDirty: !started,
            snapshot: { messages: started ? snapshot.messages : [] },
          });
          expect(
            useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.optimisticMessage,
          ).toBeUndefined();
          expect(
            useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.composerSubmission,
          ).toBeUndefined();
          snapshot = { ...snapshot, snapshotSequence: 3 };
          useAppStore.setState((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [CHAT_THREAD_ID]: {
                ...state.chatThreads[CHAT_THREAD_ID]!,
                requiredSnapshotSequence: 3,
              },
            },
          }));
          await useAppStore.getState().loadChatThread(CHAT_THREAD_ID);
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.messages).toEqual(
            started ? snapshot.messages : [],
          );
          if (!started) {
            // Wait for trailing autosave rather than manually flushing the recovery.
            const durable = await saved.promise;
            await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
            expect(durable.thread.failedComposerMessageIds).toEqual([message!.id]);
            expect(durable.thread.draft).toBe('Try again');
            useAppStore.setState({ chatThreads: {} });
            await useAppStore.getState().loadChatThread(CHAT_THREAD_ID);
            expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
              draft: 'Try again',
              draftDirty: false,
              failedComposerMessageIds: [message!.id],
              snapshot: { messages: [] },
            });
          }
        } finally {
          if (previous === undefined) delete (globalThis as { window?: Window }).window;
          else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
        }
      });
    }
  }

  test('keeps a failed startup message visible when a newer Composer draft prevents recovery', async () => {
    const previous = globalThis.window;
    let message: import('@hearth/contracts').ChatMessage | undefined;
    const document = { version: 1 as const, contexts: [], images: [] };
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            send: async () => {
              message = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.optimisticMessage!;
              return { commandId: 'sent', sequence: 1, disposition: 'started' };
            },
            updateDraft: async (input: import('@hearth/contracts').ChatDraftUpdateInput) => ({
              ...chatSnapshot(3, input.draft, 'failed'),
              thread: {
                ...chatSnapshot(3, input.draft, 'failed').thread,
                draftDocument: input.document,
              },
            }),
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(),
            draft: 'Original message',
            draftDocument: document,
            draftDirty: true,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      const newerDocument = {
        ...document,
        files: [
          {
            id: crypto.randomUUID(),
            name: 'new.txt',
            mimeType: 'text/plain',
            sizeBytes: 12,
          },
        ],
      };
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'Next message', newerDocument);
      const failed = { ...message!, status: 'failed' as const };
      const snapshot = chatSnapshot(2, '', 'failed');
      useAppStore.getState().applyChatUpdated({
        eventId: 'startup-failed',
        type: 'chat.updated',
        createdAt: snapshot.thread.updatedAt,
        workspaceId: WORKSPACE_ID,
        threadId: CHAT_THREAD_ID,
        sequence: 2,
        thread: snapshot.thread,
        messages: [failed],
        summaryChange: 'immediate',
      });
      const current = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!;
      expect(current.draft).toBe('Next message');
      expect(current.draftDocument).toEqual(newerDocument);
      expect(current.snapshot?.messages).toEqual([failed]);
      expect(current.failedComposerMessageIds).toBeUndefined();
      expect(current.snapshot?.messages[0]?.document).toEqual(document);
      await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('keeps the recovered draft durable during an immediate retry and Renderer reload', async () => {
    const previous = globalThis.window;
    const failed = ChatMessageSchema.parse({
      id: 'failed-retry',
      threadId: CHAT_THREAD_ID,
      role: 'user',
      content: 'Retry me',
      status: 'failed',
      createdAt: new Date(0).toISOString(),
      updatedAt: new Date(0).toISOString(),
    });
    let durable = { ...chatSnapshot(1, '', 'failed'), messages: [failed] };
    const calls: string[] = [];
    const accepted = deferredValue<{
      commandId: string;
      sequence: number;
      disposition: 'started';
    }>();
    const document = {
      version: 1 as const,
      contexts: [],
      images: [],
      files: [
        {
          id: crypto.randomUUID(),
          name: 'recovered.txt',
          mimeType: 'text/plain',
          sizeBytes: 10,
        },
      ],
    };
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            updateDraft: async (input: import('@hearth/contracts').ChatDraftUpdateInput) => {
              calls.push('save');
              durable = {
                ...durable,
                snapshotSequence: 2,
                thread: {
                  ...durable.thread,
                  draft: input.draft,
                  draftDocument: input.document,
                  draftRevision: 2,
                  failedComposerMessageIds: input.failedComposerMessageIds,
                },
              };
              return durable;
            },
            send: async () => {
              calls.push('send');
              expect(durable.thread.failedComposerMessageIds).toEqual([failed.id]);
              return accepted.promise;
            },
            getThread: async () => durable,
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: { ...durable, messages: [] },
            failedComposerMessageIds: [failed.id],
            draft: 'Retry me',
            draftDocument: document,
            draftDirty: true,
            draftSaving: false,
            loading: false,
            status: 'failed',
            observedSequence: 1,
          },
        },
      });
      const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
      while (!calls.includes('send')) await Promise.resolve();
      expect(durable.thread.draft).toBe('Retry me');
      expect(durable.thread.draftDocument).toEqual(document);
      expect(calls).toEqual(['save', 'send']);
      useAppStore.setState({ chatThreads: {} });
      await useAppStore.getState().loadChatThread(CHAT_THREAD_ID);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.messages).toEqual([]);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
        draft: 'Retry me',
        draftDocument: document,
        draftDirty: false,
      });
      accepted.resolve({ commandId: 'retry', sequence: 3, disposition: 'started' });
      await sending;
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('Retry me');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  for (const queued of [false, true]) {
    test(`keeps separate drafts when startup fails during another send (queue accepted: ${queued})`, async () => {
      const previous = globalThis.window;
      const reply = deferredValue<{ commandId: string; sequence: number; disposition: 'queued' }>();
      let first: import('@hearth/contracts').ChatMessage | undefined;
      let second: import('@hearth/contracts').ChatSendInput | undefined;
      let backend = chatSnapshot();
      const firstDocument = {
        version: 1 as const,
        contexts: [],
        images: [],
        files: [
          {
            id: crypto.randomUUID(),
            name: 'first.txt',
            mimeType: 'text/plain',
            sizeBytes: 10,
          },
        ],
      };
      const secondDocument = {
        ...firstDocument,
        files: [
          {
            id: crypto.randomUUID(),
            name: 'second.txt',
            mimeType: 'text/plain',
            sizeBytes: 20,
          },
        ],
      };
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            chat: {
              send: async (input: import('@hearth/contracts').ChatSendInput) => {
                if (!first) {
                  first = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.optimisticMessage!;
                  return { commandId: input.commandId, sequence: 1, disposition: 'started' };
                }
                second = input;
                const result = await reply.promise;
                if (!queued) throw new Error('Writer conflict');
                return result;
              },
              getThread: async () => backend,
              updateDraft: async (input: import('@hearth/contracts').ChatDraftUpdateInput) => {
                backend = {
                  ...backend,
                  snapshotSequence: backend.snapshotSequence + 1,
                  thread: {
                    ...backend.thread,
                    draft: input.draft,
                    draftDocument: input.document,
                    draftRevision: input.expectedDraftRevision + 1,
                    failedComposerMessageIds: input.failedComposerMessageIds,
                  },
                };
                return backend;
              },
            },
          },
        },
      });
      const publish = () =>
        useAppStore.getState().applyChatUpdated({
          eventId: `send-race-${backend.snapshotSequence}`,
          type: 'chat.updated',
          createdAt: backend.thread.updatedAt,
          workspaceId: WORKSPACE_ID,
          threadId: CHAT_THREAD_ID,
          sequence: backend.snapshotSequence,
          thread: backend.thread,
          messages: backend.messages,
          summaryChange: 'immediate',
        });
      try {
        useAppStore.setState({
          chatThreads: {
            [CHAT_THREAD_ID]: {
              snapshot: backend,
              draft: 'First task',
              draftDocument: firstDocument,
              draftDirty: true,
              draftSaving: false,
              loading: false,
              status: 'idle',
              observedSequence: 0,
            },
          },
        });
        await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
        backend = { ...chatSnapshot(1, '', 'running'), messages: [{ ...first!, status: 'done' }] };
        publish();
        useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'Second task', secondDocument);
        const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
        while (!second) await Promise.resolve();
        const failed = { ...first!, status: 'failed' as const };
        backend = { ...chatSnapshot(2, '', 'failed'), messages: [failed] };
        if (queued)
          backend.thread.messageQueue = {
            items: [
              {
                commandId: second.commandId,
                messageId: second.messageId,
                content: second.content,
                document: second.document,
                createdAt: second.createdAt,
              },
            ],
            paused: true,
            reason: 'failed',
          };
        publish();
        // The first failure must not claim the Composer reserved by the second request.
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('');
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.messages).toEqual([
          failed,
        ]);
        reply.resolve({ commandId: second.commandId, sequence: 2, disposition: 'queued' });
        await sending;
        const current = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!;
        expect(current.draft).toBe(queued ? '' : 'Second task');
        expect(current.draftDocument).toEqual(queued ? undefined : secondDocument);
        expect(current.snapshot?.messages).toEqual([failed]);
        expect(current.failedComposerMessageIds).toBeUndefined();
        expect(current.composerSubmission).toBeUndefined();
        expect(current.pendingComposerSend).toBeUndefined();
        expect(current.sendStartedAt).toBeUndefined();
        if (queued)
          expect(current.snapshot?.thread.messageQueue?.items[0]?.content).toBe('Second task');
        else {
          await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
          expect(backend.thread.draft).toBe('Second task');
          expect(backend.thread.draftDocument).toEqual(secondDocument);
        }
      } finally {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });
  }

  test('automatically persists a recently typed draft after send rejection', async () => {
    const previous = globalThis.window;
    const saved = deferredValue<import('@hearth/contracts').ChatDraftUpdateInput>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            send: async () => {
              throw new Error('Send unavailable');
            },
            getThread: async () => chatSnapshot(1),
            updateDraft: async (input: import('@hearth/contracts').ChatDraftUpdateInput) => {
              saved.resolve(input);
              return chatSnapshot(2, input.draft);
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(),
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'Just typed');
      await useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      expect((await saved.promise).draft).toBe('Just typed');
      await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draftDirty).toBe(false);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  for (const persisted of [false, true]) {
    test(`filters restored failures when merging older Timeline pages (persisted: ${persisted})`, async () => {
      const previous = globalThis.window;
      const failed = ChatMessageSchema.parse({
        id: 'restored-failure',
        threadId: CHAT_THREAD_ID,
        role: 'user',
        content: 'Restored',
        status: 'failed',
        createdAt: new Date(0).toISOString(),
        updatedAt: new Date(0).toISOString(),
      });
      const visible = {
        ...failed,
        id: 'visible-message' as ChatMessageId,
        status: 'done' as const,
      };
      const page = { ...chatSnapshot(2), messages: [failed, visible] };
      if (persisted) page.thread.failedComposerMessageIds = [failed.id];
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: { hearth: { chat: { getThread: async () => page } } },
      });
      try {
        useAppStore.setState({
          chatThreads: {
            [CHAT_THREAD_ID]: {
              snapshot: {
                ...chatSnapshot(1),
                page: {
                  beforeCursor: '2',
                  hasMore: true,
                  beforeActivityCursor: null,
                  activityPageBeforeCursor: null,
                  threadSequence: 1,
                },
              },
              failedComposerMessageIds: persisted ? undefined : [failed.id],
              draft: '',
              draftDirty: false,
              draftSaving: false,
              loading: false,
              status: 'idle',
              observedSequence: 1,
            },
          },
        });
        await useAppStore.getState().loadEarlierChatTurns(CHAT_THREAD_ID);
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.messages).toEqual([
          visible,
        ]);
        expect(
          useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.failedComposerMessageIds,
        ).toEqual([failed.id]);
      } finally {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });
  }

  test('an empty synchronous draft flush does not block the next draft save', async () => {
    const previous = globalThis.window;
    const writes: string[] = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            updateDraft: async ({ draft }: { draft: string }) => {
              writes.push(draft);
              return chatSnapshot(1, draft);
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(),
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'New draft');
      await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      expect(writes).toEqual(['New draft']);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('deduplicates concurrent Provider session access inspections', async () => {
    const previous = globalThis.window;
    const response = deferredValue<{
      status: 'available' | 'occupied' | 'unknown';
      checkedAt: string;
    }>();
    let inspections = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            inspectSessionAccess: async () => {
              inspections += 1;
              return response.promise;
            },
          },
        },
      },
    });
    try {
      const snapshot = chatSnapshot();
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot,
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });

      const first = useAppStore.getState().inspectChatSessionAccess(CHAT_THREAD_ID);
      const second = useAppStore.getState().inspectChatSessionAccess(CHAT_THREAD_ID);

      expect(inspections).toBe(1);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.sessionAccessInspecting).toBe(
        true,
      );
      const checkedAt = new Date().toISOString();
      response.resolve({ status: 'occupied', checkedAt });
      await Promise.all([first, second]);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
        sessionAccess: { status: 'occupied', checkedAt },
        sessionAccessInspecting: false,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('keeps an unknown Provider session inspection non-blocking', async () => {
    const previous = globalThis.window;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            inspectSessionAccess: async () => ({
              status: 'unknown',
              checkedAt: new Date(0).toISOString(),
            }),
          },
        },
      },
    });
    try {
      const snapshot = chatSnapshot();
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot,
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });

      await useAppStore.getState().inspectChatSessionAccess(CHAT_THREAD_ID);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.sessionAccess?.status).toBe(
        'unknown',
      );
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.sessionAccessInspecting).toBe(
        false,
      );
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('activates an already-open Sidebar Chat without Workspace or Chat IPC', async () => {
    const previous = globalThis.window;
    const { session, tab } = chatSession();
    const workspace = {
      id: WORKSPACE_ID,
      projectId: 'project-chat-fast-path',
      path: '/workspace',
      branch: 'main',
      head: '0000000',
      isMainWorktree: true,
      availability: 'available',
    } as ProjectWithWorkspaces['workspaces'][number];
    let workspaceReads = 0;
    let chatOpens = 0;
    let workspaceWrites = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          getWorkspaceSession: async () => {
            workspaceReads += 1;
            return session;
          },
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            workspaceWrites += 1;
            return next;
          },
          chat: {
            openTab: async () => {
              chatOpens += 1;
              throw new Error('Unexpected Chat open');
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({
        application: {
          schemaVersion: 1,
          currentProjectId: workspace.projectId,
          currentWorkspaceId: workspace.id,
          currentView: 'workspace',
          standaloneChatStatus: 'placeholder',
          updatedAt: new Date(0).toISOString(),
        },
        workspaceSession: session,
      });

      await useAppStore.getState().openChatThread(workspace, tab.threadId);

      expect({ workspaceReads, chatOpens, workspaceWrites }).toEqual({
        workspaceReads: 0,
        chatOpens: 0,
        workspaceWrites: 0,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('returns from Standalone Chat before activating an already-open Workspace Chat', async () => {
    const previous = globalThis.window;
    const { session, tab } = chatSession();
    const workspace = {
      id: WORKSPACE_ID,
      projectId: 'project-chat-standalone',
      path: '/workspace',
      branch: 'main',
      head: '0000000',
      isMainWorktree: true,
      availability: 'available',
    } as ProjectWithWorkspaces['workspaces'][number];
    const applicationWrite = deferredValue<ApplicationSession>();
    let workspaceReads = 0;
    let chatOpens = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          getWorkspaceSession: async () => {
            workspaceReads += 1;
            return session;
          },
          updateApplicationSession: async () => applicationWrite.promise,
          updateWorkspaceSession: async (next: WorkspaceSession) => next,
          chat: {
            openTab: async () => {
              chatOpens += 1;
              throw new Error('Unexpected Chat open');
            },
          },
        },
      },
    });
    try {
      const application: ApplicationSession = {
        schemaVersion: 1,
        currentProjectId: workspace.projectId,
        currentWorkspaceId: workspace.id,
        currentView: 'standalone-chat',
        standaloneChatStatus: 'ready',
        updatedAt: new Date(0).toISOString(),
      };
      useAppStore.setState({ application, workspaceSession: session });

      const opening = useAppStore.getState().openChatThread(workspace, tab.threadId);

      expect(useAppStore.getState().application?.currentView).toBe('workspace');
      expect({ workspaceReads, chatOpens }).toEqual({ workspaceReads: 0, chatOpens: 0 });
      applicationWrite.resolve({ ...application, currentView: 'workspace' });
      await opening;
      expect(useAppStore.getState().workspaceSession?.activeTabId).toBe(tab.id);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('opens managed agent details in the Sidebar and preserves wider user sizing', async () => {
    const previous = globalThis.window;
    const workspace = {
      id: WORKSPACE_ID,
      projectId: 'project-agent-details',
      path: '/workspace',
      branch: 'main',
      head: '0000000',
      isMainWorktree: true,
      availability: 'available',
    } as ProjectWithWorkspaces['workspaces'][number];
    const agent = {
      id: 'managed-agent-1',
      kind: 'managed',
      workspaceId: WORKSPACE_ID,
      parentThreadId: CHAT_THREAD_ID,
      parentAgentId: null,
      threadId: 'managed-agent-1',
      providerInstanceId: 'claude',
      providerKind: 'claude',
      modelId: 'model',
      title: 'Child task',
      description: 'Inspect the implementation',
      subtitle: null,
      detailMode: 'chat-thread',
      status: 'running',
      progress: null,
      createdAt: new Date(0).toISOString(),
      updatedAt: new Date(0).toISOString(),
    } as ChatAgentDescriptor;
    const writes: WorkspaceSession[] = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            writes.push(next);
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: createWorkspaceSession(WORKSPACE_ID) });
      await useAppStore.getState().openSubagent(workspace, CHAT_THREAD_ID, agent);

      const opened = useAppStore.getState().workspaceSession!;
      const detailTab = opened.tabs.find((tab) => tab.kind === 'subagent');
      expect(detailTab).toBeDefined();
      expect(opened.sidebar.tabIds).toEqual([detailTab!.id]);
      expect(opened.sidebar.activeTabId).toBe(detailTab!.id);
      expect(opened.sidebar.width).toBe(420);
      expect(opened.tabGroups[0]?.previewTabId).toBeNull();

      const existingPreview = insertWorkspacePreviewTab(createWorkspaceSession(WORKSPACE_ID), {
        ...detailTab!,
        id: 'subagent-tab',
      });
      useAppStore.setState({
        workspaceSession: {
          ...existingPreview,
          sidebar: { ...existingPreview.sidebar, visible: false, width: 560 },
        },
      });
      await useAppStore.getState().openSubagent(workspace, CHAT_THREAD_ID, agent);

      const reopened = useAppStore.getState().workspaceSession!;
      expect(reopened.tabGroups[0]?.previewTabId).toBeNull();
      expect(reopened.sidebar.visible).toBeTrue();
      expect(reopened.sidebar.width).toBe(560);
      expect(reopened.sidebar.tabIds).toEqual(['subagent-tab']);
      expect(reopened.sidebar.activeTabId).toBe('subagent-tab');
      expect(writes.at(-1)?.sidebar.width).toBe(560);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('opens a detached managed agent as an independent Chat', async () => {
    const previous = globalThis.window;
    const originalLoadChatThread = useAppStore.getState().loadChatThread;
    const originalOpenChatThread = useAppStore.getState().openChatThread;
    const workspace = terminalProject().workspaces[0]!;
    const agent = {
      id: 'detached-agent-1',
      kind: 'managed',
      workspaceId: workspace.id,
      parentThreadId: CHAT_THREAD_ID,
      parentAgentId: null,
      threadId: 'detached-agent-1',
      providerInstanceId: 'claude',
      providerKind: 'claude',
      modelId: 'model',
      title: 'Detached task',
      description: null,
      subtitle: null,
      detailMode: 'chat-thread',
      status: 'running',
      progress: null,
      createdAt: new Date(0).toISOString(),
      updatedAt: new Date(0).toISOString(),
    } as ChatAgentDescriptor;
    const opened: Array<{ workspaceId: WorkspaceId; threadId: ThreadId }> = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { chat: { manageAgent: async () => agent } } },
    });
    try {
      useAppStore.setState({
        projects: [terminalProject()],
        loadChatThread: async () => undefined,
        openChatThread: async (target, threadId) => {
          opened.push({ workspaceId: target.id, threadId });
        },
      });

      await useAppStore.getState().manageChatAgent({
        action: 'detach',
        parentThreadId: CHAT_THREAD_ID,
        threadId: agent.threadId,
      });

      expect(opened).toEqual([{ workspaceId: WORKSPACE_ID, threadId: agent.threadId }]);
    } finally {
      useAppStore.setState({
        loadChatThread: originalLoadChatThread,
        openChatThread: originalOpenChatThread,
      });
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('reuses the focused preview slot and releases the replaced File state', async () => {
    const previous = globalThis.window;
    const { tab } = fileSession();
    let persisted = insertWorkspacePreviewTab(createWorkspaceSession(WORKSPACE_ID), tab);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          files: {
            read: async () => ({
              kind: 'text',
              content: '',
              size: 0,
              modifiedAt: new Date(0).toISOString(),
              etag: '0-0',
            }),
          },
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: persisted,
        fileWorkingCopies: {
          [tab.id]: {
            owner: 'file',
            workspaceId: WORKSPACE_ID,
            relativePath: tab.relativePath,
            content: '',
            savedContent: '',
            revision: 0,
            savedRevision: 0,
            diskBaseline: BASELINE,
          },
        },
      });
      await useAppStore.getState().openFile('second.ts', 'second.ts');
      const next = useAppStore.getState().workspaceSession!;
      expect(next.tabs.map((candidate) => candidate.id)).toHaveLength(1);
      expect(next.tabs[0]).toMatchObject({ kind: 'file', relativePath: 'second.ts' });
      expect(next.tabGroups[0]?.previewTabId).toBe(next.tabs[0]?.id);
      expect(useAppStore.getState().fileWorkingCopies[tab.id]).toBeUndefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('pins preview File edits and non-empty Chat drafts', async () => {
    const previous = globalThis.window;
    const file = fileSession().tab;
    const chat = chatSession().tab;
    let persisted = insertWorkspacePreviewTab(createWorkspaceSession(WORKSPACE_ID), file);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            persisted = next;
            return next;
          },
          chat: { updateDraft: async () => chatSnapshot(1, 'draft') },
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: persisted,
        fileWorkingCopies: {
          [file.id]: {
            owner: 'file',
            workspaceId: WORKSPACE_ID,
            relativePath: file.relativePath,
            content: '',
            savedContent: '',
            revision: 0,
            savedRevision: 0,
            diskBaseline: BASELINE,
          },
        },
      });
      useAppStore.getState().updateFileWorkingCopy(file.id, 'changed');
      while (persisted.tabGroups[0]?.previewTabId !== null) await Promise.resolve();
      expect(persisted.tabGroups[0]?.previewTabId).toBeNull();

      persisted = insertWorkspacePreviewTab(persisted, chat);
      useAppStore.setState({
        workspaceSession: persisted,
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(),
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'draft');
      while (persisted.tabGroups[0]?.previewTabId !== null) await Promise.resolve();
      await useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      expect(persisted.tabGroups[0]?.previewTabId).toBeNull();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('shows the optimistic user message while a preview Chat is still being pinned', async () => {
    const previous = globalThis.window;
    const { tab } = chatSession();
    const session = insertWorkspacePreviewTab(createWorkspaceSession(WORKSPACE_ID), tab);
    const pin = deferredValue<WorkspaceSession>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async () => pin.promise,
          chat: {
            updateDraft: async () => chatSnapshot(1, 'Hello'),
            send: async ({ commandId }: { commandId: string }) => {
              const message =
                useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.optimisticMessage!;
              const accepted = chatSnapshot(2, '', 'running');
              queueMicrotask(() =>
                useAppStore.getState().applyChatUpdated({
                  eventId: `accepted-${commandId}`,
                  type: 'chat.updated',
                  createdAt: message.createdAt,
                  workspaceId: WORKSPACE_ID,
                  threadId: CHAT_THREAD_ID,
                  sequence: accepted.snapshotSequence,
                  thread: accepted.thread,
                  messages: [message],
                  summaryChange: 'immediate',
                }),
              );
              return { commandId, sequence: accepted.snapshotSequence };
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: session,
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(),
            draft: 'Hello',
            draftDirty: true,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });

      const sending = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);

      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
        mutation: 'send',
        optimisticMessage: { role: 'user', content: 'Hello' },
        draft: '',
        draftDirty: false,
        sendAnchorMessageId: expect.any(String),
      });
      expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toMatchObject({
        followOutput: true,
        anchorOffset: -24,
      });
      await sending;
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.optimisticMessage).toBeUndefined();
      const firstMessage =
        useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot!.messages[0]!;
      useAppStore.setState((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [CHAT_THREAD_ID]: {
            ...state.chatThreads[CHAT_THREAD_ID]!,
            snapshot: { ...chatSnapshot(3), messages: [firstMessage] },
            draft: 'Again',
            status: 'idle',
            mutation: undefined,
          },
        },
      }));
      const secondSend = useAppStore.getState().sendChatMessage(CHAT_THREAD_ID);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.sendAnchorMessageId).toBeDefined();
      expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toMatchObject({
        followOutput: true,
        anchorOffset: -24,
      });
      await secondSend;
      pin.resolve({
        ...session,
        tabGroups: session.tabGroups.map((group) => ({ ...group, previewTabId: null })),
      });
      await Promise.resolve();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('uses one canonical navigation summary for active and loaded Chat metadata', () => {
    const history = WorkspaceAgentSummarySchema.parse({
      kind: 'chat',
      threadId: 'summary-dedup-thread',
      workspaceId: WORKSPACE_ID,
      tabId: null,
      title: 'History title',
      providerKind: 'codex',
      providerInstanceId: 'codex',
      modelId: 'model',
      activity: 'idle',
      createdAt: new Date(0).toISOString(),
      updatedAt: new Date(0).toISOString(),
      sortAt: new Date(0).toISOString(),
      lastResponseAt: null,
      completionId: null,
      sequence: 1,
    });
    const live = {
      ...history,
      title: 'Live title',
      activity: 'waiting-input' as const,
      tabId: 'chat-tab',
      sequence: 2,
    };
    const navigation: WorkspaceAgentNavigation = {
      active: [live],
      items: [history],
      loaded: true,
      visibleCount: 8,
      nextCursor: null,
      loading: false,
    };

    useAgentNavigation.setState({ workspaces: { [WORKSPACE_ID]: navigation } });

    expect(useAppStore.getState().workspaceAgentSummaries).toEqual([live]);
  });

  test('updates replayed Agent state without marking a historical completion unread', () => {
    const replayed = terminalRuntimeSession({
      id: 'terminal-replayed',
      activity: 'done',
      replayed: true,
    });

    useAppStore.getState().applyTerminalEvent({
      type: 'terminal.sessionChanged',
      eventId: 'event-replayed',
      createdAt: new Date(0).toISOString(),
      session: replayed,
    });

    expect(useAppStore.getState().terminalSessions[replayed.id]).toBe(replayed);
    expect(useAppStore.getState().agentCompletionReadIds[replayed.id]).toBeUndefined();
  });

  test('matches Terminal visibility to the rendered workbench, split Groups, Sidebar, and active pane', () => {
    const firstTab = createTerminalTab({
      id: 'terminal-first',
      paneId: 'pane-first',
      createdAt: new Date(0).toISOString(),
    });
    const secondTab = createTerminalTab({
      id: 'terminal-second',
      paneId: 'pane-second',
      createdAt: new Date(0).toISOString(),
    });
    const withFirst = insertWorkspaceTab(createWorkspaceSession(WORKSPACE_ID), firstTab);
    const withSecond = insertWorkspaceTab(withFirst, secondTab);
    const split = moveWorkspaceTab(withSecond, secondTab.id, {
      kind: 'split',
      groupId: withSecond.focusedGroupId,
      direction: 'right',
      groupIdHint: 'terminal-second-group' as WorkspaceSession['focusedGroupId'],
    });
    const firstSession = terminalRuntimeSession({
      id: 'terminal-first-session',
      tabId: firstTab.id,
      paneId: firstTab.activePaneId,
    });
    const visible = { documentVisible: true, windowFocused: true };

    expect(
      isAgentPaneVisible(
        { activeView: 'workbench', application: terminalApplication(), workspaceSession: split },
        firstSession,
        visible,
      ),
    ).toBe(true);
    expect(
      isAgentPaneVisible(
        { activeView: 'settings', application: terminalApplication(), workspaceSession: split },
        firstSession,
        visible,
      ),
    ).toBe(false);
    expect(
      isAgentPaneVisible(
        {
          activeView: 'workbench',
          application: terminalApplication('standalone-chat'),
          workspaceSession: split,
        },
        firstSession,
        visible,
      ),
    ).toBe(false);
    expect(
      isAgentPaneVisible(
        { activeView: 'workbench', application: terminalApplication(), workspaceSession: split },
        firstSession,
        { ...visible, documentVisible: false },
      ),
    ).toBe(false);
    expect(
      isAgentPaneVisible(
        { activeView: 'workbench', application: terminalApplication(), workspaceSession: split },
        { ...firstSession, paneId: 'pane-hidden' as TerminalSession['paneId'] },
        visible,
      ),
    ).toBe(false);

    const sidebar = moveWorkspaceTab(split, firstTab.id, { kind: 'sidebar' });
    expect(
      isAgentPaneVisible(
        { activeView: 'workbench', application: terminalApplication(), workspaceSession: sidebar },
        firstSession,
        visible,
      ),
    ).toBe(true);
    expect(
      isAgentPaneVisible(
        {
          activeView: 'workbench',
          application: terminalApplication(),
          workspaceSession: { ...sidebar, sidebar: { ...sidebar.sidebar, visible: false } },
        },
        firstSession,
        visible,
      ),
    ).toBe(false);
  });

  test('clears unread state only for Agent panes that are currently visible', () => {
    const previousDocument = globalThis.document;
    const tab = createTerminalTab({
      id: 'terminal-tab',
      paneId: 'terminal-pane',
      createdAt: new Date(0).toISOString(),
    });
    const workspaceSession = insertWorkspaceTab(createWorkspaceSession(WORKSPACE_ID), tab);
    const visibleSession = terminalRuntimeSession({ id: 'terminal-visible', activity: 'done' });
    const hiddenSession = terminalRuntimeSession({
      id: 'terminal-hidden',
      activity: 'done',
      tabId: 'terminal-hidden-tab',
      paneId: 'terminal-hidden-pane',
    });
    const visibleSummary = terminalAgentSummary(visibleSession, 'visible-completion');
    const hiddenSummary = terminalAgentSummary(hiddenSession, 'hidden-completion');
    Object.defineProperty(globalThis, 'document', {
      configurable: true,
      value: { hasFocus: () => true, visibilityState: 'visible' },
    });
    try {
      useAppStore.setState({
        activeView: 'workbench',
        application: terminalApplication(),
        workspaceSession,
        terminalSessions: {
          [visibleSession.id]: visibleSession,
          [hiddenSession.id]: hiddenSession,
        },
        workspaceAgentSummaries: [visibleSummary, hiddenSummary],
        agentCompletionReadIds: {},
      });

      useAppStore.getState().clearVisibleAgentUnread();

      expect(useAppStore.getState().agentCompletionReadIds).toEqual({
        [`terminal:${visibleSession.workspaceId}:${visibleSession.paneId}`]: 'visible-completion',
      });
    } finally {
      if (previousDocument === undefined) delete (globalThis as { document?: Document }).document;
      else
        Object.defineProperty(globalThis, 'document', {
          configurable: true,
          value: previousDocument,
        });
    }
  });

  test('opens a notification target from Settings and clears unread only after its pane is visible', async () => {
    const previousWindow = globalThis.window;
    const previousDocument = globalThis.document;
    const tab = createTerminalTab({
      id: 'terminal-tab',
      paneId: 'terminal-pane',
      createdAt: new Date(0).toISOString(),
    });
    const workspaceSession = insertWorkspaceTab(createWorkspaceSession(WORKSPACE_ID), tab);
    const terminalSession = terminalRuntimeSession({
      id: 'terminal-notification',
      activity: 'done',
    });
    const summary = terminalAgentSummary(terminalSession, 'notification-completion');
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateApplicationSession: async (application: ApplicationSession) => application,
          updateWorkspaceSession: async (session: WorkspaceSession) => session,
          listWorkspaceAgentSummaries: async () => [summary],
        },
      },
    });
    Object.defineProperty(globalThis, 'document', {
      configurable: true,
      value: { hasFocus: () => true, visibilityState: 'visible' },
    });
    try {
      useAppStore.setState({
        activeView: 'settings',
        application: terminalApplication('standalone-chat'),
        projects: [terminalProject()],
        workspaceSession,
        terminalSessions: { [terminalSession.id]: terminalSession },
        workspaceAgentSummaries: [summary],
        agentCompletionReadIds: {},
      });

      await useAppStore.getState().activateTerminalPane(WORKSPACE_ID, tab.id, tab.activePaneId);

      expect(useAppStore.getState()).toMatchObject({
        activeView: 'workbench',
        application: { currentView: 'workspace', currentWorkspaceId: WORKSPACE_ID },
        workspaceSession: { activeTabId: tab.id },
        agentCompletionReadIds: {
          [`terminal:${terminalSession.workspaceId}:${terminalSession.paneId}`]:
            'notification-completion',
        },
      });
    } finally {
      if (previousWindow === undefined) delete (globalThis as { window?: Window }).window;
      else
        Object.defineProperty(globalThis, 'window', { configurable: true, value: previousWindow });
      if (previousDocument === undefined) delete (globalThis as { document?: Document }).document;
      else
        Object.defineProperty(globalThis, 'document', {
          configurable: true,
          value: previousDocument,
        });
    }
  });

  test('retains realtime Session updates that arrive while Terminal hydration is pending', async () => {
    const previous = globalThis.window;
    const response = deferredValue<{ sessions: TerminalSession[] }>();
    const baseline = terminalRuntimeSession({
      id: 'terminal-racing',
      activity: 'working',
      statusSequence: 1,
    });
    const realtime = terminalRuntimeSession({
      id: 'terminal-racing',
      activity: 'done',
      statusSequence: 2,
    });
    const untouched = terminalRuntimeSession({ id: 'terminal-untouched', activity: 'idle' });
    const removed = terminalRuntimeSession({ id: 'terminal-removed', activity: 'done' });
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { terminal: { list: async () => response.promise } } },
    });
    try {
      useAppStore.setState({
        terminalSessions: { [baseline.id]: baseline, [removed.id]: removed },
        agentCompletionReadIds: { [removed.id]: 'removed-completion' },
      });
      const loading = useAppStore.getState().loadTerminalSessions();
      useAppStore.getState().applyTerminalEvent({
        type: 'terminal.sessionChanged',
        eventId: 'event-realtime',
        createdAt: new Date(0).toISOString(),
        session: realtime,
      });
      response.resolve({ sessions: [baseline, untouched] });
      await loading;

      expect(useAppStore.getState().terminalSessions[baseline.id]).toBe(realtime);
      expect(useAppStore.getState().terminalSessions[untouched.id]).toBe(untouched);
      expect(useAppStore.getState().terminalSessions[removed.id]).toBeUndefined();
      expect(useAppStore.getState().agentCompletionReadIds[removed.id]).toBe('removed-completion');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('ignores superseded and reset Terminal hydration responses', async () => {
    const previous = globalThis.window;
    const first = deferredValue<{ sessions: TerminalSession[] }>();
    const second = deferredValue<{ sessions: TerminalSession[] }>();
    let request = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          terminal: { list: async () => (++request === 1 ? first.promise : second.promise) },
        },
      },
    });
    try {
      const stale = terminalRuntimeSession({ id: 'terminal-stale', activity: 'idle' });
      const current = terminalRuntimeSession({ id: 'terminal-current', activity: 'working' });
      const firstLoad = useAppStore.getState().loadTerminalSessions();
      const secondLoad = useAppStore.getState().loadTerminalSessions();
      second.resolve({ sessions: [current] });
      await secondLoad;
      first.resolve({ sessions: [stale] });
      await firstLoad;
      expect(Object.values(useAppStore.getState().terminalSessions)).toEqual([current]);

      const resetResponse = deferredValue<{ sessions: TerminalSession[] }>();
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: { hearth: { terminal: { list: async () => resetResponse.promise } } },
      });
      const resetLoad = useAppStore.getState().loadTerminalSessions();
      useAppStore.getState().resetTerminalSessions();
      resetResponse.resolve({ sessions: [stale] });
      await resetLoad;
      expect(useAppStore.getState().terminalSessions).toEqual({});
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('keeps the latest Chat draft while an earlier save is in flight', async () => {
    const previous = globalThis.window;
    const firstWrite = deferredValue<ChatThreadSnapshot>();
    const writes: string[] = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            updateDraft: async ({ draft }: { draft: string }) => {
              writes.push(draft);
              if (writes.length === 1) return firstWrite.promise;
              return chatSnapshot(writes.length, draft);
            },
          },
        },
      },
    });
    try {
      const snapshot = chatSnapshot();
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot,
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'first');
      const saving = useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      while (writes.length === 0) await Promise.resolve();
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'latest');
      firstWrite.resolve(chatSnapshot(1, 'first'));
      await saving;

      expect(writes).toEqual(['first', 'latest']);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
        draft: 'latest',
        draftDirty: false,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('ignores Composer edits while an empty Chat is moving between Workspaces', () => {
    const snapshot = chatSnapshot();
    useAppStore.setState({
      workspaceSession: chatSession().session,
      chatThreads: {
        [CHAT_THREAD_ID]: {
          snapshot,
          draft: 'before',
          draftDirty: false,
          draftSaving: false,
          loading: false,
          status: 'idle',
          observedSequence: 0,
          mutation: 'move',
        },
      },
    });

    useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'after');

    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
      draft: 'before',
      draftDirty: false,
      mutation: 'move',
    });
  });

  test('preserves a newer structured document while an identical text draft is saving', async () => {
    const previous = globalThis.window;
    const first = deferredValue<ChatThreadSnapshot>();
    const documents: unknown[] = [];
    const initial = { version: 1 as const, contexts: [], images: [] };
    const latest = {
      ...initial,
      contexts: [
        {
          id: '165e3d2f-6237-44b8-a8a0-a9d3e96b9dc6',
          kind: 'file' as const,
          label: 'file.ts',
          text: 'File: file.ts',
        },
      ],
    };
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            updateDraft: async ({ document }: { document: typeof initial }) => {
              documents.push(document);
              const snapshot = chatSnapshot(documents.length, 'same');
              return documents.length === 1
                ? first.promise
                : { ...snapshot, thread: { ...snapshot.thread, draftDocument: document } };
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(),
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'same', initial);
      const saving = useAppStore.getState().flushChatDraft(CHAT_THREAD_ID);
      while (!documents.length) await Promise.resolve();
      useAppStore.getState().setChatDraft(CHAT_THREAD_ID, 'same', latest);
      const snapshot = chatSnapshot(1, 'same');
      first.resolve({ ...snapshot, thread: { ...snapshot.thread, draftDocument: initial } });
      await saving;
      expect(documents).toEqual([initial, latest]);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draftDocument).toEqual(latest);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('retains a dirty Chat draft while global events refresh its Snapshot', async () => {
    const previous = globalThis.window;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: { getThread: async () => chatSnapshot(1, 'stale Runtime draft', 'running') },
        },
      },
    });
    try {
      const snapshot = chatSnapshot();
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot,
            draft: 'local draft',
            draftDirty: true,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      useAppStore.getState().applyChatUpdated({
        eventId: 'chat-event',
        type: 'chat.updated',
        createdAt: new Date(1).toISOString(),
        workspaceId: WORKSPACE_ID,
        threadId: CHAT_THREAD_ID,
        sequence: 1,
        thread: chatSnapshot(1, 'stale Runtime draft', 'running').thread,
        summaryChange: 'immediate',
      });

      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
        draft: 'local draft',
        draftDirty: true,
        status: 'running',
        observedSequence: 1,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('applies a live Chat patch without reading another snapshot', async () => {
    const previous = globalThis.window;
    let reads = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            getThread: () => {
              reads += 1;
              return Promise.resolve(chatSnapshot());
            },
          },
        },
      },
    });
    try {
      const snapshot = chatSnapshot();
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot,
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      useAppStore.getState().applyChatUpdated({
        eventId: 'chat-event-2',
        type: 'chat.updated',
        createdAt: new Date(2).toISOString(),
        workspaceId: WORKSPACE_ID,
        threadId: CHAT_THREAD_ID,
        sequence: 2,
        thread: chatSnapshot(2, '', 'running').thread,
        agents: [
          {
            id: 'subagent-1',
            kind: 'provider',
            workspaceId: WORKSPACE_ID,
            parentThreadId: CHAT_THREAD_ID,
            parentAgentId: null,
            threadId: null,
            providerInstanceId: null,
            providerKind: 'claude',
            modelId: null,
            title: 'Inspect project',
            description: 'Inspect project',
            detailMode: 'provider-timeline',
            status: 'running',
            progress: null,
            createdAt: new Date(1).toISOString(),
            updatedAt: new Date(2).toISOString(),
          },
        ],
        summaryChange: 'response',
      });

      expect(reads).toBe(0);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.snapshotSequence).toBe(
        2,
      );
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.agents).toMatchObject([
        { id: 'subagent-1', status: 'running' },
      ]);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('keeps an invalidated Chat snapshot incomplete until an authoritative read catches up', async () => {
    const previous = globalThis.window;
    const response = deferredValue<ChatThreadSnapshot>();
    let reads = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            getThread: () => {
              reads += 1;
              return response.promise;
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(1),
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 1,
          },
        },
      });

      useAppStore.getState().applyChatUpdated({
        eventId: 'invalidating-event',
        type: 'chat.updated',
        createdAt: new Date(2).toISOString(),
        workspaceId: WORKSPACE_ID,
        threadId: CHAT_THREAD_ID,
        sequence: 2,
        thread: chatSnapshot(2, '', 'running').thread,
        invalidate: true,
        summaryChange: 'response',
      });

      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
        observedSequence: 2,
        requiredSnapshotSequence: 2,
        snapshot: { snapshotSequence: 1 },
      });
      const loading = useAppStore.getState().loadChatThread(CHAT_THREAD_ID);
      expect(reads).toBe(1);
      response.resolve(chatSnapshot(2, '', 'running'));
      await loading;
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
        observedSequence: 2,
        snapshot: { snapshotSequence: 2 },
      });
      expect(
        useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.requiredSnapshotSequence,
      ).toBeUndefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('reloads when an event overtakes the initial Chat snapshot', async () => {
    const previous = globalThis.window;
    const firstRead = deferredValue<ChatThreadSnapshot>();
    const secondRead = deferredValue<ChatThreadSnapshot>();
    let reads = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: { getThread: () => (++reads === 1 ? firstRead.promise : secondRead.promise) },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
          },
        },
      });
      const loading = useAppStore.getState().loadChatThread(CHAT_THREAD_ID);
      while (reads === 0) await Promise.resolve();

      const message = ChatMessageSchema.parse({
        id: 'racing-message',
        threadId: CHAT_THREAD_ID,
        role: 'assistant',
        content: 'new response',
        status: 'done',
        createdAt: new Date(2).toISOString(),
        updatedAt: new Date(2).toISOString(),
      });
      const current = chatSnapshot(2, '', 'idle');
      useAppStore.getState().applyChatUpdated({
        eventId: 'racing-event',
        type: 'chat.updated',
        createdAt: new Date(2).toISOString(),
        workspaceId: WORKSPACE_ID,
        threadId: CHAT_THREAD_ID,
        sequence: 2,
        thread: current.thread,
        messages: [message],
        summaryChange: 'response',
      });
      firstRead.resolve(chatSnapshot(1));
      while (reads < 2) await Promise.resolve();
      secondRead.resolve({ ...current, messages: [message] });
      await loading;

      expect(reads).toBe(2);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot).toMatchObject({
        snapshotSequence: 2,
        messages: [{ id: message.id, content: 'new response' }],
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test.each(['idle', 'running'] as const)(
    'serializes independent Chat configuration updates while %s',
    async (status) => {
      const previous = globalThis.window;
      const firstUpdate = deferredValue<ChatThreadSnapshot>();
      const requests: Array<{
        threadId: ThreadId;
        providerInstanceId: ProviderInstanceId;
        modelId: string;
        modelOptions: Record<string, string | number | boolean>;
        runtimeMode: RuntimeMode;
        interactionMode: 'default' | 'plan';
        autoAcceptPermissions: boolean;
      }> = [];
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            chat: {
              updateConfiguration: async (input: (typeof requests)[number]) => {
                requests.push(input);
                if (requests.length === 1) return firstUpdate.promise;
                return {
                  ...chatSnapshot(2),
                  thread: {
                    ...chatSnapshot(2).thread,
                    providerInstanceId: input.providerInstanceId,
                    modelId: input.modelId,
                    modelOptions: input.modelOptions,
                    runtimeMode: input.runtimeMode,
                    interactionMode: input.interactionMode,
                    autoAcceptPermissions: input.autoAcceptPermissions,
                  },
                };
              },
            },
          },
        },
      });
      try {
        const providerInstanceId = 'provider-chat-store' as ProviderInstanceId;
        const snapshot = chatSnapshot();
        snapshot.thread.status = status;
        snapshot.thread.providerInstanceId = providerInstanceId;
        snapshot.thread.modelId = 'model-a';
        snapshot.thread.modelOptions = { reasoningEffort: 'low' };
        useAppStore.setState({
          chatThreads: {
            [CHAT_THREAD_ID]: {
              snapshot,
              draft: '',
              draftDirty: false,
              draftSaving: false,
              loading: false,
              status,
              observedSequence: 0,
            },
          },
        });

        const modelUpdate = useAppStore.getState().configureChatThread(CHAT_THREAD_ID, {
          field: 'model',
          selection: {
            instanceId: providerInstanceId,
            model: 'model-b',
            options: { reasoningEffort: 'high' },
          },
        });
        while (requests.length === 0) await Promise.resolve();
        const runtimeUpdate = useAppStore.getState().configureChatThread(CHAT_THREAD_ID, {
          field: 'runtimeMode',
          value: 'codex-full-access',
        });
        const autoAcceptUpdate = useAppStore.getState().configureChatThread(CHAT_THREAD_ID, {
          field: 'autoAcceptPermissions',
          value: true,
        });

        expect(requests).toHaveLength(1);
        expect(
          useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.configurationPendingFields,
        ).toEqual(['model', 'runtimeMode', 'autoAcceptPermissions']);

        const firstSnapshot = chatSnapshot(1);
        firstSnapshot.thread.providerInstanceId = providerInstanceId;
        firstSnapshot.thread.modelId = 'model-b';
        firstSnapshot.thread.modelOptions = { reasoningEffort: 'high' };
        firstUpdate.resolve(firstSnapshot);
        while (requests.length < 2) await Promise.resolve();
        await Promise.all([modelUpdate, runtimeUpdate, autoAcceptUpdate]);

        expect(requests.at(-1)).toMatchObject({
          providerInstanceId,
          modelId: 'model-b',
          modelOptions: { reasoningEffort: 'high' },
          runtimeMode: 'codex-full-access',
          autoAcceptPermissions: true,
        });
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
          mutation: undefined,
          configurationPendingFields: undefined,
        });
      } finally {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    },
  );

  test('keeps running turn settings and restores saved choices after a configuration failure', async () => {
    const previous = globalThis.window;
    const snapshot = chatSnapshot();
    snapshot.thread.status = 'running';
    snapshot.thread.providerInstanceId = 'provider-chat-store' as ProviderInstanceId;
    snapshot.thread.modelId = 'model-a';
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            updateConfiguration: async () => {
              throw new Error('Configuration unavailable');
            },
            getThread: async () => snapshot,
          },
        },
      },
    });
    try {
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot,
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'running',
            observedSequence: 0,
          },
        },
      });
      await useAppStore.getState().configureChatThread(CHAT_THREAD_ID, {
        field: 'runtimeMode',
        value: 'codex-full-access',
      });
      const state = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!;
      expect(state.snapshot?.thread.runtimeMode).toBe(snapshot.thread.runtimeMode);
      expect(state.snapshot?.thread.status).toBe('running');
      expect(state.mutation).toBeUndefined();
      expect(state.configurationPendingFields).toBeUndefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('retains a Chat Timeline anchor independently from its mounted View', () => {
    useAppStore.getState().setChatScroll(CHAT_THREAD_ID, {
      followOutput: false,
      anchorId: 'message:assistant-1',
      anchorOffset: 24,
    });
    useAppStore.setState({ activeView: 'settings' });

    expect(useAppStore.getState().chatScrollByThread[CHAT_THREAD_ID]).toEqual({
      followOutput: false,
      anchorId: 'message:assistant-1',
      anchorOffset: 24,
    });
  });

  test('retains code block view state while a Runtime refresh replaces the Thread snapshot', async () => {
    const previous = globalThis.window;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { chat: { getThread: async () => chatSnapshot(1) } } },
    });
    try {
      const scrollPositions = new Map([['assistant-1:body:24', 184]]);
      useAppStore.setState({
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot: chatSnapshot(),
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 0,
            wrappedCodeBlocks: ['assistant-1:body:24'],
            codeBlockScrollLeft: scrollPositions,
          },
        },
      });
      useAppStore.getState().applyChatUpdated({
        eventId: 'code-wrap-refresh',
        type: 'chat.updated',
        createdAt: new Date(1).toISOString(),
        workspaceId: WORKSPACE_ID,
        threadId: CHAT_THREAD_ID,
        sequence: 1,
        thread: chatSnapshot(1).thread,
        summaryChange: 'none',
      });

      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.wrappedCodeBlocks).toEqual([
        'assistant-1:body:24',
      ]);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.codeBlockScrollLeft).toBe(
        scrollPositions,
      );
      expect(
        useAppStore
          .getState()
          .chatThreads[CHAT_THREAD_ID]?.codeBlockScrollLeft?.get('assistant-1:body:24'),
      ).toBe(184);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('persists a dismissed Plan and clears the optimistic marker after refresh', async () => {
    const previous = globalThis.window;
    const messageId = 'plan-message' as ChatMessageId;
    const initial = chatSnapshot();
    const dismissed: ChatThreadSnapshot = {
      ...initial,
      snapshotSequence: 1,
      thread: { ...initial.thread, dismissedPlanMessageIds: [messageId] },
      activePlan: undefined,
    };
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            action: async () => {
              queueMicrotask(() =>
                useAppStore.getState().applyChatUpdated({
                  eventId: 'plan-dismissed',
                  type: 'chat.updated',
                  createdAt: new Date(1).toISOString(),
                  workspaceId: WORKSPACE_ID,
                  threadId: CHAT_THREAD_ID,
                  sequence: 1,
                  thread: dismissed.thread,
                  summaryChange: 'immediate',
                }),
              );
              return { action: 'plan.dismiss', sequence: 1 };
            },
          },
        },
      },
    });
    useAppStore.setState({
      chatThreads: {
        [CHAT_THREAD_ID]: {
          snapshot: initial,
          draft: '',
          draftDirty: false,
          draftSaving: false,
          loading: false,
          status: 'idle',
          observedSequence: 0,
        },
      },
    });
    try {
      const operation = useAppStore.getState().dismissChatPlan(CHAT_THREAD_ID, messageId);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.dismissedPlanMessageId).toBe(
        messageId,
      );
      await operation;
      expect(
        useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.thread
          .dismissedPlanMessageIds,
      ).toEqual([messageId]);
      expect(
        useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.dismissedPlanMessageId,
      ).toBeUndefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('closes only the Chat view without querying or interrupting its background Thread', async () => {
    const previous = globalThis.window;
    const { session, tab } = chatSession();
    let persisted = session;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            getThread: async () => {
              throw new Error('Runtime unavailable');
            },
            interrupt: async () => {
              throw new Error('Runtime unavailable');
            },
          },
          getWorkspaceSession: async () => persisted,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: session });
      await useAppStore.getState().closeTab(tab.id);
      expect(useAppStore.getState().chatCloseConfirmation).toBeUndefined();
      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(0);
      expect(persisted.tabs).toHaveLength(0);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('reuses a recently closed Chat snapshot without another read', async () => {
    const previous = globalThis.window;
    const { session, tab } = chatSession();
    let persisted = session;
    let reads = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            getThread: async () => {
              reads += 1;
              return chatSnapshot(1);
            },
          },
          getWorkspaceSession: async () => persisted,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      const snapshot = chatSnapshot(1);
      useAppStore.setState({
        workspaceSession: session,
        chatThreads: {
          [CHAT_THREAD_ID]: {
            snapshot,
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
            observedSequence: 1,
          },
        },
      });

      await useAppStore.getState().closeTab(tab.id);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot).toBe(snapshot);
      await useAppStore.getState().loadChatThread(CHAT_THREAD_ID);
      expect(reads).toBe(0);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('handles an atomic Chat Tab creation failure without changing the Workspace', async () => {
    const previous = globalThis.window;
    const { session } = chatSession();
    const emptySession = withTabs(session, []);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            createTab: async () => {
              throw new Error('Atomic create failed');
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: emptySession });
      await useAppStore.getState().createTab('chat');
      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(0);
      expect(useAppStore.getState().workspaceError).toBe('Atomic create failed');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('adopts an atomically created Chat Tab and Thread Snapshot together', async () => {
    const previous = globalThis.window;
    const { session } = chatSession();
    const emptySession = withTabs(session, []);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            createTab: async (input: { tabId: string }) => ({
              workspaceSession: withTabs(
                emptySession,
                [{ ...session.tabs[0]!, id: input.tabId }],
                input.tabId,
              ),
              snapshot: chatSnapshot(),
            }),
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: emptySession });
      await useAppStore.getState().createTab('chat');

      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(1);
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.thread.id).toBe(
        CHAT_THREAD_ID,
      );
      expect(useAppStore.getState().workspaceError).toBeUndefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('does not persist a redundant activation after importing an already-active Chat Tab', async () => {
    const previous = globalThis.window;
    const { session, tab } = chatSession();
    const emptySession = withTabs(session, []);
    let writes = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            importProviderHistory: async (input: { tabId: string }) => ({
              workspaceSession: withTabs(emptySession, [{ ...tab, id: input.tabId }], input.tabId),
              snapshot: chatSnapshot(),
            }),
          },
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            writes += 1;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: emptySession });

      await Promise.race([
        useAppStore
          .getState()
          .importProviderHistory(
            WORKSPACE_ID,
            'codex' as ProviderInstanceId,
            'native-session',
            emptySession.focusedGroupId,
          ),
        new Promise<never>((_, reject) => {
          globalThis.setTimeout(() => reject(new Error('Agent history import timed out.')), 250);
        }),
      ]);

      expect(useAppStore.getState().workspaceSession?.activeTabId).toBe(
        useAppStore.getState().workspaceSession?.tabs[0]?.id,
      );
      expect(writes).toBe(0);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('creates a Provider Terminal in the requested Tab Group through the Runtime transaction', async () => {
    const previous = globalThis.window;
    const { session } = chatSession();
    const emptySession = withTabs(session, []);
    let received: Record<string, unknown> | undefined;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          terminal: {
            createProviderTab: async (input: {
              tabId: string;
              paneId: string;
              targetGroupId: string;
              providerInstanceId: string;
            }) => {
              received = input;
              const tab = createTerminalTab({
                id: input.tabId,
                paneId: input.paneId,
                title: 'Codex',
              });
              return {
                workspaceSession: insertWorkspaceTab(
                  emptySession,
                  tab,
                  input.targetGroupId as never,
                ),
              };
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: emptySession });
      await useAppStore
        .getState()
        .createProviderTerminal('codex' as ProviderInstanceId, emptySession.focusedGroupId);

      expect(received).toMatchObject({
        workspaceId: emptySession.workspaceId,
        targetGroupId: emptySession.focusedGroupId,
        providerInstanceId: 'codex',
      });
      expect(useAppStore.getState().workspaceSession?.tabs[0]).toMatchObject({
        kind: 'terminal',
        title: 'Codex',
      });
      expect(useAppStore.getState().workspaceSession?.tabGroups[0]?.activeTabId).toBe(
        useAppStore.getState().workspaceSession?.tabs[0]?.id,
      );
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('opens original website URLs in focused Browser tabs without losing concurrent additions', async () => {
    const previous = globalThis.window;
    const { session, tab: chat } = chatSession();
    let persisted = session;
    let writes = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            writes++;
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: session });
      for (const url of ['file:///tmp/a', 'javascript:alert(1)', 'https://user:pass@example.com'])
        await useAppStore.getState().openBrowserUrl(url);
      expect(writes).toBe(0);
      const first = 'https://example.com/design?file=Trip+Detail+v2#add-stop';
      const second = 'https://example.com/other';
      await Promise.all([
        useAppStore.getState().openBrowserUrl(first),
        useAppStore.getState().openBrowserUrl(second),
      ]);
      expect(persisted.tabs.find((tab) => tab.id === chat.id)).toEqual(chat);
      const browsers = persisted.tabs.filter((tab): tab is BrowserTab => tab.kind === 'browser');
      expect(browsers.map((tab) => tab.url)).toEqual([first, second]);
      expect(new Set(browsers.map((tab) => tab.id)).size).toBe(2);
      expect(
        browsers.every(
          (tab) =>
            tab.status === 'ready' &&
            tab.profileId === 'default' &&
            tab.workspaceId === session.workspaceId,
        ),
      ).toBe(true);
      const group = persisted.tabGroups.find((group) => group.id === session.focusedGroupId)!;
      expect(group.tabIds).toEqual([chat.id, ...browsers.map((tab) => tab.id)]);
      expect(group.activeTabId).toBe(browsers[1]!.id);
      expect(useAppStore.getState().workspaceSession).toEqual(persisted);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('creates and updates a reconstructable Browser tab', async () => {
    const previous = globalThis.window;
    const { session } = chatSession();
    let persisted = withTabs(session, []);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: persisted });
      await useAppStore.getState().createTab('browser');
      const created = useAppStore.getState().workspaceSession?.tabs[0] as BrowserTab;
      expect(created).toMatchObject({
        kind: 'browser',
        status: 'ready',
        url: 'about:blank',
        profileId: 'default',
        zoom: 1,
      });

      await useAppStore
        .getState()
        .updateBrowserTab(created.id, { url: 'https://example.com/', zoom: 1.25 });
      expect(persisted.tabs[0]).toMatchObject({
        id: created.id,
        url: 'https://example.com/',
        zoom: 1.25,
      });
      expect(persisted.browser.recentEntries).toEqual([{ url: 'https://example.com/' }]);

      await useAppStore.getState().updateBrowserTab(created.id, {
        title: 'Example',
        faviconUrl: 'https://example.com/favicon.ico',
      });
      expect(persisted.browser.recentEntries).toEqual([
        {
          url: 'https://example.com/',
          title: 'Example',
          faviconUrl: 'https://example.com/favicon.ico',
        },
      ]);

      await useAppStore.getState().updateBrowserTab(created.id, { url: 'https://second.example/' });
      expect(persisted.tabs[0]).not.toHaveProperty('faviconUrl');
      expect(persisted.browser.recentEntries).toEqual([
        { url: 'https://second.example/' },
        {
          url: 'https://example.com/',
          title: 'Example',
          faviconUrl: 'https://example.com/favicon.ico',
        },
      ]);

      await useAppStore.getState().removeBrowserRecentEntry('https://example.com/');
      expect(persisted.browser.recentEntries).toEqual([{ url: 'https://second.example/' }]);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('removes a Browser tab immediately while its guest closes in the background', async () => {
    const previous = globalThis.window;
    const { session } = chatSession();
    const tab: BrowserTab = {
      id: 'browser-tab',
      kind: 'browser',
      title: 'Example',
      status: 'ready',
      workspaceId: WORKSPACE_ID,
      url: 'https://example.com/',
      profileId: 'default',
      viewport: { mode: 'fill' },
      zoom: 1,
      colorScheme: 'system',
      createdAt: new Date(0).toISOString(),
    };
    const events: string[] = [];
    const guestClose = deferred();
    const browserSession = withTabs(session, [tab], tab.id);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          browser: {
            closeTab: async () => {
              events.push('guest-closed');
              await guestClose.promise;
              return null;
            },
          },
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            events.push('workspace-updated');
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: browserSession });
      const closing = useAppStore.getState().closeTab(tab.id);

      expect(useAppStore.getState().pendingTabClosures).toEqual({ [tab.id]: true });
      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(0);
      guestClose.resolve();
      await closing;

      expect(events).toEqual(['guest-closed', 'workspace-updated']);
      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(0);
      expect(useAppStore.getState().pendingTabClosures).toEqual({});
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('removes a Browser tab when its guest was already destroyed', async () => {
    const previous = globalThis.window;
    const { session } = chatSession();
    const tab: BrowserTab = {
      id: 'destroyed-browser-tab',
      kind: 'browser',
      title: 'Example',
      status: 'ready',
      workspaceId: WORKSPACE_ID,
      url: 'https://example.com/',
      profileId: 'default',
      viewport: { mode: 'fill' },
      zoom: 1,
      colorScheme: 'system',
      createdAt: new Date(0).toISOString(),
    };
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          browser: {
            closeTab: async () => {
              throw new Error('Browser guest is not available.');
            },
          },
          updateWorkspaceSession: async (next: WorkspaceSession) => next,
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: withTabs(session, [tab], tab.id) });
      await useAppStore.getState().closeTab(tab.id);

      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(0);
      expect(useAppStore.getState().workspaceError).toBeUndefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('keeps a Terminal Tab visible while foreground-process confirmation is pending', async () => {
    const previous = globalThis.window;
    const tab = createTerminalTab({
      id: 'terminal-confirm',
      paneId: 'pane-confirm',
      createdAt: new Date(0).toISOString(),
    });
    const session = withTabs(createWorkspaceSession(WORKSPACE_ID), [tab], tab.id);
    const closeResult = deferredValue<{
      status: 'confirmation-required';
      processes: Array<{
        sessionId: string;
        requiresConfirmation: true;
        processName: string;
        cwd: string;
      }>;
    }>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          terminal: {
            closeTab: async () => closeResult.promise,
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: session });

      const closing = useAppStore.getState().closeTab(tab.id);

      // The Tab must not disappear (and reappear) while awaiting the confirmation check,
      // otherwise the Tab strip flickers before the confirm dialog opens.
      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(1);
      expect(useAppStore.getState().pendingTabClosures).toEqual({});
      closeResult.resolve({
        status: 'confirmation-required',
        processes: [
          {
            sessionId: 'session-confirm',
            requiresConfirmation: true,
            processName: 'vim',
            cwd: '/workspace',
          },
        ],
      });
      await closing;

      expect(useAppStore.getState().pendingTabClosures).toEqual({});
      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(1);
      expect(useAppStore.getState().terminalCloseConfirmation?.tabId).toBe(tab.id);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('leaves concurrent Workspace changes untouched when Terminal close needs confirmation', async () => {
    const previous = globalThis.window;
    const terminal = createTerminalTab({
      id: 'terminal-confirm-concurrent',
      paneId: 'pane-confirm-concurrent',
      createdAt: new Date(0).toISOString(),
    });
    const initial = withTabs(createWorkspaceSession(WORKSPACE_ID), [terminal], terminal.id);
    const closeResult = deferredValue<{
      status: 'confirmation-required';
      processes: Array<{
        sessionId: string;
        requiresConfirmation: true;
        processName: string;
        cwd: string;
      }>;
    }>();
    let persisted = initial;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          terminal: { closeTab: async () => closeResult.promise },
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: initial });
      const closing = useAppStore.getState().closeTab(terminal.id);
      const file: FileTab = { ...fileSession().tab, id: 'file-created-during-close' };
      const concurrent = insertWorkspaceTab(useAppStore.getState().workspaceSession!, file);
      useAppStore.setState({
        workspaceSession: { ...concurrent, sidebar: { ...concurrent.sidebar, width: 444 } },
      });

      closeResult.resolve({
        status: 'confirmation-required',
        processes: [
          {
            sessionId: 'session-confirm',
            requiresConfirmation: true,
            processName: 'vim',
            cwd: '/workspace',
          },
        ],
      });
      await closing;

      // Since the Terminal was never removed while awaiting confirmation, the concurrent
      // insert of `file` is preserved untouched and nothing was persisted to disk.
      expect(useAppStore.getState().workspaceSession?.tabs.map(({ id }) => id)).toEqual([
        terminal.id,
        file.id,
      ]);
      expect(useAppStore.getState().workspaceSession).toMatchObject({
        activeTabId: file.id,
        sidebar: { width: 444 },
      });
      expect(persisted.tabs.map(({ id }) => id)).toEqual([terminal.id]);
      expect(useAppStore.getState().terminalCloseConfirmation?.tabId).toBe(terminal.id);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('persists a Terminal deletion after another Workspace becomes active', async () => {
    const previous = globalThis.window;
    const terminal = createTerminalTab({
      id: 'terminal-close-inactive',
      paneId: 'pane-close-inactive',
      createdAt: new Date(0).toISOString(),
    });
    const initial = withTabs(createWorkspaceSession(WORKSPACE_ID), [terminal], terminal.id);
    const otherWorkspaceId = 'workspace-after-terminal-close' as WorkspaceId;
    const otherSession = createWorkspaceSession(otherWorkspaceId);
    const closeResult = deferredValue<{ status: 'closed'; sessionIds: string[]; forced: false }>();
    let persisted = initial;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          terminal: { closeTab: async () => closeResult.promise },
          getWorkspaceSession: async (workspaceId: WorkspaceId) =>
            workspaceId === WORKSPACE_ID ? persisted : otherSession,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            if (next.workspaceId === WORKSPACE_ID) persisted = next;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: initial });
      const closing = useAppStore.getState().closeTab(terminal.id);

      // The Tab stays put until the foreground-process check resolves.
      expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(1);
      useAppStore.setState({ workspaceSession: otherSession });
      closeResult.resolve({ status: 'closed', sessionIds: [], forced: false });
      await closing;

      expect(persisted.tabs).toHaveLength(0);
      expect(useAppStore.getState().workspaceSession).toBe(otherSession);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('waits for background Tab cleanup before allowing application shutdown', async () => {
    const previous = globalThis.window;
    const { session } = chatSession();
    const tab: BrowserTab = {
      id: 'browser-close-during-shutdown',
      kind: 'browser',
      title: 'Example',
      status: 'ready',
      workspaceId: WORKSPACE_ID,
      url: 'https://example.com/',
      profileId: 'default',
      viewport: { mode: 'fill' },
      zoom: 1,
      colorScheme: 'system',
      createdAt: new Date(0).toISOString(),
    };
    const guestClose = deferred();
    const responses: Array<{ requestId: number; proceed: boolean }> = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          browser: {
            closeTab: async () => {
              await guestClose.promise;
              return null;
            },
          },
          updateWorkspaceSession: async (next: WorkspaceSession) => next,
          listDirtyWorkspaceDrafts: async () => [],
          lifecycle: {
            respondToClose: (requestId: number, proceed: boolean) =>
              responses.push({ requestId, proceed }),
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: withTabs(session, [tab], tab.id) });
      const closingTab = useAppStore.getState().closeTab(tab.id);
      const closingApplication = useAppStore
        .getState()
        .requestApplicationClose({ requestId: 19, isQuitting: true });
      await Promise.resolve();
      expect(responses).toHaveLength(0);

      guestClose.resolve();
      await Promise.all([closingTab, closingApplication]);

      expect(responses).toEqual([{ requestId: 19, proceed: true }]);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('derives commit-message model availability from shared ready Provider state', () => {
    const entry = {
      config: { instanceId: 'codex', enabled: true },
      snapshot: {
        status: 'error',
        models: [{ availability: 'available' }],
      },
    } as ProviderSettingsEntry;
    const state = {
      providerApplicationSettings: {
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise subject.',
      },
      providerEntries: [entry],
    } as Pick<
      ReturnType<typeof useAppStore.getState>,
      'providerApplicationSettings' | 'providerEntries'
    >;

    expect(hasOperationalCommitMessageModel(state)).toBe(false);
    state.providerEntries = [{ ...entry, snapshot: { ...entry.snapshot!, status: 'ready' } }];
    expect(hasOperationalCommitMessageModel(state)).toBe(true);
    state.providerApplicationSettings = {
      ...state.providerApplicationSettings!,
      chatTitleModel: null,
      commitMessageModel: null,
    };
    expect(hasOperationalCommitMessageModel(state)).toBe(false);
  });

  test('uses Runtime-owned Provider Terminal readiness from change events', () => {
    const entry = {
      config: { instanceId: 'codex', enabled: true },
      snapshot: { status: 'checking' },
      terminalLaunchable: false,
    } as ProviderSettingsEntry;
    useAppStore.setState({ providerEntries: [entry] });

    useAppStore.getState().applyProviderChanged({
      providerInstanceId: 'codex',
      payload: {
        snapshot: { ...entry.snapshot!, status: 'ready' },
        terminalLaunchable: false,
        applicationSettings: {
          checkForUpdates: true,
          defaultChatModel: null,
          chatTitleModel: null,
          commitMessageModel: null,
          commitMessagePrompt: 'Write a concise subject.',
        },
        maintenance: { methods: [], latestVersion: null, updateAvailable: false, checking: false },
      },
    } as ProviderChangedEvent);

    expect(useAppStore.getState().providerEntries[0]?.snapshot?.status).toBe('ready');
    expect(useAppStore.getState().providerEntries[0]?.terminalLaunchable).toBeFalse();
    expect(useAppStore.getState().providerEntries[0]?.maintenance.updateAvailable).toBeFalse();

    useAppStore.getState().applyProviderChanged({
      providerInstanceId: 'codex',
      payload: {
        snapshot: { ...entry.snapshot!, status: 'unauthenticated' },
        terminalLaunchable: true,
        applicationSettings: {
          checkForUpdates: true,
          defaultChatModel: null,
          chatTitleModel: null,
          commitMessageModel: null,
          commitMessagePrompt: 'Write a concise subject.',
        },
        maintenance: { methods: [], latestVersion: null, updateAvailable: false, checking: false },
      },
    } as ProviderChangedEvent);
    expect(useAppStore.getState().providerEntries[0]?.snapshot?.status).toBe('unauthenticated');
    expect(useAppStore.getState().providerEntries[0]?.terminalLaunchable).toBeTrue();
  });

  test('command completion updates one host without clearing commands running elsewhere', () => {
    const initial = terminalProject();
    const workspace = {
      ...initial.workspaces[0]!,
      id: 'run-remote' as WorkspaceId,
      bindingId: 'run-binding',
    };
    const otherWorkspace = {
      ...workspace,
      id: 'run-other' as WorkspaceId,
      bindingId: 'other-run-binding',
    };
    const project = {
      ...initial,
      workspaces: [...initial.workspaces, workspace, otherWorkspace],
      hostBindings: [
        { id: 'run-binding', host: { kind: 'ssh', connectionProfileId: 'run-host' } },
        { id: 'other-run-binding', host: { kind: 'ssh', connectionProfileId: 'other-run-host' } },
      ],
    } as ProjectWithWorkspaces;
    const makeRun = (workspaceId: WorkspaceId) =>
      ScriptRunSchema.parse({
        id: crypto.randomUUID(),
        scriptId: crypto.randomUUID(),
        projectId: initial.project.id,
        workspaceId,
        name: 'Check',
        state: 'running',
        tabId: crypto.randomUUID(),
        paneId: crypto.randomUUID(),
        createdAt: new Date(0).toISOString(),
        updatedAt: new Date(0).toISOString(),
      });
    const local = makeRun(initial.workspaces[0]!.id);
    const remote = makeRun(workspace.id);
    const other = makeRun(otherWorkspace.id);
    useAppStore.setState({ projects: [project], scriptRuns: [local, remote, other] });
    const event = ScriptRunsChangedEventSchema.parse({
      type: 'script.runs.changed',
      eventId: crypto.randomUUID(),
      createdAt: new Date(0).toISOString(),
      runs: [],
      host: { kind: 'ssh', connectionProfileId: 'run-host' },
    });
    useAppStore.getState().applyScriptRunsChanged(event);
    expect(useAppStore.getState().scriptRuns.map((run) => run.id)).toEqual([local.id, other.id]);
    useAppStore.getState().applyScriptRunsChanged({ ...event, host: undefined });
    expect(useAppStore.getState().scriptRuns.map((run) => run.id)).toEqual([other.id]);
    useAppStore.setState({ scriptRuns: [] });
  });

  test('a remote discovery arriving before the list response updates only its host and re-reads stale results', async () => {
    const previous = globalThis.window;
    const initial = terminalProject();
    const workspace = {
      ...initial.workspaces[0]!,
      id: 'discovery-remote' as WorkspaceId,
      bindingId: 'discovery-binding',
    };
    const otherWorkspace = {
      ...workspace,
      id: 'discovery-other' as WorkspaceId,
      bindingId: 'other-binding',
    };
    const project = {
      ...initial,
      workspaces: [...initial.workspaces, workspace, otherWorkspace],
      hostBindings: [
        { id: 'discovery-binding', host: { kind: 'ssh', connectionProfileId: 'discovery-host' } },
        { id: 'other-binding', host: { kind: 'ssh', connectionProfileId: 'other-host' } },
      ],
    } as ProjectWithWorkspaces;
    const checking = {
      config: { instanceId: 'codex', enabled: true },
      snapshot: { status: 'checking', models: [] },
      terminalLaunchable: false,
    } as ProviderSettingsEntry;
    const ready = {
      ...checking,
      snapshot: {
        ...checking.snapshot!,
        status: 'ready',
        models: [{ id: 'remote-model', availability: 'available' }],
      },
    } as ProviderSettingsEntry;
    const first = deferredValue<ProviderSettingsEntry[]>();
    let lists = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          providers: {
            requestForHost: async (_host: unknown, method: string) =>
              method === 'provider.list' ? (++lists === 1 ? first.promise : [ready]) : [],
          },
        },
      },
    });
    try {
      useAppStore.setState({
        projects: [project],
        providerEntries: [checking],
        workspaceProviderEntries: { [workspace.id]: [checking], [otherWorkspace.id]: [checking] },
      });
      const load = useAppStore.getState().loadWorkspaceProviders(workspace);
      expect(lists).toBe(1);
      useAppStore.getState().applyProviderChanged({
        host: { kind: 'ssh', connectionProfileId: 'discovery-host' },
        providerInstanceId: 'codex',
        payload: {
          snapshot: ready.snapshot!,
          terminalLaunchable: true,
          maintenance: {
            methods: [],
            latestVersion: null,
            updateAvailable: false,
            checking: false,
          },
          applicationSettings: {},
        },
      } as ProviderChangedEvent);
      expect(
        useAppStore.getState().workspaceProviderEntries[workspace.id]?.[0]?.snapshot?.status,
      ).toBe('ready');
      expect(useAppStore.getState().providerEntries[0]?.snapshot?.status).toBe('checking');
      expect(
        useAppStore.getState().workspaceProviderEntries[otherWorkspace.id]?.[0]?.snapshot?.status,
      ).toBe('checking');
      first.resolve([checking]);
      await load;
      expect(lists).toBe(2);
      expect(
        useAppStore.getState().workspaceProviderEntries[workspace.id]?.[0]?.snapshot?.models[0]?.id,
      ).toBe('remote-model');
      expect(useAppStore.getState().providerEntries[0]?.snapshot?.status).toBe('checking');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      useAppStore.setState({ workspaceProviderEntries: {}, workspaceProviderAccounts: {} });
    }
  });

  test('keeps the application settings switch pending until Runtime reconciliation completes', async () => {
    const previous = globalThis.window;
    const update =
      deferredValue<ReturnType<typeof useAppStore.getState>['providerApplicationSettings']>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { providers: { updateApplicationSettings: () => update.promise } } },
    });
    try {
      useAppStore.setState({
        providerApplicationSettings: {
          agentStatusHooksEnabled: true,
          checkForUpdates: true,
          defaultChatModel: null,
          chatTitleModel: null,
          commitMessageModel: null,
          commitMessagePrompt: 'Write a concise subject.',
        },
        providerApplicationSettingsSaving: false,
      });
      const saving = useAppStore
        .getState()
        .updateProviderApplicationSettings({ agentStatusHooksEnabled: false });
      expect(useAppStore.getState().providerApplicationSettingsSaving).toBeTrue();
      update.resolve({
        ...useAppStore.getState().providerApplicationSettings!,
        agentStatusHooksEnabled: false,
      });
      await saving;
      expect(useAppStore.getState()).toMatchObject({
        providerApplicationSettings: { agentStatusHooksEnabled: false },
        providerApplicationSettingsSaving: false,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('serializes application settings writes and keeps saving true until the queue drains', async () => {
    const previous = globalThis.window;
    type ApplicationSettings = NonNullable<
      ReturnType<typeof useAppStore.getState>['providerApplicationSettings']
    >;
    const writes: Array<{
      patch: Partial<ApplicationSettings>;
      deferred: ReturnType<typeof deferredValue<ApplicationSettings>>;
    }> = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          providers: {
            updateApplicationSettings: (patch: Partial<ApplicationSettings>) => {
              const deferred = deferredValue<ApplicationSettings>();
              writes.push({ patch, deferred });
              return deferred.promise;
            },
          },
        },
      },
    });
    const initial: ApplicationSettings = {
      agentStatusHooksEnabled: true,
      checkForUpdates: true,
      defaultChatModel: null,
      chatTitleModel: null,
      commitMessageModel: null,
      commitMessagePrompt: 'Write a concise subject.',
    };
    const flushQueue = async () => {
      for (let index = 0; index < 4; index += 1) await Promise.resolve();
    };
    try {
      useAppStore.setState({
        providerApplicationSettings: initial,
        providerApplicationSettingsSaving: false,
      });
      const first = useAppStore
        .getState()
        .updateProviderApplicationSettings({ agentStatusHooksEnabled: false });
      const second = useAppStore
        .getState()
        .updateProviderApplicationSettings({ checkForUpdates: false });
      await flushQueue();
      expect(writes.map(({ patch }) => patch)).toEqual([{ agentStatusHooksEnabled: false }]);
      expect(useAppStore.getState().providerApplicationSettingsSaving).toBeTrue();

      writes[0]!.deferred.resolve({ ...initial, agentStatusHooksEnabled: false });
      await first;
      await flushQueue();
      expect(writes.map(({ patch }) => patch)).toEqual([
        { agentStatusHooksEnabled: false },
        { checkForUpdates: false },
      ]);
      expect(useAppStore.getState().providerApplicationSettingsSaving).toBeTrue();

      writes[1]!.deferred.resolve({
        ...initial,
        agentStatusHooksEnabled: false,
        checkForUpdates: false,
      });
      await second;
      expect(useAppStore.getState()).toMatchObject({
        providerApplicationSettings: { agentStatusHooksEnabled: false, checkForUpdates: false },
        providerApplicationSettingsSaving: false,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('opens a Settings section and preserves navigation when returning', () => {
    useAppStore.setState({
      activeView: 'workbench',
      previousViewBeforeSettings: 'workbench',
      settingsSection: 'general',
    });
    useAppStore.getState().openSettings('providers');
    expect(useAppStore.getState()).toMatchObject({
      activeView: 'settings',
      previousViewBeforeSettings: 'workbench',
      settingsSection: 'providers',
    });
    useAppStore.getState().closeSettings();
    expect(useAppStore.getState()).toMatchObject({
      activeView: 'workbench',
      settingsSection: 'providers',
    });
    useAppStore.getState().openSettings();
    expect(useAppStore.getState()).toMatchObject({
      activeView: 'settings',
      settingsSection: 'providers',
    });
  });

  test('validates explicit and system language preferences', () => {
    const storage = { getItem: () => 'zh-TW' };
    expect(readLanguagePreference(storage)).toBe('zh-TW');
    expect(readLanguagePreference({ getItem: () => 'invalid' })).toBe('system');
    expect(resolveLanguagePreference('system', ['ja-JP'])).toBe('ja');
    expect(resolveLanguagePreference('zh-CN', ['ja-JP'])).toBe('zh-CN');
  });

  test('loads installed applications and stores an explicit default', async () => {
    const previous = globalThis.window;
    let listCalls = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        localStorage: { setItem: () => undefined },
        hearth: {
          externalApplications: {
            list: async () => {
              listCalls += 1;
              return [
                { id: 'vscode', label: 'VS Code', category: 'editor', iconDataUrl: null },
                { id: 'zed', label: 'Zed', category: 'editor', iconDataUrl: null },
              ];
            },
          },
        },
      },
    });
    try {
      await Promise.all([
        useAppStore.getState().loadExternalApplications(),
        useAppStore.getState().loadExternalApplications(),
      ]);
      expect(listCalls).toBe(1);
      await useAppStore.getState().loadExternalApplications();
      useAppStore.getState().setDefaultExternalApplication('zed');
      expect(listCalls).toBe(2);
      expect(useAppStore.getState()).toMatchObject({
        externalApplicationsLoading: false,
        externalApplicationsError: undefined,
        defaultExternalApplicationId: 'zed',
      });
      expect(useAppStore.getState().availableExternalApplications.map(({ id }) => id)).toEqual([
        'vscode',
        'zed',
      ]);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('keeps edits made while a save is writing and persists the latest draft', async () => {
    const pendingWrite = deferred();
    const installed = installFileWindow(() => pendingWrite.promise);
    try {
      const { session, tab } = fileSession();
      useAppStore.setState({ workspaceSession: session, fileWorkingCopies: {} });
      const state = useAppStore.getState();
      state.initializeFileWorkingCopy(tab, 'disk', BASELINE);
      state.updateFileWorkingCopy(tab.id, 'first save');
      const saving = state.saveFileTab(tab.id);
      while (installed.writes.length === 0) await Promise.resolve();
      useAppStore.getState().updateFileWorkingCopy(tab.id, 'typed during save');
      pendingWrite.resolve();
      expect(await saving).toBe(true);

      const latest = useAppStore.getState();
      expect(latest.fileWorkingCopies[tab.id]).toMatchObject({
        content: 'typed during save',
        savedContent: 'first save',
      });
      expect((latest.workspaceSession?.tabs[0] as FileTab).dirtyDraftContent).toBe(
        'typed during save',
      );
    } finally {
      installed.restore();
    }
  });

  test('does not close when new edits appear during save-and-close', async () => {
    const pendingWrite = deferred();
    const installed = installFileWindow(() => pendingWrite.promise);
    try {
      const { session, tab } = fileSession();
      useAppStore.setState({
        workspaceSession: session,
        fileWorkingCopies: {},
        fileCloseConfirmation: { tabId: tab.id },
      });
      const state = useAppStore.getState();
      state.initializeFileWorkingCopy(tab, 'disk', BASELINE);
      state.updateFileWorkingCopy(tab.id, 'save snapshot');
      const closing = state.confirmFileClose(true);
      while (installed.writes.length === 0) await Promise.resolve();
      useAppStore.getState().updateFileWorkingCopy(tab.id, 'new edit');
      pendingWrite.resolve();
      await closing;

      expect(
        useAppStore.getState().workspaceSession?.tabs.some((candidate) => candidate.id === tab.id),
      ).toBe(true);
      expect(useAppStore.getState().fileCloseConfirmation).toEqual({ tabId: tab.id });
    } finally {
      installed.restore();
    }
  });

  test('checks the live Working Copy before the debounced draft exists', async () => {
    const { session, tab } = fileSession();
    useAppStore.setState({ workspaceSession: session, fileWorkingCopies: {} });
    const state = useAppStore.getState();
    state.initializeFileWorkingCopy(tab, 'disk', BASELINE);
    state.updateFileWorkingCopy(tab.id, 'immediate edit');
    await state.closeTab(tab.id);
    expect(useAppStore.getState().fileCloseConfirmation).toEqual({ tabId: tab.id });
  });

  test('keeps a legacy draft blocked until the current disk baseline is confirmed', () => {
    const { tab } = fileSession('legacy draft');
    useAppStore.setState({ fileWorkingCopies: {} });

    useAppStore.getState().initializeFileWorkingCopy(tab, 'current disk', BASELINE);

    expect(useAppStore.getState().fileWorkingCopies[tab.id]).toMatchObject({
      content: 'legacy draft',
      savedContent: 'current disk',
      diskBaseline: undefined,
      conflict: BASELINE,
    });
  });

  test('adopts the latest baseline when a clean File Working Copy reloads from disk', () => {
    const { tab } = fileSession();
    useAppStore.setState({ fileWorkingCopies: {} });
    const state = useAppStore.getState();
    state.initializeFileWorkingCopy(tab, 'disk', BASELINE);

    state.replaceFileWorkingCopy(tab.id, 'external', NEXT_BASELINE);

    expect(useAppStore.getState().fileWorkingCopies[tab.id]).toMatchObject({
      content: 'external',
      savedContent: 'external',
      diskBaseline: NEXT_BASELINE,
    });
  });

  test('does not save a read-only Git Diff as a file', async () => {
    const { session, tab } = gitDiffSession();
    useAppStore.setState({ workspaceSession: session, fileWorkingCopies: {} });

    expect(await useAppStore.getState().saveFileTab(tab.id)).toBeFalse();
    expect(useAppStore.getState().fileWorkingCopies).toEqual({});
  });

  test('confirms before closing a migrated unmounted Diff draft', async () => {
    const { session, tab } = gitDiffSession();
    const dirtyTab: GitDiffTab = {
      ...tab,
      dirtyDraftContent: 'persisted draft',
      diskBaseline: BASELINE,
    };
    useAppStore.setState({
      workspaceSession: normalizeWorkspaceSession({ ...session, tabs: [dirtyTab] }),
      fileWorkingCopies: {},
    });

    await useAppStore.getState().closeTab(tab.id);

    expect(useAppStore.getState().fileCloseConfirmation).toEqual({ tabId: tab.id });
  });

  test('saves a migrated Diff draft through the ordinary file save with its original baseline', async () => {
    const stub = installFileWindow(async () => undefined);
    const write = window.hearth.files.writeTextConditional;
    let usedBaseline: FileDiskBaseline | undefined;
    window.hearth.files.writeTextConditional = async (...args) => {
      usedBaseline = args[3];
      return write(...args);
    };
    try {
      const { session, tab } = gitDiffSession();
      const restored = normalizeWorkspaceSession({
        ...session,
        tabs: [{ ...tab, dirtyDraftContent: 'recovered draft', diskBaseline: BASELINE }],
      });
      useAppStore.setState({ workspaceSession: restored, fileWorkingCopies: {} });

      expect(await useAppStore.getState().saveFileTab(tab.id)).toBeTrue();
      expect(stub.writes).toEqual(['recovered draft']);
      expect(usedBaseline).toEqual(BASELINE);
      expect(useAppStore.getState().workspaceSession?.tabs[0]).toMatchObject({
        id: tab.id,
        kind: 'file',
        dirtyDraftContent: undefined,
      });
    } finally {
      stub.restore();
    }
  });

  for (const fail of [false, true]) {
    test(`application close saves a Chat outside the selected Workspace (failure: ${fail})`, async () => {
      const previous = globalThis.window;
      const saved = deferredValue<ChatThreadSnapshot>();
      const responses: Array<{ requestId: number; proceed: boolean }> = [];
      const writes: string[] = [];
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            chat: {
              updateDraft: async ({ draft }: { draft: string }) => {
                writes.push(draft);
                const snapshot = await saved.promise;
                if (fail) throw new Error('Chat draft persistence failed');
                return snapshot;
              },
            },
            listDirtyWorkspaceDrafts: async () => [],
            lifecycle: {
              respondToClose: (requestId: number, proceed: boolean) =>
                responses.push({ requestId, proceed }),
            },
          },
        },
      });
      try {
        const selected = createWorkspaceSession('another-workspace' as WorkspaceId);
        useAppStore.setState({
          workspaceSessions: { [selected.workspaceId]: selected },
          selectedWorkspaceSessionId: selected.workspaceId,
          fileWorkingCopies: {},
          chatThreads: {
            [CHAT_THREAD_ID]: {
              snapshot: chatSnapshot(),
              draft: 'Independent window draft',
              draftDirty: true,
              loading: false,
              observedSequence: 0,
            },
          },
        });
        const closing = useAppStore
          .getState()
          .requestApplicationClose({ requestId: 322, isQuitting: true });
        await new Promise((resolve) => setTimeout(resolve, 0));
        expect(writes).toEqual(['Independent window draft']);
        expect(responses).toEqual([]);
        saved.resolve(chatSnapshot(1, 'Independent window draft'));
        await closing;
        expect(responses).toEqual([{ requestId: 322, proceed: !fail }]);
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe(
          'Independent window draft',
        );
        if (fail) {
          expect(useAppStore.getState().workspaceError).toBe('Chat draft persistence failed');
          expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draftDirty).toBe(true);
        }
      } finally {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });
  }

  test('detects persisted drafts outside the active Workspace before application close', async () => {
    const previous = globalThis.window;
    const responses: Array<{ requestId: number; proceed: boolean }> = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          listDirtyWorkspaceDrafts: async () => [
            {
              workspaceId: 'workspace-inactive' as WorkspaceId,
              tabId: 'inactive-file',
              owner: 'file' as const,
              relativePath: 'notes.txt',
              diskBaseline: BASELINE,
            },
          ],
          lifecycle: {
            respondToClose: (requestId: number, proceed: boolean) =>
              responses.push({ requestId, proceed }),
          },
        },
      },
    });
    try {
      useAppStore.setState({
        fileWorkingCopies: {},
        applicationCloseConfirmation: false,
        applicationCloseRequest: undefined,
      });
      await useAppStore.getState().requestApplicationClose({ requestId: 7, isQuitting: true });
      expect(useAppStore.getState().applicationCloseConfirmation).toBeTrue();
      expect(responses).toHaveLength(0);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('vetoes application close when draft persistence fails after the handshake', async () => {
    const previous = globalThis.window;
    const responses: Array<{ requestId: number; proceed: boolean }> = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async () => {
            throw new Error('Draft persistence failed');
          },
          lifecycle: {
            respondToClose: (requestId: number, proceed: boolean) =>
              responses.push({ requestId, proceed }),
          },
        },
      },
    });
    try {
      const { session, tab } = fileSession();
      useAppStore.setState({ workspaceSession: session, fileWorkingCopies: {} });
      const state = useAppStore.getState();
      state.initializeFileWorkingCopy(tab, 'disk', BASELINE);
      state.updateFileWorkingCopy(tab.id, 'draft');

      await state.requestApplicationClose({ requestId: 8, isQuitting: true });

      expect(responses).toEqual([{ requestId: 8, proceed: false }]);
      expect(useAppStore.getState()).toMatchObject({
        applicationCloseConfirmation: false,
        applicationCloseRequest: undefined,
        workspaceError: 'Draft persistence failed',
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('dismisses application close confirmation when saving finds a conflict', async () => {
    const previous = globalThis.window;
    const responses: Array<{ requestId: number; proceed: boolean }> = [];
    const { session: baseSession, tab: baseTab } = fileSession('draft');
    const tab: FileTab = { ...baseTab, diskBaseline: BASELINE };
    let session: WorkspaceSession = { ...baseSession, tabs: [tab] };
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          listDirtyWorkspaceDrafts: async () => [
            {
              workspaceId: WORKSPACE_ID,
              tabId: tab.id,
              owner: 'file' as const,
              relativePath: tab.relativePath,
              diskBaseline: BASELINE,
            },
          ],
          getWorkspaceSession: async () => session,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            session = next;
            return next;
          },
          files: {
            writeTextConditional: async () => ({
              status: 'conflict' as const,
              baseline: NEXT_BASELINE,
            }),
            read: async () => ({
              kind: 'text' as const,
              relativePath: tab.relativePath,
              content: 'external',
              size: 8,
              mtime: 2,
              modifiedAt: new Date().toISOString(),
              etag: '2-8',
            }),
          },
          lifecycle: {
            respondToClose: (requestId: number, proceed: boolean) =>
              responses.push({ requestId, proceed }),
          },
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: session,
        fileWorkingCopies: {},
        applicationCloseConfirmation: true,
        applicationCloseRequest: { requestId: 9, isQuitting: true },
      });

      await useAppStore.getState().confirmApplicationClose(true);

      expect(responses).toEqual([{ requestId: 9, proceed: false }]);
      expect(useAppStore.getState()).toMatchObject({
        applicationCloseConfirmation: false,
        applicationCloseRequest: undefined,
      });
      expect(useAppStore.getState().fileWorkingCopies[tab.id]?.conflict).toEqual(NEXT_BASELINE);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('saves a persisted draft from an inactive Workspace without mounting its editor', async () => {
    const previous = globalThis.window;
    const inactiveWorkspaceId = 'workspace-inactive' as WorkspaceId;
    const { session: baseSession, tab: baseTab } = fileSession('persisted draft');
    const tab: FileTab = { ...baseTab, workspaceId: inactiveWorkspaceId, diskBaseline: BASELINE };
    let session: WorkspaceSession = {
      ...baseSession,
      workspaceId: inactiveWorkspaceId,
      tabs: [tab],
      activeTabId: tab.id,
    };
    const writes: string[] = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          listDirtyWorkspaceDrafts: async () => [
            {
              workspaceId: inactiveWorkspaceId,
              tabId: tab.id,
              owner: 'file' as const,
              relativePath: tab.relativePath,
              diskBaseline: BASELINE,
            },
          ],
          getWorkspaceSession: async () => session,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            session = next;
            return next;
          },
          files: {
            writeTextConditional: async (
              _workspaceId: WorkspaceId,
              relativePath: string,
              content: string,
            ) => {
              writes.push(content);
              return {
                status: 'saved' as const,
                result: {
                  relativePath,
                  size: content.length,
                  mtime: 2,
                  modifiedAt: new Date().toISOString(),
                  etag: `2-${content.length}`,
                },
              };
            },
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: undefined, fileWorkingCopies: {} });
      expect(await useAppStore.getState().saveDirtyWorkingCopies()).toBeTrue();
      expect(writes).toEqual(['persisted draft']);
      expect((session.tabs[0] as FileTab).dirtyDraftContent).toBeUndefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('rebases descendant tabs and Working Copies after a directory rename', async () => {
    const previous = globalThis.window;
    const first: FileTab = {
      ...fileSession().tab,
      id: 'first-file',
      title: 'first.ts',
      relativePath: 'src/nested/first.ts',
    };
    const second: FileTab = {
      ...fileSession().tab,
      id: 'second-file',
      title: 'second.ts',
      relativePath: 'src/second.ts',
    };
    const session = withTabs(fileSession().session, [first, second], first.id);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          files: {
            renameEntry: async () => ({
              ok: true,
              result: { previousRelativePath: 'src', relativePath: 'renamed', kind: 'directory' },
            }),
          },
          updateWorkspaceSession: async (next: WorkspaceSession) => next,
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: session,
        fileWorkingCopies: {
          [first.id]: {
            workspaceId: WORKSPACE_ID,
            relativePath: first.relativePath,
            content: 'dirty',
            savedContent: 'disk',
            revision: 1,
            savedRevision: 0,
          },
        },
      });

      await useAppStore.getState().renameFileEntry('src', 'renamed');

      expect(
        useAppStore.getState().workspaceSession?.tabs.map((tab) => (tab as FileTab).relativePath),
      ).toEqual(['renamed/nested/first.ts', 'renamed/second.ts']);
      expect(useAppStore.getState().fileWorkingCopies[first.id]).toMatchObject({
        relativePath: 'renamed/nested/first.ts',
        content: 'dirty',
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('keeps file state unchanged when a rename destination already exists', async () => {
    const previous = globalThis.window;
    const { session, tab } = fileSession('dirty');
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          files: { renameEntry: async () => ({ ok: false, reason: 'entry-exists' }) },
          updateWorkspaceSession: async (next: WorkspaceSession) => next,
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: session,
        fileWorkingCopies: {
          [tab.id]: {
            workspaceId: WORKSPACE_ID,
            relativePath: tab.relativePath,
            content: 'dirty',
            savedContent: 'disk',
            revision: 1,
            savedRevision: 0,
          },
        },
      });

      const outcome = await useAppStore.getState().renameFileEntry('file.ts', 'occupied.ts');

      expect(outcome).toEqual({ ok: false, reason: 'entry-exists' });
      expect((useAppStore.getState().workspaceSession?.tabs[0] as FileTab).relativePath).toBe(
        'file.ts',
      );
      expect(useAppStore.getState().fileWorkingCopies[tab.id]?.relativePath).toBe('file.ts');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('closes descendant tabs and clears Working Copies after moving a directory to Trash', async () => {
    const previous = globalThis.window;
    const removed: FileTab = {
      ...fileSession().tab,
      id: 'removed-file',
      relativePath: 'src/removed.ts',
    };
    const retained: FileTab = {
      ...fileSession().tab,
      id: 'retained-file',
      relativePath: 'tests/retained.ts',
    };
    const session = withTabs(fileSession().session, [removed, retained], removed.id);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          files: { trashEntry: async () => null },
          updateWorkspaceSession: async (next: WorkspaceSession) => next,
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: session,
        fileWorkingCopies: {
          [removed.id]: {
            workspaceId: WORKSPACE_ID,
            relativePath: removed.relativePath,
            content: 'dirty',
            savedContent: 'disk',
            revision: 1,
            savedRevision: 0,
          },
          [retained.id]: {
            workspaceId: WORKSPACE_ID,
            relativePath: retained.relativePath,
            content: 'same',
            savedContent: 'same',
            revision: 0,
            savedRevision: 0,
          },
        },
      });

      await useAppStore.getState().trashFileEntry('src');

      expect(useAppStore.getState().workspaceSession?.tabs.map(({ id }) => id)).toEqual([
        retained.id,
      ]);
      expect(useAppStore.getState().workspaceSession?.activeTabId).toBe(retained.id);
      expect(useAppStore.getState().fileWorkingCopies[removed.id]).toBeUndefined();
      expect(useAppStore.getState().fileWorkingCopies[retained.id]).toBeDefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('resolves a default Terminal title in an inactive Workspace', async () => {
    const previous = globalThis.window;
    const workspaceId = 'workspace-inactive' as WorkspaceId;
    const terminal = createTerminalTab({
      id: 'terminal-inactive',
      paneId: 'pane-inactive',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
    });
    const session = withTabs(createWorkspaceSession(workspaceId), [terminal], terminal.id);
    const updates: WorkspaceSession[] = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          getWorkspaceSession: async () => session,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            updates.push(next);
            return next;
          },
        },
      },
    });
    try {
      await useAppStore
        .getState()
        .resolveDefaultTerminalTitle(workspaceId, terminal.id, 'zsh in hearth');
      expect(updates).toHaveLength(1);
      expect(updates[0]?.tabs[0]?.title).toBe('zsh in hearth');
      expect(useAppStore.getState().workspaceSession).toBeUndefined();
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('serializes concurrent Terminal title resolutions in one inactive Workspace', async () => {
    const previous = globalThis.window;
    const workspaceId = 'workspace-concurrent-titles' as WorkspaceId;
    const firstTerminal = createTerminalTab({
      id: 'terminal-title-first',
      paneId: 'pane-title-first',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
    });
    const secondTerminal = createTerminalTab({
      id: 'terminal-title-second',
      paneId: 'pane-title-second',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
    });
    let persisted = withTabs(
      createWorkspaceSession(workspaceId),
      [firstTerminal, secondTerminal],
      firstTerminal.id,
    );
    const firstWrite = deferred();
    let writeCount = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          getWorkspaceSession: async () => persisted,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            writeCount += 1;
            if (writeCount === 1) await firstWrite.promise;
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      const first = useAppStore
        .getState()
        .resolveDefaultTerminalTitle(workspaceId, firstTerminal.id, 'zsh in first');
      const second = useAppStore
        .getState()
        .resolveDefaultTerminalTitle(workspaceId, secondTerminal.id, 'zsh in second');
      while (writeCount === 0) await Promise.resolve();
      firstWrite.resolve();
      await Promise.all([first, second]);

      expect(writeCount).toBe(2);
      expect(persisted.tabs.map((tab) => tab.title)).toEqual(['zsh in first', 'zsh in second']);
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('rebases an inactive Terminal title after a concurrent tab close', async () => {
    const previous = globalThis.window;
    const workspaceId = 'workspace-title-close' as WorkspaceId;
    const otherWorkspaceId = 'workspace-title-close-other' as WorkspaceId;
    const closingTerminal = createTerminalTab({
      id: 'terminal-closing',
      paneId: 'pane-closing',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
    });
    const titledTerminal = createTerminalTab({
      id: 'terminal-surviving',
      paneId: 'pane-surviving',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
    });
    let persisted = withTabs(
      createWorkspaceSession(workspaceId),
      [closingTerminal, titledTerminal],
      closingTerminal.id,
    );
    const firstWrite = deferred();
    let writeCount = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          terminal: {
            closeTab: async () => ({ status: 'closed', sessionIds: [], forced: false }),
          },
          getWorkspaceSession: async () => persisted,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            writeCount += 1;
            if (writeCount === 1) await firstWrite.promise;
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({ workspaceSession: persisted });
      const closing = useAppStore.getState().closeTab(closingTerminal.id);
      while (writeCount === 0) await Promise.resolve();
      useAppStore.setState({
        workspaceSession: { ...persisted, workspaceId: otherWorkspaceId },
      });
      const resolving = useAppStore
        .getState()
        .resolveDefaultTerminalTitle(workspaceId, titledTerminal.id, 'zsh in surviving');
      firstWrite.resolve();
      await Promise.all([closing, resolving]);

      expect(persisted.tabs.map((tab) => tab.id)).toEqual([titledTerminal.id]);
      expect(persisted.tabs[0]?.title).toBe('zsh in surviving');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('uses the live Workspace when a delayed Terminal title resolution becomes active', async () => {
    const previous = globalThis.window;
    const workspaceId = 'workspace-delayed-title' as WorkspaceId;
    const otherWorkspaceId = 'workspace-other' as WorkspaceId;
    const terminal = createTerminalTab({
      id: 'terminal-delayed-title',
      paneId: 'pane-delayed-title',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
    });
    const staleSession = withTabs(createWorkspaceSession(workspaceId), [terminal], terminal.id);
    const liveFile: FileTab = { ...fileSession().tab, workspaceId };
    const liveSession = {
      ...withTabs(staleSession, [liveFile, terminal], liveFile.id),
      updatedAt: new Date(1).toISOString(),
    };
    const fetchSession = deferredValue<WorkspaceSession>();
    const updates: WorkspaceSession[] = [];
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          getWorkspaceSession: () => fetchSession.promise,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            updates.push(next);
            return next;
          },
        },
      },
    });
    try {
      useAppStore.setState({
        workspaceSession: { ...staleSession, workspaceId: otherWorkspaceId },
      });
      const resolving = useAppStore
        .getState()
        .resolveDefaultTerminalTitle(workspaceId, terminal.id, 'zsh in hearth');
      useAppStore.setState({ workspaceSession: liveSession });
      fetchSession.resolve(staleSession);
      await resolving;

      expect(updates).toHaveLength(1);
      expect(updates[0]?.tabs.map((tab) => tab.id)).toEqual([liveFile.id, terminal.id]);
      expect(updates[0]?.activeTabId).toBe(liveFile.id);
      expect(updates[0]?.tabs[1]?.title).toBe('zsh in hearth');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('reports an inactive Workspace Terminal title persistence failure', async () => {
    const previous = globalThis.window;
    const workspaceId = 'workspace-title-error' as WorkspaceId;
    const terminal = createTerminalTab({
      id: 'terminal-title-error',
      paneId: 'pane-title-error',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
    });
    const session = withTabs(createWorkspaceSession(workspaceId), [terminal], terminal.id);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          getWorkspaceSession: async () => session,
          updateWorkspaceSession: async () => {
            throw new Error('Workspace update failed');
          },
        },
      },
    });
    try {
      await expect(
        useAppStore
          .getState()
          .resolveDefaultTerminalTitle(workspaceId, terminal.id, 'zsh in hearth'),
      ).resolves.toBeUndefined();
      expect(useAppStore.getState().workspaceError).toBe('Workspace update failed');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('preserves a custom title equal to the automatic default sentinel', async () => {
    const previous = globalThis.window;
    const workspaceId = 'workspace-custom-terminal-title' as WorkspaceId;
    const terminal = createTerminalTab({
      id: 'terminal-custom-title',
      paneId: 'pane-custom-title',
      title: 'New Terminal',
      createdAt: new Date(0).toISOString(),
    });
    let persisted = withTabs(createWorkspaceSession(workspaceId), [terminal], terminal.id);
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          getWorkspaceSession: async () => persisted,
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            persisted = next;
            return next;
          },
        },
      },
    });
    try {
      await useAppStore.getState().setTerminalTitle(workspaceId, terminal.id, 'New Terminal');
      await useAppStore
        .getState()
        .resolveDefaultTerminalTitle(workspaceId, terminal.id, 'zsh in hearth');

      const updated = persisted.tabs[0];
      expect(updated?.kind).toBe('terminal');
      if (updated?.kind !== 'terminal') throw new Error('Expected Terminal tab.');
      expect(updated.title).toBe('New Terminal');
      expect(updated.customTitle).toBe('New Terminal');
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  for (const outcome of ['complete', 'fail', 'switch'] as const)
    test(`paints the application before SSH restoration and settles loading on ${outcome}`, async () => {
      const previous = globalThis.window;
      const initialProject = terminalProject();
      const workspace = { ...initialProject.workspaces[0]!, bindingId: 'ssh-binding' };
      const localWorkspace = {
        ...workspace,
        id: 'startup-local' as WorkspaceId,
        bindingId: undefined,
      };
      const project = {
        ...initialProject,
        workspaces: [workspace, localWorkspace],
        hostBindings: [
          {
            id: 'ssh-binding',
            projectId: initialProject.project.id,
            host: { kind: 'ssh', connectionProfileId: 'startup-host' },
            rootPath: workspace.path,
            workRootPath: null,
            vcs: 'git',
            state: 'ready',
            pathFlavor: 'posix',
            createdAt: new Date(0).toISOString(),
            updatedAt: new Date(0).toISOString(),
          },
        ],
      } as ProjectWithWorkspaces;
      const providers = deferredValue<ProviderSettingsEntry[]>();
      let frame: (() => void) | undefined;
      let sshCalls = 0;
      const session = createWorkspaceSession(workspace.id);
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          requestAnimationFrame: (callback: FrameRequestCallback) => {
            frame = () => callback(0);
            return 1;
          },
          setTimeout: (callback: () => void) => {
            callback();
            return 1;
          },
          hearth: {
            listProjects: async () => [project],
            getApplicationSession: async () => ({
              schemaVersion: 1,
              currentProjectId: project.project.id,
              currentWorkspaceId: workspace.id,
              currentView: 'workspace',
              standaloneChatStatus: 'placeholder',
              updatedAt: new Date(0).toISOString(),
            }),
            refreshProjects: async () => [project],
            getAgentNavigationSnapshot: async () => ({
              runtimeInstanceId: 'startup',
              sequence: 0,
              items: [],
            }),
            getAgentHistory: async () => ({ items: [], nextCursor: null }),
            getWorkspaceSession: async (id: WorkspaceId) => {
              if (id !== workspace.id) return createWorkspaceSession(id);
              sshCalls++;
              return session;
            },
            updateApplicationSession: async (value: ApplicationSession) => value,
            updateWorkspaceSession: async (value: WorkspaceSession) => value,
            providers: {
              requestForHost: async () => {
                sshCalls++;
                const entries = await providers.promise;
                if (outcome === 'fail') throw new Error('SSH_CONNECTION_LOST: Host unavailable.');
                return entries;
              },
            },
            scripts: { listRuns: async () => [] },
          },
        },
      });
      try {
        useAppStore.setState({
          projects: [],
          workspaceSession: undefined,
          workspaceLoading: true,
          workspaceError: undefined,
        });
        useSshWorkspaceState.setState({ checkingWorkspaces: {} });
        await useAppStore.getState().initializeWorkspace();
        expect(useAppStore.getState().workspaceLoading).toBe(false);
        expect(sshCalls).toBe(0);
        expect(useSshWorkspaceState.getState().checkingWorkspaces[workspace.id]).toBe(true);
        frame!();
        expect(sshCalls).toBe(2);
        expect(useAppStore.getState().workspaceLoading).toBe(false);
        if (outcome === 'switch') await useAppStore.getState().selectWorkspace(localWorkspace);
        providers.resolve([]);
        await new Promise((resolve) => setImmediate(resolve));
        if (outcome === 'fail') {
          expect(useAppStore.getState().workspaceError).toContain('SSH_CONNECTION_LOST');
          expect(useAppStore.getState().workspaceLoading).toBe(false);
        } else
          expect(useAppStore.getState().workspaceSession?.workspaceId).toBe(
            outcome === 'switch' ? localWorkspace.id : workspace.id,
          );
        expect(useSshWorkspaceState.getState().checkingWorkspaces[workspace.id]).toBeUndefined();
      } finally {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });

  for (const currentView of ['workspace', 'standalone-chat'] as const)
    test(`repairs deleted Workspace navigation at startup from ${currentView} without reads or retries`, async () => {
      const previous = globalThis.window;
      const project = terminalProject();
      const workspace = project.workspaces[0]!;
      let saved: ApplicationSession = {
        schemaVersion: 1,
        currentProjectId: project.project.id,
        currentWorkspaceId: workspace.id,
        currentView,
        standaloneChatStatus: 'placeholder',
        updatedAt: new Date(0).toISOString(),
      };
      let reads = 0;
      let retries = 0;
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          setTimeout: () => {
            retries++;
            return 1;
          },
          clearTimeout: () => undefined,
          hearth: {
            listProjects: async () => [],
            refreshProjects: async () => [],
            getApplicationSession: async () => saved,
            updateApplicationSession: async (value: ApplicationSession) => (saved = value),
            getWorkspaceSession: async () => {
              reads++;
              throw new Error('WORKSPACE_NOT_FOUND');
            },
            getAgentNavigationSnapshot: async () => ({
              runtimeInstanceId: 'repair',
              sequence: 0,
              items: [],
            }),
            getAgentHistory: async () => ({ items: [], nextCursor: null }),
            scripts: { listRuns: async () => [] },
          },
        },
      });
      try {
        useAppStore.setState({
          projects: [project],
          application: saved,
          workspaceSession: createWorkspaceSession(workspace.id),
        });
        useAppStore.getState().applyProjectListMutation([], project.project.id);
        expect(useAppStore.getState().application?.currentWorkspaceId).toBeNull();
        expect(useAppStore.getState().workspaceSession).toBeUndefined();
        expect(useAppStore.getState().workspaceSessions[workspace.id]).toBeUndefined();
        await useAppStore.getState().initializeWorkspace();
        expect(saved).toMatchObject({
          currentProjectId: null,
          currentWorkspaceId: null,
          currentView: 'standalone-chat',
        });
        expect(useAppStore.getState().workspaceLoading).toBe(false);
        expect(useAppStore.getState().workspaceError).toBeUndefined();
        await useAppStore.getState().initializeWorkspace();
        expect(reads).toBe(0);
        expect(retries).toBe(0);
      } finally {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });

  test('finishes initial Workspace loading before the background Project refresh', async () => {
    const previous = globalThis.window;
    const initialProject = terminalProject();
    const refreshedProject = {
      ...initialProject,
      project: { ...initialProject.project, name: 'Refreshed Project' },
    };
    const refresh = deferredValue<ProjectWithWorkspaces[]>();
    let refreshCalls = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          listProjects: async () => [initialProject],
          getApplicationSession: async () => ({
            schemaVersion: 1,
            currentProjectId: null,
            currentWorkspaceId: null,
            currentView: 'workspace',
            standaloneChatStatus: 'placeholder',
            updatedAt: new Date(0).toISOString(),
          }),
          refreshProjects: async () => {
            refreshCalls += 1;
            return refresh.promise;
          },
          getAgentNavigationSnapshot: async () => ({
            runtimeInstanceId: 'runtime-startup',
            sequence: 0,
            items: [],
          }),
          getAgentHistory: async () => ({ items: [], nextCursor: null }),
          scripts: { listRuns: async () => [] },
        },
      },
    });
    try {
      useAppStore.setState({
        projects: [],
        workspaceLoading: true,
        projectsRefreshing: false,
        workspaceError: undefined,
      });

      await useAppStore.getState().initializeWorkspace();

      expect(useAppStore.getState()).toMatchObject({
        projects: [initialProject],
        workspaceLoading: false,
        projectsRefreshing: true,
      });
      expect(refreshCalls).toBe(1);

      refresh.resolve([refreshedProject]);
      await useAppStore.getState().refreshProjects();
      expect(useAppStore.getState()).toMatchObject({
        projects: [refreshedProject],
        projectsRefreshing: false,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('does not apply a background Project refresh after a newer mutation', async () => {
    const previous = globalThis.window;
    const initialProject = terminalProject();
    const renamedProject = {
      ...initialProject,
      project: { ...initialProject.project, name: 'Renamed Project' },
    };
    const refresh = deferredValue<ProjectWithWorkspaces[]>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { refreshProjects: () => refresh.promise } },
    });
    try {
      useAppStore.setState({ projects: [initialProject], projectsRefreshing: false });
      const refreshTask = useAppStore.getState().refreshProjects();
      useAppStore.getState().applyProjectMutation(renamedProject);

      refresh.resolve([initialProject]);
      await refreshTask;

      expect(useAppStore.getState()).toMatchObject({
        projects: [renamedProject],
        projectsRefreshing: false,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });

  test('retains a removed Project while merging another Project refresh', async () => {
    const previous = globalThis.window;
    const firstProject = terminalProject();
    const secondProjectId = 'project-background-refresh' as ProjectWithWorkspaces['project']['id'];
    const secondProject: ProjectWithWorkspaces = {
      project: {
        ...firstProject.project,
        id: secondProjectId,
        name: 'Second Project',
        rootPath: '/second-workspace',
      },
      workspaces: [
        {
          ...firstProject.workspaces[0]!,
          id: 'workspace-background-refresh' as WorkspaceId,
          projectId: secondProjectId,
          path: '/second-workspace',
        },
      ],
    };
    const refreshedSecond = {
      ...secondProject,
      workspaces: secondProject.workspaces.map((workspace) => ({
        ...workspace,
        head: 'refreshed-head',
      })),
    };
    const refresh = deferredValue<ProjectWithWorkspaces[]>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { refreshProjects: () => refresh.promise } },
    });
    try {
      useAppStore.setState({ projects: [firstProject, secondProject], projectsRefreshing: false });
      const refreshTask = useAppStore.getState().refreshProjects();
      useAppStore.getState().applyProjectListMutation([secondProject], firstProject.project.id);

      refresh.resolve([firstProject, refreshedSecond]);
      await refreshTask;

      expect(useAppStore.getState()).toMatchObject({
        projects: [refreshedSecond],
        projectsRefreshing: false,
      });
    } finally {
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });
});

test('removes a running chat and its cached draft without requiring a draft save', async () => {
  const previous = globalThis.window;
  const { session, tab } = chatSession();
  const snapshot = chatSnapshot(0, 'unsaved', 'running');
  const calls: unknown[] = [];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        chat: {
          manage: async (input: unknown) => {
            calls.push(input);
            return {
              thread: snapshot.thread,
              workspaceSession: createWorkspaceSession(WORKSPACE_ID),
            };
          },
        },
      },
    },
  });
  try {
    useAppStore.setState({
      workspaceSession: session,
      chatThreads: {
        [CHAT_THREAD_ID]: {
          snapshot,
          draft: 'unsaved',
          draftDirty: true,
          draftSaving: false,
          loading: false,
          status: 'idle',
          observedSequence: 0,
        },
      },
    });
    await useAppStore.getState().manageAgent(
      {
        kind: 'chat',
        threadId: CHAT_THREAD_ID,
        workspaceId: WORKSPACE_ID,
        tabId: tab.id,
        canArchive: false,
      } as WorkspaceAgentSummary,
      'remove',
    );
    expect(calls).toEqual([{ action: 'remove', threadId: CHAT_THREAD_ID }]);
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toBeUndefined();
    expect(useAppStore.getState().workspaceSession?.tabs).toHaveLength(0);
  } finally {
    if (previous === undefined) delete (globalThis as { window?: Window }).window;
    else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
  }
});

test('metadata updates preserve timeline arrays and append gaps recover authoritative content', async () => {
  const previousWindow = globalThis.window;
  const initial = chatSnapshot(1, '', 'running');
  initial.messages = [
    ChatMessageSchema.parse({
      id: 'append-message',
      threadId: CHAT_THREAD_ID,
      role: 'assistant',
      content: 'hello',
      status: 'streaming',
      ordinal: 1,
      createdAt: initial.thread.createdAt,
      updatedAt: initial.thread.updatedAt,
    }),
  ];
  const recovered = {
    ...initial,
    snapshotSequence: 5,
    messages: [{ ...initial.messages[0]!, content: 'authoritative' }],
  };
  let reads = 0;
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        chat: {
          getThread: async () => {
            reads++;
            return recovered;
          },
        },
      },
    },
  });
  useAppStore.setState({
    chatThreads: {
      [CHAT_THREAD_ID]: {
        snapshot: initial,
        draft: 'local draft',
        draftDirty: true,
        draftSaving: false,
        loading: false,
        observedSequence: 1,
      },
    },
  });
  const event = (sequence: number) => ({
    type: 'chat.updated' as const,
    eventId: `append-${sequence}`,
    sequence,
    threadId: CHAT_THREAD_ID,
    workspaceId: WORKSPACE_ID,
    thread: initial.thread,
    createdAt: initial.thread.createdAt,
  });
  try {
    useAppStore.getState().applyChatUpdated(event(2));
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot!.messages).toBe(
      initial.messages,
    );
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot!.activities).toBe(
      initial.activities,
    );
    const append = {
      ...event(3),
      baseSequence: 2,
      messageAppends: [
        {
          messageId: initial.messages[0]!.id,
          contentLength: 5,
          text: ' world',
          updatedAt: initial.thread.createdAt,
        },
      ],
    };
    useAppStore.getState().applyChatUpdated(append);
    useAppStore.getState().applyChatUpdated(append);
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot!.messages[0]!.content).toBe(
      'hello world',
    );
    expect(reads).toBe(0);
    useAppStore.getState().applyChatUpdated({ ...append, sequence: 5, baseSequence: 4 });
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.requiredSnapshotSequence).toBe(5);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(reads).toBe(1);
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot!.messages[0]!.content).toBe(
      'authoritative',
    );
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.draft).toBe('local draft');
  } finally {
    Object.defineProperty(globalThis, 'window', { configurable: true, value: previousWindow });
  }
});

test('snapshot leases and protected drafts survive TTL while unused history is reclaimed', () => {
  const snapshot = chatSnapshot(7);
  useAppStore.setState({
    chatThreads: {
      [CHAT_THREAD_ID]: {
        snapshot,
        draft: 'draft',
        draftDirty: true,
        draftSaving: false,
        loading: false,
        observedSequence: 7,
        expandedItems: ['tool'],
        wrappedCodeBlocks: ['code'],
      },
    },
  });
  const release = useAppStore.getState().acquireChatSnapshot(CHAT_THREAD_ID);
  useAppStore.getState().collectChatSnapshots(Date.now() + 600_000);
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot).toBe(snapshot);
  release();
  useAppStore.getState().collectChatSnapshots(Date.now() + 600_000);
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot).toBe(snapshot);
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [CHAT_THREAD_ID]: { ...state.chatThreads[CHAT_THREAD_ID]!, draftDirty: false },
    },
  }));
  useAppStore.getState().collectChatSnapshots(Date.now() + 600_000);
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toMatchObject({
    snapshot: undefined,
    observedSequence: 7,
    draft: 'draft',
    expandedItems: ['tool'],
    wrappedCodeBlocks: ['code'],
  });
});

test('snapshot count and byte budgets do not evict mounted consumers', () => {
  const snapshots = Array.from({ length: 10 }, (_, index) => {
    const initial = chatSnapshot(index);
    const id = `budget-thread-${index}` as ThreadId;
    return { ...initial, thread: { ...initial.thread, id } };
  });
  useAppStore.setState({
    chatThreads: Object.fromEntries(
      snapshots.map((snapshot) => [
        snapshot.thread.id,
        {
          snapshot,
          draft: '',
          draftDirty: false,
          draftSaving: false,
          loading: false,
          observedSequence: snapshot.snapshotSequence,
        },
      ]),
    ),
  });
  const protectedRelease = useAppStore.getState().acquireChatSnapshot(snapshots[0]!.thread.id);
  for (const snapshot of snapshots.slice(1))
    useAppStore.getState().acquireChatSnapshot(snapshot.thread.id)();
  expect(
    Object.values(useAppStore.getState().chatThreads).filter((state) => state.snapshot),
  ).toHaveLength(9);
  expect(useAppStore.getState().chatThreads[snapshots[0]!.thread.id]!.snapshot).toBe(snapshots[0]);
  protectedRelease();
  expect(
    Object.values(useAppStore.getState().chatThreads).filter((state) => state.snapshot),
  ).toHaveLength(8);
  const big = chatSnapshot();
  big.messages = Array.from({ length: 9 }, (_, index) =>
    ChatMessageSchema.parse({
      id: `big-budget-${index}`,
      threadId: CHAT_THREAD_ID,
      role: 'assistant',
      content: 'x'.repeat(4 * 1024 * 1024),
      ordinal: index,
      status: 'done',
      createdAt: big.thread.createdAt,
      updatedAt: big.thread.updatedAt,
    }),
  );
  useAppStore.setState({
    chatThreads: {
      [CHAT_THREAD_ID]: {
        snapshot: big,
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        observedSequence: 0,
      },
    },
  });
  const release = useAppStore.getState().acquireChatSnapshot(CHAT_THREAD_ID);
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot).toBe(big);
  release();
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]!.snapshot).toBeUndefined();
});

describe('Independent Plan implementation', () => {
  const planId = 'plan-independent' as ChatMessageId;
  const targetId = 'thread-plan-target' as ThreadId;
  const originalWindow = globalThis.window;
  let sent: Array<import('@hearth/contracts').ChatSendInput>;
  let source: ChatThreadSnapshot;
  let target: ChatThreadSnapshot;
  let draftDocument: import('@hearth/contracts').ChatDraftDocument;

  afterEach(() => {
    if (originalWindow === undefined) delete (globalThis as { window?: Window }).window;
    else Object.defineProperty(globalThis, 'window', { configurable: true, value: originalWindow });
  });

  function setup(
    options: {
      sendFails?: boolean;
      configureFails?: boolean;
      createFails?: boolean;
      pinFails?: boolean;
      removeFails?: boolean;
    } = {},
  ) {
    sent = [];
    draftDocument = { version: 1, contexts: [], images: [], files: [] };
    source = chatSnapshot(0, 'Keep my feedback');
    source.thread = {
      ...source.thread,
      providerInstanceId: 'codex' as ProviderInstanceId,
      modelId: 'gpt-5',
      interactionMode: 'plan',
      draftDocument,
    };
    source.activePlan = ChatMessageSchema.parse({
      id: planId,
      threadId: CHAT_THREAD_ID,
      role: 'assistant',
      content: '### Complete the task',
      proposedPlan: true,
      status: 'done',
      ordinal: 0,
      createdAt: new Date(0).toISOString(),
      updatedAt: new Date(0).toISOString(),
    });
    source.thread.pendingPlanRequest = {
      id: 'request-plan',
      messageId: planId,
      turnId: 'plan-turn' as never,
    };
    source.messages = [source.activePlan];
    target = {
      ...chatSnapshot(),
      thread: {
        ...source.thread,
        id: targetId,
        interactionMode: 'default',
        draft: '',
        draftDocument: undefined,
      },
      messages: [],
      activePlan: undefined,
    };
    const session = insertWorkspacePreviewTab(
      createWorkspaceSession(WORKSPACE_ID),
      chatSession().tab,
    );
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async (next: WorkspaceSession) => {
            if (options.pinFails) throw new Error('Pinning failed');
            return next;
          },
          chat: {
            get: async (id: ThreadId) => (id === CHAT_THREAD_ID ? source : target),
            manage: async (input: { threadId: ThreadId }) => {
              if (options.removeFails) throw new Error('Removal failed');
              return {
                thread: input.threadId === CHAT_THREAD_ID ? source.thread : target.thread,
                workspaceSession: removeWorkspaceTabFromSession(
                  useAppStore.getState().workspaceSession!,
                  input.threadId === CHAT_THREAD_ID ? 'chat-tab' : 'plan-target-tab',
                ),
              };
            },
            updateConfiguration: async () => {
              if (options.configureFails) throw new Error('Configuration failed');
              source = {
                ...source,
                snapshotSequence: 1,
                thread: { ...source.thread, interactionMode: 'default' },
              };
              return source;
            },
            createTab: async (input: { openMode: 'preview' | 'pinned' }) => {
              if (options.createFails) throw new Error('Creation failed');
              const currentSession = useAppStore.getState().workspaceSession!;
              const newTab = { ...chatSession().tab, id: 'plan-target-tab', threadId: targetId };
              return {
                snapshot: target,
                workspaceSession:
                  input.openMode === 'pinned'
                    ? insertWorkspaceTab(currentSession, newTab)
                    : insertWorkspacePreviewTab(currentSession, newTab),
              };
            },
            send: async (input: import('@hearth/contracts').ChatSendInput) => {
              sent.push(input);
              if (options.sendFails) throw new Error('Submission failed');
              return { commandId: input.commandId, sequence: 1, disposition: 'started' };
            },
          },
        },
      },
    });
    useAppStore.setState({
      workspaceSession: session,
      chatThreads: {
        [CHAT_THREAD_ID]: {
          snapshot: source,
          draft: source.thread.draft,
          draftDocument,
          draftDirty: true,
          draftSaving: false,
          loading: false,
          status: 'idle',
          observedSequence: 0,
        },
      },
    });
  }

  function project(
    snapshot: ChatThreadSnapshot,
    messages?: import('@hearth/contracts').ChatMessage[],
  ) {
    useAppStore.getState().applyChatUpdated({
      eventId: crypto.randomUUID(),
      type: 'chat.updated',
      createdAt: new Date().toISOString(),
      workspaceId: WORKSPACE_ID,
      threadId: snapshot.thread.id,
      sequence: 2,
      thread: snapshot.thread,
      messages,
      summaryChange: 'immediate',
    });
  }

  test('hides immediately, fences duplicate clicks, and submits without writing the draft', async () => {
    setup();
    const operation = useAppStore
      .getState()
      .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, false);
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.planSubmission?.messageId).toBe(
      planId,
    );
    await useAppStore
      .getState()
      .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, false);
    await operation;
    expect(sent).toHaveLength(1);
    expect(sent[0]?.content).toBe('Proceed with the plan above.');
    expect(sent[0]?.allowQueue).toBe(false);
    expect(sent[0]?.document?.sourcePlan).toEqual({
      threadId: CHAT_THREAD_ID,
      messageId: planId,
      requestId: 'request-plan',
    });
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('Keep my feedback');
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draftDocument).toBe(draftDocument);
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.planSubmission).toBeDefined();
    project({
      ...source,
      thread: {
        ...source.thread,
        implementedPlans: [
          {
            messageId: planId,
            targetThreadId: CHAT_THREAD_ID,
            targetMessageId: sent[0]!.messageId,
          },
        ],
      },
    });
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.planSubmission).toBeUndefined();
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.mutation).toBeUndefined();
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.draft).toBe('Keep my feedback');
  });

  for (const failure of ['configureFails', 'sendFails', 'createFails', 'pinFails'] as const) {
    test(`restores the source decision after ${failure}`, async () => {
      setup({ [failure]: true });
      await useAppStore
        .getState()
        .implementChatPlan(
          CHAT_THREAD_ID,
          planId,
          source.activePlan!.content,
          failure === 'createFails' || failure === 'pinFails',
        );
      const state = useAppStore.getState().chatThreads[CHAT_THREAD_ID]!;
      expect(state.planSubmission).toBeUndefined();
      expect(state.planSubmissionError?.messageId).toBe(planId);
      expect(state.error).toBeUndefined();
      expect(state.draft).toBe('Keep my feedback');
      expect(state.draftDocument).toBe(draftDocument);
    });
  }

  test('new Chat submission failure returns to the pinned source and keeps the destination', async () => {
    setup({ sendFails: true });
    await useAppStore
      .getState()
      .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, true);
    const state = useAppStore.getState();
    expect(state.workspaceSession?.activeTabId).toBe('chat-tab');
    expect(state.workspaceSession?.tabs.some((tab) => tab.id === 'plan-target-tab')).toBe(true);
    expect(state.chatThreads[CHAT_THREAD_ID]?.planSubmissionError?.message).toBe(
      'Submission failed',
    );
    expect(state.chatThreads[CHAT_THREAD_ID]?.draftDocument).toBe(draftDocument);
    expect(sent[0]?.threadId).toBe(targetId);
    expect(sent[0]?.content).toBe(`Implement the following plan:\n\n${source.activePlan!.content}`);
    expect(state.chatThreads[targetId]?.mutation).toBeUndefined();
  });

  test('new Chat startup success settles the source and later execution failures do not restore it', async () => {
    setup();
    await useAppStore
      .getState()
      .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, true);
    const input = sent[0]!;
    project({
      ...source,
      thread: {
        ...source.thread,
        implementedPlans: [
          { messageId: planId, targetThreadId: targetId, targetMessageId: input.messageId },
        ],
      },
    });
    const failed = ChatMessageSchema.parse({
      id: input.messageId,
      threadId: input.threadId,
      role: 'user',
      content: input.content,
      status: 'failed',
      ordinal: 1,
      createdAt: input.createdAt,
      updatedAt: input.createdAt,
    });
    project({ ...target, thread: { ...target.thread, status: 'failed' } }, [failed]);
    const state = useAppStore.getState();
    expect(state.chatThreads[CHAT_THREAD_ID]?.planSubmission).toBeUndefined();
    expect(state.chatThreads[CHAT_THREAD_ID]?.planSubmissionError).toBeUndefined();
    expect(state.chatThreads[CHAT_THREAD_ID]?.draftDocument).toBe(draftDocument);
    expect(state.chatThreads[targetId]?.mutation).toBeUndefined();
    expect(state.workspaceSession?.activeTabId).toBe('plan-target-tab');
  });

  for (const removeFails of [false, true]) {
    test(`handles source removal during destination startup (removal fails: ${removeFails})`, async () => {
      setup({ removeFails });
      await useAppStore
        .getState()
        .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, true);
      const input = sent[0]!;
      const summary = WorkspaceAgentSummarySchema.parse({
        kind: 'chat',
        threadId: CHAT_THREAD_ID,
        workspaceId: WORKSPACE_ID,
        title: 'Plan source',
        tabId: 'chat-tab',
        providerKind: 'codex',
        providerInstanceId: 'codex',
        modelId: 'gpt-5',
        activity: 'idle',
        createdAt: new Date(0).toISOString(),
        updatedAt: new Date(0).toISOString(),
        sortAt: new Date(0).toISOString(),
        lastResponseAt: null,
        completionId: null,
        sequence: 1,
      });
      const removal = useAppStore.getState().manageAgent(summary, 'remove');
      if (removeFails) {
        await expect(removal).rejects.toThrow('Removal failed');
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.planSubmission).toBeDefined();
        expect(useAppStore.getState().chatThreads[targetId]?.mutation).toBe('send');
        return;
      }
      await removal;
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toBeUndefined();
      expect(useAppStore.getState().chatThreads[targetId]?.mutation).toBeUndefined();
      expect(useAppStore.getState().chatThreads[targetId]?.sendStartedAt).toBeUndefined();
      expect(useAppStore.getState().chatThreads[targetId]?.sendAnchorMessageId).toBeUndefined();
      const failed = ChatMessageSchema.parse({
        id: input.messageId,
        threadId: targetId,
        role: 'user',
        content: input.content,
        status: 'failed',
        ordinal: 0,
        createdAt: input.createdAt,
        updatedAt: input.createdAt,
      });
      project({ ...target, thread: { ...target.thread, status: 'failed' } }, [failed]);
      useAppStore.setState((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [targetId]: { ...state.chatThreads[targetId]!, draft: 'Next message' },
        },
      }));
      await useAppStore.getState().sendChatMessage(targetId);
      expect(sent).toHaveLength(2);
      expect(sent[1]?.content).toBe('Next message');
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]).toBeUndefined();
    });
  }

  for (const removeFails of [false, true]) {
    test(`handles destination removal during startup (removal fails: ${removeFails})`, async () => {
      setup({ removeFails });
      await useAppStore
        .getState()
        .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, true);
      const summary = WorkspaceAgentSummarySchema.parse({
        kind: 'chat',
        threadId: targetId,
        workspaceId: WORKSPACE_ID,
        title: 'Plan destination',
        tabId: 'plan-target-tab',
        providerKind: 'codex',
        providerInstanceId: 'codex',
        modelId: 'gpt-5',
        activity: 'connecting',
        createdAt: new Date(0).toISOString(),
        updatedAt: new Date(0).toISOString(),
        sortAt: new Date(0).toISOString(),
        lastResponseAt: null,
        completionId: null,
        sequence: 1,
      });
      const removal = useAppStore.getState().manageAgent(summary, 'remove');
      if (removeFails) {
        await expect(removal).rejects.toThrow('Removal failed');
        expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.planSubmission).toBeDefined();
        expect(useAppStore.getState().chatThreads[targetId]?.mutation).toBe('send');
        return;
      }
      await removal;
      const state = useAppStore.getState();
      expect(state.chatThreads[targetId]).toBeUndefined();
      expect(state.chatThreads[CHAT_THREAD_ID]?.planSubmission).toBeUndefined();
      expect(state.chatThreads[CHAT_THREAD_ID]?.planSubmissionError?.messageId).toBe(planId);
      expect(state.chatThreads[CHAT_THREAD_ID]?.draft).toBe('Keep my feedback');
      expect(state.chatThreads[CHAT_THREAD_ID]?.draftDocument).toBe(draftDocument);
      expect(state.workspaceSession?.tabs.some((tab) => tab.id === 'chat-tab')).toBe(true);
      await useAppStore
        .getState()
        .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, false);
      expect(sent).toHaveLength(2);
      expect(sent[1]?.threadId).toBe(CHAT_THREAD_ID);
      expect(useAppStore.getState().chatThreads[targetId]).toBeUndefined();
    });
  }

  test('keeps the implementation destination open when another preview is opened', async () => {
    setup();
    await useAppStore
      .getState()
      .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, true);
    const session = useAppStore.getState().workspaceSession!;
    expect(session.tabGroups.some((group) => group.previewTabId === 'plan-target-tab')).toBe(false);
    const preview = {
      ...chatSession().tab,
      id: 'next-preview',
      threadId: 'next-thread' as ThreadId,
    };
    const next = insertWorkspacePreviewTab(session, preview);
    expect(next.tabs.some((tab) => tab.id === 'plan-target-tab')).toBe(true);
    expect(next.tabs.some((tab) => tab.id === 'chat-tab')).toBe(true);
  });

  for (const newChat of [false, true]) {
    test(`restores the source when startup is interrupted with a done user message (new Chat: ${newChat})`, async () => {
      setup();
      await useAppStore
        .getState()
        .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, newChat);
      const input = sent[0]!;
      const accepted = ChatMessageSchema.parse({
        id: input.messageId,
        threadId: input.threadId,
        role: 'user',
        content: input.content,
        status: 'done',
        ordinal: 1,
        createdAt: input.createdAt,
        updatedAt: input.createdAt,
      });
      const snapshot = newChat ? target : source;
      project({ ...snapshot, thread: { ...snapshot.thread, status: 'interrupted' } }, [accepted]);
      const state = useAppStore.getState();
      expect(state.chatThreads[CHAT_THREAD_ID]?.planSubmission).toBeUndefined();
      expect(state.chatThreads[input.threadId]?.mutation).toBeUndefined();
      expect(state.workspaceSession?.activeTabId).toBe('chat-tab');
      expect(state.chatThreads[CHAT_THREAD_ID]?.draft).toBe('Keep my feedback');
      expect(state.chatThreads[CHAT_THREAD_ID]?.draftDocument).toBe(draftDocument);
      await useAppStore
        .getState()
        .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, newChat);
      expect(sent).toHaveLength(2);
    });
  }

  for (const newChat of [false, true]) {
    test(`restores the source after Provider startup failure (new Chat: ${newChat})`, async () => {
      setup();
      await useAppStore
        .getState()
        .implementChatPlan(CHAT_THREAD_ID, planId, source.activePlan!.content, newChat);
      const input = sent[0]!;
      const failed = ChatMessageSchema.parse({
        id: input.messageId,
        threadId: input.threadId,
        role: 'user',
        content: input.content,
        status: 'failed',
        ordinal: 1,
        createdAt: input.createdAt,
        updatedAt: input.createdAt,
      });
      const snapshot = newChat ? target : source;
      project({ ...snapshot, thread: { ...snapshot.thread, status: 'failed' } }, [failed]);
      const state = useAppStore.getState();
      expect(state.chatThreads[CHAT_THREAD_ID]?.planSubmission).toBeUndefined();
      expect(state.chatThreads[CHAT_THREAD_ID]?.planSubmissionError?.messageId).toBe(planId);
      expect(state.workspaceSession?.activeTabId).toBe('chat-tab');
      expect(state.chatThreads[CHAT_THREAD_ID]?.draft).toBe('Keep my feedback');
      expect(state.chatThreads[input.threadId]?.mutation).toBeUndefined();
    });
  }
});

describe('External file tabs', () => {
  function installExternalBridge(open: () => Promise<unknown>) {
    const previous = globalThis.window;
    const closed: string[] = [];
    let writes = 0;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          updateWorkspaceSession: async (next: WorkspaceSession) => next,
          files: {
            external: {
              open,
              close: async (id: string) => {
                closed.push(id);
              },
            },
            write: async () => {
              writes++;
              throw new Error('External file must not be written');
            },
          },
        },
      },
    });
    return {
      closed,
      writes: () => writes,
      restore: () => {
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      },
    };
  }

  test('restored external tabs cannot create working copies or save legacy drafts', async () => {
    const { tab, session } = fileSession('legacy external draft');
    const external = { ...tab, externalPath: '/outside/file.ts' };
    const bridge = installExternalBridge(async () => null);
    try {
      useAppStore.setState({ workspaceSession: withTabs(session, [external]) });
      useAppStore.getState().initializeFileWorkingCopy(external, 'disk', BASELINE);
      expect(useAppStore.getState().fileWorkingCopies[external.id]).toBeUndefined();
      expect(await useAppStore.getState().saveFileTab(external.id)).toBe(false);
      expect(bridge.writes()).toBe(0);
    } finally {
      bridge.restore();
    }
  });

  test('canonical external identity deduplicates without consuming a same-name workspace tab', async () => {
    const { session, tab } = fileSession();
    let serial = 0;
    const bridge = installExternalBridge(async () => ({
      accessId: `access-${++serial}`,
      absolutePath: '/outside/file.ts',
      result: {
        kind: 'text',
        relativePath: 'file.ts',
        content: serial === 1 ? 'original' : 'updated',
        size: 7,
        mtime: 1,
        etag: '1-7',
      },
    }));
    let externalId: string | undefined;
    try {
      useAppStore.setState({ workspaceSession: session });
      await useAppStore.getState().openExternalFile('/outside/file.ts');
      externalId = useAppStore
        .getState()
        .workspaceSession?.tabs.find((entry) => entry.kind === 'file' && entry.externalPath)?.id;
      expect(externalId).toBeDefined();
      await useAppStore.getState().openExternalFile('/outside/alias.ts', { line: 7 });
      const current = useAppStore.getState();
      expect(current.workspaceSession?.tabs).toHaveLength(2);
      expect(current.workspaceSession?.tabs.some((entry) => entry.id === tab.id)).toBe(true);
      expect(current.workspaceSession?.activeTabId).toBe(externalId);
      expect(current.fileNavigationTargets[externalId!]?.line).toBe(7);
      expect(bridge.closed).toEqual(['access-1']);
      const { consumeExternalFileAccess } =
        await import('../src/renderer/features/files/external-file-resource');
      const refreshed = consumeExternalFileAccess(externalId!);
      expect(refreshed?.accessId).toBe('access-2');
      expect(refreshed?.result.kind === 'text' && refreshed.result.content).toBe('updated');
      await window.hearth.files.external.close(refreshed!.accessId);
    } finally {
      if (externalId) {
        const { releasePendingExternalFileAccess } =
          await import('../src/renderer/features/files/external-file-resource');
        releasePendingExternalFileAccess(externalId);
      }
      bridge.restore();
    }
  });

  test.each([String.raw`\\server\share\file.ts`, String.raw`\\?\UNC\server\share\file.ts`])(
    'opens a canonical Windows UNC file tab: %s',
    async (absolutePath) => {
      const bridge = installExternalBridge(async () => ({
        accessId: 'unc-access',
        absolutePath,
        result: {
          kind: 'text',
          relativePath: 'file.ts',
          content: 'outside',
          size: 7,
          mtime: 1,
          etag: '1-7',
        },
      }));
      let externalId: string | undefined;
      try {
        useAppStore.setState({ workspaceSession: createWorkspaceSession(WORKSPACE_ID) });
        await useAppStore.getState().openExternalFile('//server/share/file.ts', { line: 7 });
        const current = useAppStore.getState();
        const tab = current.workspaceSession?.tabs[0];
        externalId = tab?.id;
        expect(tab?.kind).toBe('file');
        if (tab?.kind !== 'file') throw new Error('Expected an external file tab');
        expect(tab.externalPath).toBe(absolutePath);
        expect(tab.relativePath).toBe('file.ts');
        expect(tab.title).toBe('file.ts');
        expect(current.workspaceSession?.activeTabId).toBe(tab.id);
        expect(current.fileNavigationTargets[tab.id]?.line).toBe(7);
        expect(await useAppStore.getState().saveFileTab(tab.id)).toBe(false);
        expect(bridge.writes()).toBe(0);
        expect(bridge.closed).toEqual([]);
      } finally {
        if (externalId) {
          const { releasePendingExternalFileAccess } =
            await import('../src/renderer/features/files/external-file-resource');
          releasePendingExternalFileAccess(externalId);
        }
        bridge.restore();
      }
    },
  );

  test('workspace switch during authorization closes the unused lease', async () => {
    const gate = deferred();
    const bridge = installExternalBridge(async () => {
      await gate.promise;
      return {
        accessId: 'stale-access',
        absolutePath: '/outside/file.ts',
        result: { kind: 'text', content: 'outside' },
      };
    });
    try {
      useAppStore.setState({ workspaceSession: fileSession().session });
      const opening = useAppStore.getState().openExternalFile('/outside/file.ts');
      const next = createWorkspaceSession('other-workspace' as WorkspaceId);
      useAppStore.setState({ workspaceSession: next });
      gate.resolve();
      await opening;
      expect(useAppStore.getState().workspaceSession).toBe(next);
      expect(bridge.closed).toEqual(['stale-access']);
    } finally {
      bridge.restore();
    }
  });
});

test('Workspace invalidation refreshes cached Chat after an older in-flight read without touching other Workspaces', async () => {
  const previous = globalThis.window;
  const threadId = 'gap-recovery-thread' as ThreadId;
  const snapshot = (sequence: number, status: ChatThreadSnapshot['thread']['status'] = 'idle') => {
    const value = chatSnapshot(sequence, '', status);
    return { ...value, thread: { ...value.thread, id: threadId } };
  };
  const stale = deferredValue<ChatThreadSnapshot>();
  const recovered = deferredValue<ChatThreadSnapshot>();
  const otherId = 'other-workspace-thread' as ThreadId;
  const other = {
    ...chatSnapshot(1),
    thread: {
      ...chatSnapshot(1).thread,
      id: otherId,
      workspaceId: 'other-workspace' as WorkspaceId,
    },
  };
  const reads: ThreadId[] = [];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        chat: {
          getThread: (id: ThreadId) => {
            reads.push(id);
            return reads.length === 1 ? stale.promise : recovered.promise;
          },
        },
      },
    },
  });
  try {
    const state = (snapshot: ChatThreadSnapshot) => ({
      snapshot,
      draft: 'unsaved draft',
      draftDirty: true,
      draftSaving: false,
      loading: false,
      status: snapshot.thread.status,
      observedSequence: 1,
    });
    useAppStore.setState({
      chatThreads: {
        [threadId]: { ...state(snapshot(1, 'running')), requiredSnapshotSequence: 1 },
        [otherId]: state(other),
      },
    });
    const pending = useAppStore.getState().loadChatThread(threadId);
    useAppStore.getState().invalidateWorkspaceChatSnapshots(WORKSPACE_ID);
    expect(reads).toEqual([threadId]);
    stale.resolve(snapshot(1, 'running'));
    await pending;
    for (let i = 0; i < 10 && reads.length < 2; i++) await Promise.resolve();
    expect(reads).toEqual([threadId, threadId]);
    recovered.resolve(snapshot(2));
    for (let i = 0; i < 10; i++) await Promise.resolve();
    expect(useAppStore.getState().chatThreads[threadId]).toMatchObject({
      status: 'idle',
      draft: 'unsaved draft',
      draftDirty: true,
      snapshot: { snapshotSequence: 2, thread: { status: 'idle' } },
    });
    expect(useAppStore.getState().chatThreads[otherId]?.snapshot).toBe(other);
  } finally {
    stale.resolve(snapshot(1));
    recovered.resolve(snapshot(2));
    if (previous === undefined) delete (globalThis as { window?: Window }).window;
    else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
  }
});

describe('Remote project activation', () => {
  for (const target of ['main', 'child'] as const) {
    test(`activates the selected remote ${target} instead of the local main Workspace`, async () => {
      const previous = useAppStore.getState();
      const previousWindow = globalThis.window;
      const profileId = 'host' as import('@hearth/contracts').SshConnectionProfileId;
      const project = terminalProject();
      const local = project.workspaces[0]!;
      const remoteMain = {
        ...local,
        id: 'remote-main' as WorkspaceId,
        bindingId: 'remote-binding' as import('@hearth/contracts').ProjectHostBindingId,
        path: '/remote',
      };
      const remoteChild = {
        ...remoteMain,
        id: 'remote-child' as WorkspaceId,
        path: '/remote/child',
        branch: 'feature',
        isMainWorktree: false,
      };
      project.workspaces = [local, remoteMain, remoteChild];
      project.hostBindings = [
        {
          id: remoteMain.bindingId,
          projectId: project.project.id,
          host: {
            kind: 'ssh',
            connectionProfileId: profileId,
          },
          rootPath: '/remote',
          workRootPath: null,
          vcs: 'git',
          state: 'ready',
          pathFlavor: 'posix',
          createdAt: project.project.createdAt,
          updatedAt: project.project.updatedAt,
        },
      ];
      const expected = target === 'main' ? remoteMain : remoteChild;
      const selected: WorkspaceId[] = [];
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            addRemoteProject: async () => ({ status: 'added', project, workspaceId: expected.id }),
            listProjects: async () => [project],
          },
        },
      });
      useAppStore.setState({
        projects: [],
        selectWorkspace: async (workspace) => {
          selected.push(workspace.id);
        },
      });
      try {
        await useAppStore.getState().addRemoteProject({
          connectionProfileId: profileId,
          operationId: crypto.randomUUID(),
          source: { kind: 'existing', input: { path: expected.path, mode: 'detect' } },
        });
        expect(selected).toEqual([expected.id]);
        expect(useAppStore.getState().projects).toEqual([project]);
      } finally {
        useAppStore.setState(previous);
        Object.defineProperty(globalThis, 'window', { configurable: true, value: previousWindow });
      }
    });
  }
});

for (const outcome of ['complete', 'delete', 'cancel'] as const) {
  test(`pending edit attachment import ${outcome} preserves draft ownership and shutdown ordering`, async () => {
    const tick = async () => {
      for (let index = 0; index < 10; index++) await Promise.resolve();
    };
    const previous = globalThis.window;
    let snapshot = chatSnapshot(0, 'ordinary draft');
    const draft = {
      messageId: 'edited-message' as ChatMessageId,
      content: 'latest edit',
      document: { version: 1 as const, images: [], contexts: [] },
    };
    snapshot.thread.editDraft = draft;
    let resolve!: (value: import('@hearth/contracts').ChatAttachmentImportResult) => void;
    const imported = new Promise<import('@hearth/contracts').ChatAttachmentImportResult>((done) => {
      resolve = done;
    });
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          chat: {
            updateEditDraft: async (input: import('@hearth/contracts').ChatEditDraftInput) => {
              snapshot = {
                ...snapshot,
                snapshotSequence: snapshot.snapshotSequence + 1,
                thread: { ...snapshot.thread, editDraft: input.draft ?? undefined },
              };
              return snapshot;
            },
          },
        },
      },
    });
    useAppStore.setState({
      workspaceSession: undefined,
      chatThreads: {
        [CHAT_THREAD_ID]: {
          snapshot,
          draft: 'ordinary draft',
          draftDirty: false,
          loading: false,
          observedSequence: 0,
        },
      },
    });
    const uploading = useAppStore
      .getState()
      .importChatEditAttachments(CHAT_THREAD_ID, draft, () => imported);
    try {
      await tick();
      expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.editAttachmentsPending).toBe(true);
      if (outcome === 'delete') useAppStore.setState({ chatThreads: {} });
      if (outcome === 'cancel')
        await useAppStore.getState().updateChatEditDraft({ threadId: CHAT_THREAD_ID, draft: null });
      let flushed = false;
      const shutdown = useAppStore
        .getState()
        .flushAllChatDrafts()
        .then(() => {
          flushed = true;
        });
      await tick();
      expect(flushed).toBe(false);
      resolve({
        files: [],
        images: [
          {
            id: '874a955d-ea22-47dd-b9d4-6c4977eb8af3',
            name: 'pasted.png',
            mimeType: 'image/png',
            sizeBytes: 68,
          },
        ],
      });
      await uploading;
      await shutdown;
      const current = useAppStore.getState().chatThreads[CHAT_THREAD_ID];
      if (outcome === 'delete') expect(current).toBeUndefined();
      else {
        expect(current?.draft).toBe('ordinary draft');
        expect(current?.editAttachmentsPending).toBe(false);
        if (outcome === 'cancel') expect(current?.snapshot?.thread.editDraft).toBeUndefined();
        else
          expect(current?.snapshot?.thread.editDraft?.document?.images[0]?.name).toBe('pasted.png');
      }
    } finally {
      resolve({ images: [], files: [] });
      await uploading.catch(() => undefined);
      if (previous === undefined) delete (globalThis as { window?: Window }).window;
      else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
    }
  });
}

test('application shutdown waits for mounted message editors to finish saving', async () => {
  let resolve!: () => void;
  let flushed = false;
  const deferred = new Promise<void>((done) => {
    resolve = done;
  });
  const unregister = useAppStore
    .getState()
    .registerChatEditDraftFlush('edit-shutdown' as ThreadId, async () => {
      flushed = true;
      await deferred;
    });
  let finished = false;
  const saving = useAppStore
    .getState()
    .flushAllChatDrafts()
    .then(() => {
      finished = true;
    });
  try {
    await Promise.resolve();
    expect(flushed).toBe(true);
    expect(finished).toBe(false);
    resolve();
    await saving;
    expect(finished).toBe(true);
  } finally {
    unregister();
    resolve();
  }
});

test('live updates never recreate a plan decision from restored history', () => {
  const initial = chatSnapshot();
  const plan = ChatMessageSchema.parse({
    id: 'historical-plan',
    threadId: CHAT_THREAD_ID,
    role: 'assistant',
    content: '# Previous plan',
    proposedPlan: true,
    status: 'done',
    ordinal: 1,
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  const reply = ChatMessageSchema.parse({
    ...plan,
    id: 'ordinary-reply',
    ordinal: 3,
    proposedPlan: false,
    content: 'Implementation is complete.',
  });
  initial.messages = [plan];
  initial.activePlan = undefined;
  useAppStore.setState({
    chatThreads: {
      [CHAT_THREAD_ID]: {
        snapshot: initial,
        observedSequence: 0,
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        status: 'idle',
      },
    },
  });
  useAppStore.getState().applyChatUpdated({
    eventId: 'ordinary-reply-event',
    type: 'chat.updated',
    createdAt: reply.updatedAt,
    workspaceId: WORKSPACE_ID,
    threadId: CHAT_THREAD_ID,
    sequence: 1,
    thread: initial.thread,
    messages: [reply],
    activePlan: null,
  });
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.activePlan).toBeUndefined();
});

test('authoritative plan decisions work outside the loaded page and clear without message changes', () => {
  const initial = chatSnapshot();
  initial.messages = [];
  const plan = ChatMessageSchema.parse({
    id: 'off-page-plan',
    threadId: CHAT_THREAD_ID,
    role: 'assistant',
    content: '# Current plan',
    proposedPlan: true,
    status: 'done',
    ordinal: 1,
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  const request = {
    id: 'current-plan-request',
    messageId: plan.id,
    turnId: 'current-plan-turn' as never,
  };
  useAppStore.setState({
    chatThreads: {
      [CHAT_THREAD_ID]: {
        snapshot: initial,
        observedSequence: 0,
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        status: 'idle',
      },
    },
  });
  const event = {
    eventId: 'plan-requested',
    type: 'chat.updated' as const,
    createdAt: plan.updatedAt,
    workspaceId: WORKSPACE_ID,
    threadId: CHAT_THREAD_ID,
    sequence: 1,
    thread: { ...initial.thread, pendingPlanRequest: request },
    activePlan: plan,
  };
  useAppStore.getState().applyChatUpdated(event);
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.activePlan?.id).toBe(
    plan.id,
  );
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.messages).toEqual([]);
  useAppStore.getState().applyChatUpdated({
    ...event,
    eventId: 'plan-consumed',
    sequence: 2,
    thread: { ...event.thread, pendingPlanRequest: undefined },
    activePlan: null,
  });
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.activePlan).toBeUndefined();
  useAppStore.getState().applyChatUpdated({ ...event, eventId: 'late-plan-event', sequence: 1 });
  expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.activePlan).toBeUndefined();
});

for (const update of ['event', 'snapshot'] as const) {
  for (const outcome of ['approved', 'superseded', 'replaced'] as const) {
    test(`releases an obsolete plan dismissal before closing its successor (${update}, ${outcome})`, async () => {
      const previous = globalThis.window;
      const threadId = `plan-dismissal-${update}-${outcome}` as ThreadId;
      const initial = chatSnapshot();
      initial.thread = { ...initial.thread, id: threadId };
      const firstPlan = ChatMessageSchema.parse({
        id: 'first-dismissal-plan',
        threadId: threadId,
        turnId: 'first-plan-turn',
        role: 'assistant',
        content: '# First plan',
        proposedPlan: true,
        status: 'done',
        ordinal: 0,
        createdAt: new Date(0).toISOString(),
        updatedAt: new Date(0).toISOString(),
      });
      const secondPlan = ChatMessageSchema.parse({
        ...firstPlan,
        id: 'second-dismissal-plan',
        turnId: 'second-plan-turn',
        ordinal: 1,
      });
      initial.activePlan = firstPlan;
      initial.messages = [firstPlan];
      initial.thread.pendingPlanRequest = {
        id: 'first-request',
        messageId: firstPlan.id,
        turnId: firstPlan.turnId!,
      };
      const successor: ChatThreadSnapshot = {
        ...initial,
        snapshotSequence: 3,
        activePlan: secondPlan,
        messages: [firstPlan, secondPlan],
        thread: {
          ...initial.thread,
          pendingPlanRequest: {
            id: 'second-request',
            messageId: secondPlan.id,
            turnId: secondPlan.turnId!,
          },
        },
      };
      const resolved: ChatThreadSnapshot = {
        ...initial,
        snapshotSequence: 2,
        activePlan: undefined,
        thread: {
          ...initial.thread,
          pendingPlanRequest: undefined,
          implementedPlans:
            outcome === 'approved'
              ? [
                  {
                    messageId: firstPlan.id,
                    targetThreadId: threadId,
                    targetMessageId: 'implementation',
                  },
                ]
              : undefined,
        },
      };
      const firstReply = Promise.withResolvers<{ action: 'plan.dismiss'; sequence: number }>();
      const secondReply = Promise.withResolvers<{ action: 'plan.dismiss'; sequence: number }>();
      const calls: string[] = [];
      let durable = initial;
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            chat: {
              action: async (_threadId: ThreadId, input: { messageId: string }) => {
                calls.push(input.messageId);
                return input.messageId === firstPlan.id ? firstReply.promise : secondReply.promise;
              },
              getThread: async () => durable,
            },
          },
        },
      });
      useAppStore.setState({
        chatThreads: {
          [threadId]: {
            snapshot: initial,
            observedSequence: 0,
            draft: '',
            draftDirty: false,
            draftSaving: false,
            loading: false,
            status: 'idle',
          },
        },
      });
      const apply = async (snapshot: ChatThreadSnapshot) => {
        if (update === 'event') {
          useAppStore.getState().applyChatUpdated({
            type: 'chat.updated',
            eventId: crypto.randomUUID(),
            createdAt: new Date().toISOString(),
            workspaceId: WORKSPACE_ID,
            threadId: threadId,
            sequence: snapshot.snapshotSequence,
            thread: snapshot.thread,
            activePlan: snapshot.activePlan ?? null,
          });
        } else {
          durable = snapshot;
          useAppStore.setState((state) => ({
            chatThreads: {
              ...state.chatThreads,
              [threadId]: {
                ...state.chatThreads[threadId]!,
                requiredSnapshotSequence: snapshot.snapshotSequence,
              },
            },
          }));
          await useAppStore.getState().loadChatThread(threadId);
        }
      };
      const firstClose = useAppStore.getState().dismissChatPlan(threadId, firstPlan.id);
      try {
        expect(useAppStore.getState().chatThreads[threadId]?.dismissedPlanMessageId).toBe(
          firstPlan.id,
        );
        await apply({ ...initial, snapshotSequence: 1 });
        expect(useAppStore.getState().chatThreads[threadId]?.dismissedPlanMessageId).toBe(
          firstPlan.id,
        );
        await useAppStore.getState().dismissChatPlan(threadId, firstPlan.id);
        expect(calls).toEqual([firstPlan.id]);
        if (outcome === 'superseded') {
          firstReply.resolve({ action: 'plan.dismiss', sequence: 2 });
          await firstClose;
          expect(useAppStore.getState().chatThreads[threadId]?.dismissedPlanMessageId).toBe(
            firstPlan.id,
          );
        }
        await apply(outcome === 'replaced' ? successor : resolved);
        expect(
          useAppStore.getState().chatThreads[threadId]?.dismissedPlanMessageId,
        ).toBeUndefined();
        if (outcome !== 'replaced') await apply(successor);
        const secondClose = useAppStore.getState().dismissChatPlan(threadId, secondPlan.id);
        await useAppStore.getState().dismissChatPlan(threadId, secondPlan.id);
        expect(calls).toEqual([firstPlan.id, secondPlan.id]);
        if (outcome === 'approved') firstReply.reject(new Error('Obsolete close failed'));
        else firstReply.resolve({ action: 'plan.dismiss', sequence: 2 });
        await firstClose;
        expect(useAppStore.getState().chatThreads[threadId]?.dismissedPlanMessageId).toBe(
          secondPlan.id,
        );
        expect(useAppStore.getState().chatThreads[threadId]?.error).toBeUndefined();
        await apply({
          ...successor,
          snapshotSequence: 4,
          activePlan: undefined,
          thread: {
            ...successor.thread,
            pendingPlanRequest: undefined,
            dismissedPlanMessageIds: [secondPlan.id],
          },
        });
        secondReply.resolve({ action: 'plan.dismiss', sequence: 4 });
        await secondClose;
        expect(
          useAppStore.getState().chatThreads[threadId]?.dismissedPlanMessageId,
        ).toBeUndefined();
      } finally {
        firstReply.resolve({ action: 'plan.dismiss', sequence: 2 });
        secondReply.resolve({ action: 'plan.dismiss', sequence: 4 });
        await firstClose;
        if (previous === undefined) delete (globalThis as { window?: Window }).window;
        else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
      }
    });
  }
}

test('new Chat waits for explicit choices across Workspaces and ignores failed or Plan-only edits', async () => {
  const previous = globalThis.window;
  const values = new Map<string, string>();
  const { session } = chatSession();
  const pending = deferredValue<ChatThreadSnapshot>();
  const providerId = 'remembered-store-provider' as ProviderInstanceId;
  let backend = chatSnapshot();
  backend.thread = {
    ...backend.thread,
    providerInstanceId: providerId,
    modelId: 'chosen',
    modelOptions: {},
    autoAcceptPermissions: false,
  };
  let calls = 0;
  let rejectUpdate = false;
  const creations: Array<Record<string, unknown>> = [];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      localStorage: {
        getItem: (key: string) => values.get(key) ?? null,
        setItem: (key: string, value: string) => values.set(key, value),
      },
      hearth: {
        chat: {
          updateConfiguration: async (input: Record<string, unknown>) => {
            if (rejectUpdate) throw new Error('Configuration failed');
            if (++calls === 1) return pending.promise;
            backend = {
              ...backend,
              snapshotSequence: backend.snapshotSequence + 1,
              thread: { ...backend.thread, ...input },
            };
            return backend;
          },
          getThread: async () => backend,
          createTab: async (input: Record<string, unknown>) => {
            creations.push(input);
            return { workspaceSession: withTabs(session, []), snapshot: backend };
          },
        },
      },
    },
  });
  try {
    useAppStore.setState({
      workspaceSession: withTabs(
        { ...session, workspaceId: 'different-workspace' as WorkspaceId },
        [],
      ),
      workspaceProviderEntries: {},
      providerEntries: [
        {
          config: { instanceId: providerId, enabled: true },
          snapshot: {
            status: 'ready',
            models: [
              {
                id: 'chosen',
                name: 'Chosen',
                availability: 'available',
                reasoningEfforts: [],
                serviceTiers: [],
              },
            ],
            runtimeModes: ['codex-default', 'codex-full-access'],
            defaultRuntimeMode: 'codex-default',
            supportsAutoAcceptPermissions: true,
          },
        } as ProviderSettingsEntry,
      ],
      chatThreads: {
        [CHAT_THREAD_ID]: {
          snapshot: backend,
          draft: '',
          draftDirty: false,
          draftSaving: false,
          loading: false,
          observedSequence: 0,
        },
      },
    });
    const changing = useAppStore
      .getState()
      .configureChatThread(CHAT_THREAD_ID, { field: 'runtimeMode', value: 'codex-full-access' });
    const creating = useAppStore.getState().createTab('chat');
    await Promise.resolve();
    expect(creations).toHaveLength(0);
    backend = {
      ...backend,
      snapshotSequence: 2,
      thread: { ...backend.thread, runtimeMode: 'codex-full-access' },
    };
    pending.resolve(backend);
    await Promise.all([changing, creating]);
    expect(creations[0]).toMatchObject({
      workspaceId: 'different-workspace',
      providerInstanceId: providerId,
      modelId: 'chosen',
      runtimeMode: 'codex-full-access',
      interactionMode: 'default',
    });
    const saved = [...values.entries()];
    await useAppStore
      .getState()
      .configureChatThread(CHAT_THREAD_ID, { field: 'interactionMode', value: 'plan' });
    expect([...values.entries()]).toEqual(saved);
    rejectUpdate = true;
    await useAppStore
      .getState()
      .configureChatThread(CHAT_THREAD_ID, { field: 'runtimeMode', value: 'codex-default' });
    expect([...values.entries()]).toEqual(saved);
    expect(useAppStore.getState().chatThreads[CHAT_THREAD_ID]?.snapshot?.thread.runtimeMode).toBe(
      'codex-full-access',
    );
    await useAppStore.getState().createTab('chat');
    expect(creations[1]).toMatchObject({
      runtimeMode: 'codex-full-access',
      interactionMode: 'default',
    });
    expect([...values.entries()]).toEqual(saved);
  } finally {
    if (previous === undefined) delete (globalThis as { window?: Window }).window;
    else Object.defineProperty(globalThis, 'window', { configurable: true, value: previous });
  }
});
