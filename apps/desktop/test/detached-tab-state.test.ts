import { afterEach, expect, test } from 'bun:test';
import { createTerminalTab, createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import {
  ThreadIdSchema,
  ChatThreadSchema,
  type WorkspaceId,
  type DetachedTabState,
  type WorkspaceSession,
} from '@hearth/contracts';
import { useAppStore, withChatDraftMutation } from '../src/renderer/store/app-store';

const original = useAppStore.getState();
const originalWindow = globalThis.window;
const workspaceId = 'shared-workspace' as WorkspaceId;
const otherId = 'other-workspace' as WorkspaceId;
const threadId = ThreadIdSchema.parse('shared-thread');
const variant = ThreadIdSchema.parse('variant-thread');
const tick = () => new Promise((resolve) => setTimeout(resolve, 0));
function setup() {
  const tab = createTerminalTab({ id: 'terminal', paneId: 'pane' });
  const session = insertWorkspaceTab(createWorkspaceSession(workspaceId), tab);
  const other = createWorkspaceSession(otherId);
  useAppStore.setState({
    workspaceSessions: { [workspaceId]: session },
    workspaceSession: other,
    autoSaveMode: 'off',
  });
  return { session, other };
}
afterEach(() => {
  useAppStore.setState(original, true);
  if (originalWindow)
    Object.defineProperty(globalThis, 'window', { configurable: true, value: originalWindow });
  else delete (globalThis as { window?: Window }).window;
});
test('script launched from an inactive Chat uses its explicit Workspace and group', async () => {
  const { session, other } = setup();
  const calls: unknown[] = [];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        scripts: {
          run: async (input: unknown) => {
            calls.push(input);
            return {
              workspaceSession: session,
              disposition: 'created',
              run: { id: 'chat-script-run', workspaceId, tabId: 'terminal' },
            };
          },
        },
      },
    },
  });
  await useAppStore.getState().runScript('script' as never, session.focusedGroupId, workspaceId);
  expect(calls).toEqual([
    { scriptId: 'script', workspaceId, targetGroupId: session.focusedGroupId },
  ]);
  expect(useAppStore.getState().workspaceSession).toBe(other);
  expect(useAppStore.getState().workspaceSessions[workspaceId]).toBe(session);
});

test('a missing explicit script Workspace never falls back to the selected Workspace', async () => {
  setup();
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        scripts: {
          run: async () => {
            throw new Error('Unexpected script launch');
          },
        },
      },
    },
  });
  await useAppStore.getState().runScript('script' as never, undefined, 'removed' as WorkspaceId);
});

