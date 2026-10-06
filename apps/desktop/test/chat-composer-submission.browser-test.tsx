import '../src/renderer/index.css';
import {
  ChatMessageSchema,
  ThreadIdSchema,
  type ChatComposerSubmission,
  type ChatSendInput,
  type ChatSubmissionKey,
  type ChatSubmissionRestoreInput,
  type ChatDraftUpdateInput,
} from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { isChatComposerSubmitting, useAppStore } from '../src/renderer/store/app-store';

const threadId = ThreadIdSchema.parse('fixture-chat');
const original = {
  sendChatMessage: useAppStore.getState().sendChatMessage,
  interruptChatThread: useAppStore.getState().interruptChatThread,
  setChatDraft: useAppStore.getState().setChatDraft,
};

/** A real Chat View with controllable, durable-like IPC outcomes and no native Provider calls. */
async function mount() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.height = '0';
  host.style.flex = '1';
  let backend = structuredClone(useAppStore.getState().chatThreads[threadId]!.snapshot!);
  backend.thread = {
    ...backend.thread,
    interactionMode: 'default',
    status: 'idle',
    activeTurnId: null,
    draft: '',
    composerSubmissions: [],
  };
  backend.messages = [];
  backend.activities = [];
  backend.pendingInteractions = [];
  const commands = new Map<string, ChatSendInput>();
  const submissions = new Map<string, ChatComposerSubmission>();
  let mode: 'direct' | 'queue' = 'direct';
  const publish = () => {
    backend = {
      ...backend,
      snapshotSequence: backend.snapshotSequence + 1,
      thread: {
        ...backend.thread,
        composerSubmissions: [...submissions.values()].filter(
          (item) =>
            ['preparing', 'queued', 'starting'].includes(item.status) ||
            item.recovery === 'pending',
        ),
      },
    };
    useAppStore.getState().applyChatUpdated({
      eventId: crypto.randomUUID(),
      type: 'chat.updated',
      createdAt: new Date().toISOString(),
      workspaceId: backend.thread.workspaceId,
      threadId,
      sequence: backend.snapshotSequence,
      thread: backend.thread,
      messages: backend.messages,
      summaryChange: 'immediate',
    });
  };
  const register = (input: ChatSendInput) => {
    if (commands.has(input.commandId)) return;
    commands.set(input.commandId, structuredClone(input));
    submissions.set(input.commandId, {
      ...input,
      status: mode === 'queue' ? 'queued' : 'preparing',
      wasQueued: mode === 'queue',
      dispatched: false,
    });
    backend.thread = {
      ...backend.thread,
      draft: '',
      draftDocument: undefined,
      draftRevision: backend.thread.draftRevision + 1,
    };
    publish();
  };
  Object.assign(window.hearth.chat, {
    getThread: async () => structuredClone(backend),
    send: async (input: ChatSendInput) => {
      register(input);
      return {
        commandId: input.commandId,
        sequence: backend.snapshotSequence,
        disposition: 'preparing',
      };
    },
    getSubmission: async (input: ChatSubmissionKey) => ({
      submission: submissions.get(input.commandId) ?? null,
      snapshot: structuredClone(backend),
    }),
    updateDraft: async (input: ChatDraftUpdateInput) => {
      backend.thread = {
        ...backend.thread,
        draft: input.draft,
        draftDocument: input.document,
        draftRevision: backend.thread.draftRevision + 1,
      };
      publish();
      return structuredClone(backend);
    },
    restoreSubmission: async (input: ChatSubmissionRestoreInput) => {
      const item = submissions.get(input.commandId)!;
      if (!input.retain) {
        const draft = commands.get(input.commandId)!.composerDraft!;
        backend.thread = {
          ...backend.thread,
          draft: draft.text,
          draftDocument: draft.document,
          draftRevision: backend.thread.draftRevision + 1,
          failedComposerMessageIds: [
            ...(backend.thread.failedComposerMessageIds ?? []),
            item.messageId,
          ],
        };
      }
      submissions.set(input.commandId, {
        ...item,
        recovery: input.retain ? 'retained' : 'restored',
      });
      publish();
      return structuredClone(backend);
    },
    cancelSubmission: async (input: ChatSendInput) => {
      register(input);
      const item = submissions.get(input.commandId)!;
      submissions.set(input.commandId, { ...item, status: 'cancelled', recovery: 'pending' });
      publish();
      return structuredClone(backend);
    },
    interrupt: async () => {
      for (const [id, item] of submissions)
        if (item.status === 'preparing')
          submissions.set(id, { ...item, status: 'cancelled', recovery: 'pending' });
      backend.thread = { ...backend.thread, status: 'interrupted' };
      publish();
      return structuredClone(backend);
    },
  });
  useAppStore.setState({
    ...original,
    chatThreads: {
      [threadId]: {
        snapshot: backend,
        draft: '',
        draftDirty: false,
        draftSaving: false,
        loading: false,
        status: 'idle',
        observedSequence: backend.snapshotSequence,
      },
    },
  });
  Object.assign(window, {
    composerSubmissionFixture: {
      mode: (value: typeof mode) => {
        mode = value;
      },
      settle: (status: 'started' | 'failed') => {
        const item = [...submissions.values()].findLast((value) =>
          ['preparing', 'queued', 'starting'].includes(value.status),
        );
        if (!item) throw new Error('No unsettled submission');
        submissions.set(item.commandId, {
          ...item,
          status,
          ...(status === 'failed'
            ? { recovery: 'pending' as const, error: 'Startup rejected' }
            : {}),
        });
        backend.thread = { ...backend.thread, status: status === 'failed' ? 'failed' : 'running' };
        backend.messages.push(
          ChatMessageSchema.parse({
            ...item,
            id: item.messageId,
            role: 'user',
            status: status === 'failed' ? 'failed' : 'done',
            turnId: status === 'started' ? 'fixture-turn' : undefined,
            updatedAt: new Date().toISOString(),
          }),
        );
        publish();
      },
      state: () => {
        const state = useAppStore.getState().chatThreads[threadId]!;
        return {
          draft: state.draft,
          busy: isChatComposerSubmitting(state),
          messages: state.snapshot?.messages.map((m) => m.content),
          optimistic: state.optimisticMessage?.content,
          commands: commands.size,
        };
      },
    },
  });
  document.querySelector('#report')!.textContent = 'Composer submission fixture ready';
}
void mount();
