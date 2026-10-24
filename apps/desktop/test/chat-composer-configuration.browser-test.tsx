import '../src/renderer/index.css';
import { desktopI18n } from '../src/renderer/i18n';
import { newChatSelection } from '../src/renderer/features/chat/chat-selection-preferences';
import {
  ChatTurnConfigurationSchema,
  ThreadIdSchema,
  TurnIdSchema,
  type ChatThreadConfigurationInput,
} from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';

/** Exercises running Composer controls with real components and a deterministic IPC boundary. */
async function mount() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.height = '0';
  host.style.flex = '1';
  const threadId = ThreadIdSchema.parse('fixture-chat');
  let backend = structuredClone(useAppStore.getState().chatThreads[threadId]!.snapshot!);
  backend.thread = {
    ...backend.thread,
    status: 'running',
    activeTurnId: TurnIdSchema.parse('fixture-turn'),
    turnConfiguration: ChatTurnConfigurationSchema.parse(backend.thread),
  };
  const providerEntries = structuredClone(useAppStore.getState().providerEntries);
  const provider = providerEntries[0]!.snapshot!;
  provider.supportsPlan = true;
  provider.supportsAutoAcceptPermissions = true;
  provider.runtimeModes = ['codex-default', 'codex-full-access'];
  provider.defaultRuntimeMode = 'codex-default';
  provider.models = ['model', 'next-model'].map((id) => ({
    ...provider.models[0]!,
    id,
    name: id === 'model' ? 'Current Model' : 'Next Model',
    reasoning: true,
    reasoningEfforts: ['low', 'high'],
    serviceTiers: ['fast'],
    supportsAutoReasoning: true,
    variantOptions: ['standard', 'extended'],
  }));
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
  });
  useAppStore.setState((state) => ({
    providerEntries,
    chatThreads: {
      ...state.chatThreads,
      [threadId]: {
        ...state.chatThreads[threadId]!,
        snapshot: backend,
        status: 'running',
      },
    },
  }));
  Object.assign(window, {
    chatConfigurationFixture: {
      state: () => structuredClone(useAppStore.getState().chatThreads[threadId]?.snapshot?.thread),
    },
  });
  await waitFor(() =>
    Boolean(
      document.querySelector(`button[aria-label="${desktopI18n.t('chat.autoAcceptPermissions')}"]`),
    ),
  );
  const toggle = document.querySelector<HTMLButtonElement>(
    `button[aria-label="${desktopI18n.t('chat.autoAcceptPermissions')}"]`,
  )!;
  toggle.click();
  await waitFor(() => backend.thread.autoAcceptPermissions === true);
  const defaults = newChatSelection(useAppStore.getState().providerEntries);
  if (
    !('autoAcceptPermissions' in defaults) ||
    defaults.autoAcceptPermissions !== true ||
    defaults.interactionMode !== 'default'
  )
    throw new Error('Composer permission click did not become the new Chat default');
  // Restoring or viewing another snapshot must not write application preferences.
  const before = JSON.stringify(defaults);
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [threadId]: {
        ...state.chatThreads[threadId]!,
        snapshot: { ...backend, thread: { ...backend.thread, autoAcceptPermissions: false } },
      },
    },
  }));
  await new Promise((resolve) => requestAnimationFrame(resolve));
  if (JSON.stringify(newChatSelection(useAppStore.getState().providerEntries)) !== before)
    throw new Error('Snapshot restoration overwrote explicit preferences');
  document.querySelector('#report')!.textContent = 'Passed';
  console.log(
    'CHAT_COMPOSER_CONFIGURATION:PASS explicit permission selection and snapshot isolation',
  );
}
async function waitFor(predicate: () => boolean) {
  const deadline = performance.now() + 5000;
  while (!predicate()) {
    if (performance.now() > deadline) throw new Error('Composer fixture timed out');
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
}
void mount().catch((error) => {
  document.querySelector('#report')!.textContent = String(error);
  console.error(error);
  console.log(`CHAT_COMPOSER_CONFIGURATION:FAIL ${String(error)}`);
});