test('inactive Workspace mutations update the canonical session without changing Main selection', async () => {
  const { session, other } = setup();
  const writes: WorkspaceSession[] = [];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        updateWorkspaceSession: async (value: WorkspaceSession) => {
          writes.push(value);
          return value;
        },
        getWorkspaceSession: async () => {
          throw new Error('An owned session must not be reloaded');
        },
      },
    },
  });
  await useAppStore.getState().setTerminalTitle(workspaceId, 'terminal', 'Shared title');
  const state = useAppStore.getState();
  expect(state.workspaceSession).toBe(other);
  expect(state.workspaceSessions[workspaceId]?.tabs[0]?.customTitle).toBe('Shared title');
  expect(writes).toHaveLength(1);
  expect(session.tabs[0]?.title).not.toBe('Shared title');
  useAppStore.setState({ selectedWorkspaceSessionId: workspaceId });
  expect(useAppStore.getState().workspaceSession).toBe(state.workspaceSessions[workspaceId]);
});
test('concurrent saves in different Workspaces retain both normalized responses', async () => {
  setup();
  const another = insertWorkspaceTab(
    createWorkspaceSession(otherId),
    createTerminalTab({ id: 'other-terminal', paneId: 'other-pane' }),
  );
  useAppStore.setState({ workspaceSession: another });
  const completions = new Map<string, (session: WorkspaceSession) => void>();
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        updateWorkspaceSession: (session: WorkspaceSession) =>
          new Promise((resolve) => completions.set(session.workspaceId, resolve)),
      },
    },
  });
  const a = useAppStore.getState().setTerminalTitle(workspaceId, 'terminal', 'A');
  const b = useAppStore.getState().setTerminalTitle(otherId, 'other-terminal', 'B');
  await tick();
  completions.get(otherId)!({
    ...useAppStore.getState().workspaceSessions[otherId]!,
    updatedAt: new Date(1).toISOString(),
  });
  await b;
  completions.get(workspaceId)!({
    ...useAppStore.getState().workspaceSessions[workspaceId]!,
    updatedAt: new Date(2).toISOString(),
  });
  await a;
  expect(useAppStore.getState().workspaceSessions[workspaceId]?.updatedAt).toBe(
    new Date(2).toISOString(),
  );
  expect(useAppStore.getState().workspaceSession?.workspaceId).toBe(otherId);
});
test('an async draft import holds the same Workspace queue as version switching', async () => {
  const { session } = setup();
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId,
    title: 'Chat',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 0,
    configurationLocked: false,
    draft: '',
    status: 'idle',
    activeTurnId: null,
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  const chat = {
    id: 'chat',
    kind: 'chat' as const,
    status: 'ready' as const,
    workspaceId,
    threadId,
    title: 'Chat',
    createdAt: thread.createdAt,
  };
  useAppStore.setState((state) => ({
    workspaceSessions: {
      ...state.workspaceSessions,
      [workspaceId]: insertWorkspaceTab(session, chat),
    },
    chatThreads: {
      [threadId]: {
        snapshot: { thread, messages: [], activities: [], snapshotSequence: 0 },
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        observedSequence: 0,
      },
    },
  }));
  const order: string[] = [];
  let release!: () => void;
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        chat: {
          selectVersion: async () => {
            order.push('version');
            return {
              workspaceSession: useAppStore.getState().workspaceSessions[workspaceId],
              snapshot: {
                thread: { ...thread, id: variant },
                messages: [],
                activities: [],
                snapshotSequence: 1,
              },
            };
          },
        },
      },
    },
  });
  const attachment = withChatDraftMutation(threadId, async (target) => {
    expect(target).toBe(threadId);
    order.push('import');
    await new Promise<void>((resolve) => (release = resolve));
    order.push('saved');
  });
  await tick();
  const switching = useAppStore
    .getState()
    .selectChatVersion({ threadId, messageKey: 'message', variantThreadId: variant });
  await tick();
  expect(order).toEqual(['import']);
  release();
  await Promise.all([attachment, switching]);
  expect(order).toEqual(['import', 'saved', 'version']);
  expect(useAppStore.getState().workspaceSession?.workspaceId).toBe(otherId);
});

test('final shared draft flush waits for an in-flight attachment operation', async () => {
  setup();
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId,
    title: 'Chat',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    status: 'idle',
    activeTurnId: null,
    messageCount: 0,
    configurationLocked: false,
    draft: '',
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        snapshot: { thread, messages: [], activities: [], snapshotSequence: 0 },
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        observedSequence: 0,
      },
    },
  });
  let finish!: () => void;
  const attachment = withChatDraftMutation(
    threadId,
    () => new Promise<void>((resolve) => (finish = resolve)),
  );
  await tick();
  let flushed = false;
  const flushing = useAppStore
    .getState()
    .flushAllChatDrafts()
    .then(() => {
      flushed = true;
    });
  await tick();
  expect(flushed).toBe(false);
  finish();
  await Promise.all([attachment, flushing]);
  expect(flushed).toBe(true);
});

