import '../src/renderer/index.css';
import {
  ChatActivitySchema,
  ChatQueuedMessageSchema,
  ThreadIdSchema,
  TurnIdSchema,
  type ChatSendInput,
  type ChatQueueActionInput,
  type ChatThreadSnapshot,
} from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';

const threadId = ThreadIdSchema.parse('fixture-chat');
const original = {
  sendChatMessage: useAppStore.getState().sendChatMessage,
  interruptChatThread: useAppStore.getState().interruptChatThread,
  setChatDraft: useAppStore.getState().setChatDraft,
};

/** Exercises the real Composer and Store with an isolated, deterministic IPC boundary. */
async function mount() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.height = '0';
  host.style.flex = '1';
  let backend = structuredClone(
    useAppStore.getState().chatThreads[threadId]!.snapshot!,
  ) as ChatThreadSnapshot;
  backend.thread = {
    ...backend.thread,
    status: 'running',
    activeTurnId: TurnIdSchema.parse('fixture-turn'),
    draft: '',
    messageQueue: { items: [], paused: false },
  };
  useAppStore.setState((state) => ({
    ...original,
    chatThreads: {
      ...state.chatThreads,
      [threadId]: {
        ...state.chatThreads[threadId]!,
        snapshot: backend,
        status: 'running',
        draft: '',
      },
    },
  }));
  const publish = () => {
    backend = { ...backend, snapshotSequence: backend.snapshotSequence + 1 };
    useAppStore.getState().applyChatUpdated({
      eventId: crypto.randomUUID(),
      type: 'chat.updated',
      createdAt: new Date().toISOString(),
      workspaceId: backend.thread.workspaceId,
      threadId,
      sequence: backend.snapshotSequence,
      thread: backend.thread,
      activities: backend.activities,
      summaryChange: 'none',
    });
  };
  Object.assign(window.hearth.chat, {
    getThread: async () => structuredClone(backend),
    updateDraft: async ({
      draft,
      document,
    }: {
      draft: string;
      document?: ChatSendInput['document'];
    }) => {
      backend.thread = {
        ...backend.thread,
        draft,
        draftDocument: document,
        draftRevision: backend.thread.draftRevision + 1,
      };
      publish();
      return structuredClone(backend);
    },
    send: async (input: ChatSendInput) => {
      // Runtime publishes durable registration before deciding whether to enqueue.
      backend.thread = {
        ...backend.thread,
        composerSubmissions: [
          { ...input, status: 'preparing', wasQueued: false, dispatched: false },
        ],
      };
      publish();
      await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
      backend.thread = {
        ...backend.thread,
        draft: '',
        draftDocument: undefined,
        draftRevision: backend.thread.draftRevision + 1,
        composerSubmissions: [{ ...input, status: 'queued', wasQueued: true, dispatched: false }],
        messageQueue: {
          ...backend.thread.messageQueue!,
          items: [...backend.thread.messageQueue!.items, ChatQueuedMessageSchema.parse(input)],
        },
      };
      publish();
      return {
        commandId: input.commandId,
        sequence: backend.snapshotSequence,
        disposition: 'queued',
      };
    },
    interrupt: async () => {
      backend.activities = backend.activities.map((activity) =>
        activity.kind === 'compaction' ? { ...activity, status: 'resolved' } : activity,
      );
      backend.thread = {
        ...backend.thread,
        status: 'interrupted',
        activeTurnId: null,
        messageQueue: { ...backend.thread.messageQueue!, paused: true, reason: 'stopped' },
      };
      publish();
      return structuredClone(backend);
    },
    queueAction: async (input: ChatQueueActionInput) => {
      const queue = backend.thread.messageQueue!;
      const item = queue.items.find((message) => message.messageId === input.messageId);
      if (input.action === 'edit' && item)
        backend.thread = {
          ...backend.thread,
          draft: item.content,
          draftDocument: item.document,
          draftRevision: backend.thread.draftRevision + 1,
        };
      backend.thread.messageQueue =
        input.action === 'resume'
          ? { ...queue, paused: false, reason: undefined }
          : {
              ...queue,
              items: queue.items.filter((message) => message.messageId !== input.messageId),
            };
      publish();
      return structuredClone(backend);
    },
  });
  Object.assign(window, {
    chatQueueFixture: {
      state: () => {
        const state = useAppStore.getState().chatThreads[threadId]!;
        return {
          draft: state.draft,
          queue: state.snapshot?.thread.messageQueue,
          optimisticMessage: state.optimisticMessage,
          scroll: useAppStore.getState().chatScrollByThread[threadId],
        };
      },
      setDraft: (draft: string) => useAppStore.getState().setChatDraft(threadId, draft),
      stop: () => useAppStore.getState().interruptChatThread(threadId),
      compaction: (trigger: 'manual' | 'auto') => {
        backend.thread = {
          ...backend.thread,
          status: 'running',
          activeTurnId: trigger === 'manual' ? null : TurnIdSchema.parse('fixture-turn'),
        };
        backend.activities = [
          ChatActivitySchema.parse({
            id: 'fixture-compaction',
            threadId,
            ordinal: 1,
            kind: 'compaction',
            status: 'running',
            eventType: 'context.compaction.started',
            title: 'Compacting context',
            payload: { trigger },
            ...(trigger === 'auto' ? { turnId: 'fixture-turn' } : {}),
            createdAt: new Date().toISOString(),
            updatedAt: new Date().toISOString(),
          }),
        ];
        publish();
      },
      fillQueue: () => {
        backend.thread.messageQueue = {
          items: Array.from({ length: 6 }, (_, i) =>
            ChatQueuedMessageSchema.parse({
              commandId: `bulk-${i}`,
              messageId: `bulk-${i}`,
              content: `Message ${i + 1}\nA second line of content\nA third line hidden by the preview`,
              createdAt: new Date().toISOString(),
            }),
          ),
          paused: true,
          reason: 'restarted',
        };
        publish();
      },
    },
  });
  document.querySelector('#report')!.textContent = 'Ready';
}
void mount().catch((error) => {
  document.querySelector('#report')!.textContent = String(error);
  console.error(error);
});
