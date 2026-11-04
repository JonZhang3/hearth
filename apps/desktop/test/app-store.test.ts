import type {
  BrowserTab,
  FileDiskBaseline,
  GitDiffTab,
  RuntimeMode,
  WorkspaceSession,
} from '@hearth/contracts';
import { afterEach, describe, expect, test } from 'bun:test';

import { ChatMessageSchema } from '@hearth/contracts';
import type {
  ChatMessageId,
  ChatTab,
  ChatThreadSnapshot,
  FileTab,
  ProviderInstanceId,
  ThreadId,
  WorkspaceId,
} from '@hearth/contracts';
import {
  normalizeWorkspaceSession,
  createTerminalTab,
  createWorkspaceSession,
  insertWorkspaceTab,
} from '@hearth/core';

import { useAppStore, isChatComposerSubmitting } from '../src/renderer/store/app-store';
import { useAgentNavigation } from '../src/renderer/store/agent-navigation';

const WORKSPACE_ID = 'workspace-files' as WorkspaceId;
const BASELINE: FileDiskBaseline = { kind: 'existing', mtime: 1, size: 4, etag: '1-4' };
const NEXT_BASELINE: FileDiskBaseline = { kind: 'existing', mtime: 2, size: 8, etag: '2-8' };
const CHAT_THREAD_ID = 'thread-chat-store' as ThreadId;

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

/** Projects a Terminal fixture into the lightweight Agent summary used by Sidebar receipts. */

/** Creates the application snapshot needed by Terminal pane visibility tests. */

/** Creates the Project tree used to resolve notification targets back to a Workspace. */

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