test('a queued layout write cannot restore the previous Chat version or drop a new resource', async () => {
  const { session } = setup();
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId,
    title: 'Chat',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 0,
    configurationLocked: false,
    draft: '',
    status: 'idle',
    activeTurnId: null,
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  const chat = {
    id: 'chat',
    kind: 'chat' as const,
    status: 'ready' as const,
    workspaceId,
    threadId,
    title: 'Chat',
    createdAt: thread.createdAt,
  };
  const originalSession = insertWorkspaceTab(session, chat);
  useAppStore.setState({
    workspaceSession: originalSession,
    chatThreads: {
      [threadId]: {
        snapshot: { thread, messages: [], activities: [], snapshotSequence: 0 },
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        observedSequence: 0,
      },
    },
  });
  let release!: () => void;
  const writes: WorkspaceSession[] = [];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        updateWorkspaceSession: async (session: WorkspaceSession) => {
          writes.push(session);
          return session;
        },
        chat: {
          selectVersion: () =>
            new Promise(
              (resolve) =>
                (release = () =>
                  resolve({
                    workspaceSession: insertWorkspaceTab(
                      {
                        ...originalSession,
                        tabs: originalSession.tabs.map((tab) =>
                          tab.id === 'chat' ? { ...chat, threadId: variant } : tab,
                        ),
                      },
                      {
                        ...chat,
                        id: 'new-resource',
                        threadId: ThreadIdSchema.parse('new-resource-thread'),
                      },
                    ),
                    snapshot: {
                      thread: { ...thread, id: variant },
                      messages: [],
                      activities: [],
                      snapshotSequence: 1,
                    },
                  })),
            ),
        },
      },
    },
  });
  const switching = useAppStore
    .getState()
    .selectChatVersion({ threadId, messageKey: 'message', variantThreadId: variant });
  await tick();
  const selecting = useAppStore.getState().activateTab('terminal');
  await tick();
  expect(writes).toHaveLength(0);
  release();
  await Promise.all([switching, selecting]);
  expect(writes).toHaveLength(1);
  expect(writes[0]?.tabs.find((tab) => tab.id === 'chat')).toMatchObject({ threadId: variant });
  expect(writes[0]?.tabs.some((tab) => tab.id === 'new-resource')).toBe(true);
  expect(writes[0]?.activeTabId).toBe('terminal');
  expect(
    useAppStore.getState().workspaceSession?.tabs.some((tab) => tab.id === 'new-resource'),
  ).toBe(true);
});

test('relocation commits its destination before a delayed native state event', async () => {
  const source = { workspaceId, tabId: 'relocating-chat' };
  const states: DetachedTabState[] = [
    { ...source, generation: 1, kind: 'chat', phase: 'detached' },
  ];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        detachedTabs: {
          relocate: async () => undefined,
          onChanged: (callback: (states: DetachedTabState[]) => void) => callback(states),
          onClose: () => undefined,
          onReturn: () => undefined,
          onNotification: () => undefined,
          onFreeze: () => undefined,
          onFlush: () => undefined,
        },
      },
    },
  });
  const { relocateDetachedTab, useDetachedTabs, initializeDetachedTabs } =
    await import('../src/renderer/features/detached-tabs/detached-tab-state');
  const { tabWindows, tabTargetKey } =
    await import('../src/renderer/features/detached-tabs/tab-hosts');
  const destination = { ...source, workspaceId: otherId };
  const child = { closed: false } as Window;
  initializeDetachedTabs();
  tabWindows.set(tabTargetKey(source), child);
  try {
    let committed = false;
    await relocateDetachedTab(source, destination, () => {
      expect(useDetachedTabs.getState().states[0]?.workspaceId).toBe(otherId);
      expect(tabWindows.get(tabTargetKey(destination))).toBe(child);
      committed = true;
    });
    expect(committed).toBe(true);
  } finally {
    useDetachedTabs.setState({ states: [] });
    tabWindows.delete(tabTargetKey(source));
    tabWindows.delete(tabTargetKey(destination));
  }
});

