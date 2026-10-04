import '../src/renderer/index.css';
import { flushSync } from 'react-dom';
import {
  ThreadIdSchema,
  type ChatSendInput,
  type ChatThreadConfigurationInput,
} from '@hearth/contracts';
import { mountResponseFixture, setResponseFixtureScenario } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';

/** Exercises actual Composer transitions with a delayed, deterministic transport boundary. */
async function mount() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.height = '0';
  host.style.flex = '1';
  setResponseFixtureScenario('plan');
  const threadId = ThreadIdSchema.parse('fixture-chat');
  let backend = structuredClone(useAppStore.getState().chatThreads[threadId]!.snapshot!);
  backend.activePlan = backend.messages.find((message) => message.proposedPlan);
  const calls: ChatSendInput[] = [];
  let rejectSend: ((error: Error) => void) | undefined;
  let resolveSend: (() => void) | undefined;
  Object.assign(window.hearth.chat, {
    getThread: async () => structuredClone(backend),
    updateConfiguration: async (input: ChatThreadConfigurationInput) => {
      backend = {
        ...backend,
        snapshotSequence: backend.snapshotSequence + 1,
        thread: { ...backend.thread, ...input },
      };
      return structuredClone(backend);
    },
    send: async (input: ChatSendInput) => {
      calls.push(input);
      await new Promise<void>((resolve, reject) => {
        resolveSend = resolve;
        rejectSend = reject;
      });
      return {
        commandId: input.commandId,
        sequence: backend.snapshotSequence + 1,
        disposition: 'started',
      };
    },
  });
  flushSync(() =>
    useAppStore.setState((state) => ({
      chatThreads: {
        ...state.chatThreads,
        [threadId]: { ...state.chatThreads[threadId]!, snapshot: backend },
      },
    })),
  );
  Object.assign(window, {
    planSubmissionFixture: {
      state: () => ({
        draft: useAppStore.getState().chatThreads[threadId]?.draft,
        submission: useAppStore.getState().chatThreads[threadId]?.planSubmission,
        error: useAppStore.getState().chatThreads[threadId]?.planSubmissionError,
        calls,
      }),
      fail: () => rejectSend?.(new Error('Submission failed')),
      start: () => {
        const input = calls.at(-1)!;
        backend = {
          ...backend,
          snapshotSequence: backend.snapshotSequence + 1,
          thread: {
            ...backend.thread,
            status: 'running',
            implementedPlans: [
              {
                messageId: backend.activePlan!.id,
                targetThreadId: threadId,
                targetMessageId: input.messageId,
              },
            ],
          },
        };
        useAppStore.getState().applyChatUpdated({
          eventId: crypto.randomUUID(),
          type: 'chat.updated',
          workspaceId: backend.thread.workspaceId,
          threadId,
          sequence: backend.snapshotSequence,
          createdAt: new Date().toISOString(),
          thread: backend.thread,
          summaryChange: 'immediate',
        });
        resolveSend?.();
      },
    },
  });
  document.querySelector('#report')!.textContent = 'Ready';
}
void mount().catch((error) => {
  document.querySelector('#report')!.textContent = String(error);
  console.error(error);
});