for (const operation of [
  'script',
  'existing-script',
  'create-chat',
  'open-chat',
  'import-chat',
  'provider-terminal',
] as const) {
  for (const switchWorkspace of [false, true]) {
    test(`${operation} retains its returned Tab after a later save (switch Workspace: ${switchWorkspace})`, async () => {
      const { session, other } = setup();
      let finish!: (value: unknown) => void;
      let started!: () => void;
      const requestStarted = new Promise<void>((resolve) => {
        started = resolve;
      });
      const reply = new Promise((resolve) => {
        finish = resolve;
      });
      const request = () => {
        started();
        return reply;
      };
      const activations: string[] = [];
      const writes: WorkspaceSession[] = [];
      const thread = ChatThreadSchema.parse({
        id: threadId,
        workspaceId,
        title: 'Created Chat',
        providerInstanceId: 'codex',
        modelId: 'model',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        draft: '',
        status: 'idle',
        activeTurnId: null,
        createdAt: new Date(0).toISOString(),
        updatedAt: new Date(0).toISOString(),
      });
      const added = operation.endsWith('chat')
        ? {
            id: 'created-resource',
            kind: 'chat' as const,
            status: 'ready' as const,
            workspaceId,
            threadId,
            title: thread.title,
            createdAt: thread.createdAt,
          }
        : createTerminalTab({ id: 'created-resource', paneId: 'created-pane' });
      const returned = insertWorkspaceTab(session, added);
      useAppStore.setState({
        selectedWorkspaceSessionId: workspaceId,
        selectWorkspace: async () => {},
        activateTab: async (id) => {
          activations.push(id);
        },
      });
      Object.defineProperty(globalThis, 'window', {
        configurable: true,
        value: {
          hearth: {
            scripts: { run: request },
            chat: { createTab: request, openTab: request, importProviderHistory: request },
            terminal: { createProviderTab: request },
            updateWorkspaceSession: async (value: WorkspaceSession) => {
              writes.push(value);
              return value;
            },
          },
        },
      });
      const store = useAppStore.getState();
      const pending =
        operation === 'script' || operation === 'existing-script'
          ? store.runScript('script' as never)
          : operation === 'create-chat'
            ? store.createTab('chat')
            : operation === 'open-chat'
              ? store.openChatThread({ id: workspaceId } as never, threadId)
              : operation === 'import-chat'
                ? store.importProviderHistory(
                    workspaceId,
                    'codex' as never,
                    'session',
                    session.focusedGroupId,
                  )
                : store.createProviderTerminal('codex' as never);
      await requestStarted;
      if (switchWorkspace)
        useAppStore.setState({
          selectedWorkspaceSessionId: otherId,
          workspaceError: 'Other Workspace error',
        });
      finish({
        workspaceSession: returned,
        snapshot: { thread, messages: [], activities: [], snapshotSequence: 1 },
        run: { id: 'run', tabId: added.id },
        disposition: operation === 'existing-script' ? 'existing' : 'created',
      });
      await pending;
      expect(useAppStore.getState().workspaceSessions[workspaceId]?.tabs).toContainEqual(added);
      expect(useAppStore.getState().workspaceSession?.workspaceId).toBe(
        switchWorkspace ? otherId : workspaceId,
      );
      expect(useAppStore.getState().workspaceSessions[otherId]).toBe(other);
      if (switchWorkspace) {
        expect(activations).toEqual([]);
        expect(useAppStore.getState().workspaceError).toBe('Other Workspace error');
      } else if (['existing-script', 'open-chat', 'import-chat'].includes(operation))
        expect(activations).toEqual([added.id]);
      await useAppStore
        .getState()
        .setTerminalTitle(workspaceId, 'terminal', 'Updated in independent window');
      expect(writes.at(-1)?.tabs).toContainEqual(added);
      expect(writes.at(-1)?.tabs.find((tab) => tab.id === 'terminal')).toMatchObject({
        customTitle: 'Updated in independent window',
      });
    });
  }
}

test('closing a background Chat Tab preserves its running turn and Main selection', async () => {
  const { session, other } = setup();
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId,
    title: 'Running Chat',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    draft: '',
    status: 'running',
    activeTurnId: 'active-turn',
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  const chat = {
    id: 'running-chat',
    kind: 'chat' as const,
    status: 'ready' as const,
    workspaceId,
    threadId,
    title: 'Running Chat',
    createdAt: thread.createdAt,
  };
  useAppStore.setState({
    workspaceSessions: {
      ...useAppStore.getState().workspaceSessions,
      [workspaceId]: insertWorkspaceTab(session, chat),
    },
    chatThreads: {
      [threadId]: {
        snapshot: { thread, messages: [], activities: [], snapshotSequence: 0 },
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        observedSequence: 0,
      },
    },
  });
  let interrupted = false;
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        updateWorkspaceSession: async (value: WorkspaceSession) => value,
        chat: {
          interrupt: async () => {
            interrupted = true;
            throw new Error('Must not interrupt');
          },
        },
      },
    },
  });
  await useAppStore.getState().closeTab(chat.id, false, workspaceId);
  expect(interrupted).toBe(false);
  expect(useAppStore.getState().workspaceSession).toBe(other);
  expect(
    useAppStore.getState().workspaceSessions[workspaceId]?.tabs.some((tab) => tab.id === chat.id),
  ).toBe(false);
  expect(useAppStore.getState().chatThreads[threadId]?.snapshot?.thread.activeTurnId).toBe(
    'active-turn',
  );
});

test('Terminal confirmation closes its original Workspace even when Main displays another', async () => {
  const { other } = setup();
  const requests: Array<{ workspaceId: WorkspaceId; confirmedRunningProcess: boolean }> = [];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        updateWorkspaceSession: async (value: WorkspaceSession) => value,
        terminal: {
          closeTab: async (input: (typeof requests)[number]) => {
            requests.push(input);
            return input.confirmedRunningProcess
              ? { status: 'closed' }
              : { status: 'confirmation-required', processes: [] };
          },
        },
      },
    },
  });
  await useAppStore.getState().closeTab('terminal', false, workspaceId);
  expect(useAppStore.getState().terminalCloseConfirmation?.workspaceId).toBe(workspaceId);
  expect(useAppStore.getState().workspaceSessions[workspaceId]?.tabs).toHaveLength(1);
  await useAppStore.getState().confirmTerminalClose();
  expect(requests.map((request) => request.workspaceId)).toEqual([workspaceId, workspaceId]);
  expect(useAppStore.getState().workspaceSessions[workspaceId]?.tabs).toHaveLength(0);
  expect(useAppStore.getState().workspaceSession).toBe(other);
});

test('a failed background Tab save restores the Tab without selecting its Workspace', async () => {
  const { other } = setup();
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        updateWorkspaceSession: async () => {
          throw new Error('Save failed');
        },
        terminal: { closeTab: async () => ({ status: 'closed' }) },
      },
    },
  });
  await useAppStore.getState().closeTab('terminal', false, workspaceId);
  expect(
    useAppStore
      .getState()
      .workspaceSessions[workspaceId]?.tabs.some((tab) => tab.id === 'terminal'),
  ).toBe(true);
  expect(useAppStore.getState().workspaceSession).toBe(other);
  expect(useAppStore.getState().workspaceError).toBe('Save failed');
});

test('failed detached close keeps content in its child throughout persistence', async () => {
  const { other } = setup();
  const { tabWindows, tabSurfaces, tabTargetKey } =
    await import('../src/renderer/features/detached-tabs/tab-hosts');
  const target = { workspaceId, tabId: 'terminal' };
  const key = tabTargetKey(target);
  const child = { closed: false } as Window;
  // No DOM adoption APIs: touching them before a successful save must fail this test.
  const container = { style: { visibility: '' } } as HTMLElement;
  tabWindows.set(key, child);
  tabSurfaces.set(key, {
    container,
  } as import('../src/renderer/features/detached-tabs/tab-hosts').TabSurface);
  let rejectSave!: (error: Error) => void;
  const closing: boolean[] = [];
  let destroyed = false;
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        updateWorkspaceSession: () =>
          new Promise((_resolve, reject) => {
            rejectSave = reject;
          }),
        terminal: { closeTab: async () => ({ status: 'closed' }) },
        detachedTabs: {
          setClosing: async (_target: unknown, value: boolean) => {
            closing.push(value);
          },
          cancel: async () => {
            destroyed = true;
          },
        },
      },
    },
  });
  try {
    const operation = useAppStore.getState().closeTab('terminal', false, workspaceId);
    await tick();
    expect(closing).toEqual([true]);
    expect(container.style.visibility).toBe('');
    expect(destroyed).toBe(false);
    rejectSave(new Error('Save failed'));
    await operation;
    expect(closing).toEqual([true, false]);
    expect(container.style.visibility).toBe('');
    expect(destroyed).toBe(false);
    expect(useAppStore.getState().workspaceSession).toBe(other);
    expect(
      useAppStore
        .getState()
        .workspaceSessions[workspaceId]?.tabs.some((tab) => tab.id === 'terminal'),
    ).toBe(true);
  } finally {
    tabWindows.delete(key);
    tabSurfaces.delete(key);
  }
});
