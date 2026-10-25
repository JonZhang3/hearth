import '../src/renderer/index.css';
import { ChatMessageSchema, ThreadIdSchema, type ChatResource } from '@hearth/contracts';
import {
  mountResponseFixture,
  notifyResponseFixturePluginsChanged,
  notifyResponseFixtureSkillsChanged,
} from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';
import { bundledPluginFiles } from '../../../packages/plugins/code-simplifier/bundled-plugins.generated';

const commands: ChatResource[] = Array.from({ length: 55 }, (_, index) => ({
  kind: 'command',
  name: index === 54 ? 'code-simplifier' : `catalog-command-${index}`,
  description: 'Provider command',
  argumentHint: index === 0 ? '<target> [focus]' : undefined,
}));
const skills: ChatResource[] = Array.from({ length: 3 }, (_, index) => ({
  kind: 'skill',
  name: `catalog-skill-${index}`,
  description: 'Shared skill',
  scope: 'personal',
  execution: 'file',
  invocation: `catalog-skill-${index}`,
}));
skills.push({
  kind: 'skill',
  name: 'catalog-native-skill',
  description: 'OpenCode native skill without installation scope',
  execution: 'native',
  invocation: 'catalog-native-skill',
});
const plugins: ChatResource[] = [
  {
    kind: 'skill',
    name: 'code-simplifier',
    displayName: 'Code Simplifier',
    icon: `data:image/png;base64,${bundledPluginFiles['code-simplifier/icon.png']}`,
    quickAction: 'simplify',
    description: 'Simplify changed code.',
    pluginOwner: {
      pluginId: 'hearth.code-simplifier',
      componentId: 'hearth.code-simplifier/skills/code-simplifier',
    },
    scope: 'builtin',
    execution: 'file',
    invocation: 'hearth-code-simplifier:code-simplifier',
  },
  {
    kind: 'skill',
    name: 'review-code',
    displayName: 'Code Review',
    description: 'Review changed code.',
    pluginOwner: { pluginId: 'example.review', componentId: 'example.review/skills/review-code' },
    scope: 'builtin',
    execution: 'file',
    invocation: 'hearth-review:review-code',
  },
];

/** Exercises real Composer filtering with a catalog larger than the former shared result cap. */
async function mount() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.height = '0';
  host.style.flex = '1';
  let catalogReads = 0;
  window.hearth.plugins.list = async () => {
    catalogReads++;
    return plugins.flatMap((resource) =>
      resource.kind === 'skill' && resource.pluginOwner
        ? [
            {
              id: resource.pluginOwner.pluginId,
              name: resource.invocation.slice('hearth-'.length).split(':')[0]!,
              displayName: resource.displayName,
              icon: resource.icon,
              description: resource.description,
              version: '1.0.0',
              origin: 'bundled' as const,
              enabled: false,
              components: [
                {
                  id: resource.pluginOwner.componentId,
                  kind: 'skill' as const,
                  invocation: resource.invocation.split(':').at(-1)!,
                },
              ],
            },
          ]
        : [],
    );
  };
  let resourceMode: 'ready' | 'partial' | 'rejected' | 'loading' = 'ready';
  let resourceReads = 0;
  let nativeInit = false;
  let sessionReady = true;
  let finishLoading: (() => void) | undefined;
  window.hearth.chat.action = async () => {
    resourceReads++;
    if (resourceMode === 'rejected') throw new Error('Resource transport unavailable');
    if (resourceMode === 'loading')
      await new Promise<void>((resolve) => {
        finishLoading = resolve;
      });
    return resourceMode === 'partial'
      ? { action: 'resources', resources: plugins, providerResourcesUnavailable: true }
      : {
          action: 'resources',
          resources: [
            ...skills,
            ...(sessionReady ? commands : []),
            ...plugins,
            ...(nativeInit ? [{ kind: 'command', name: 'init', description: 'Native init' }] : []),
          ],
        };
  };
  const threadId = ThreadIdSchema.parse('fixture-chat');
  const sentDrafts: string[] = [];
  useAppStore.setState({
    sendChatMessage: async (id) => {
      sentDrafts.push(useAppStore.getState().chatThreads[id]!.draft);
    },
  });
  const current = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.setState({
    chatThreads: {
      ...useAppStore.getState().chatThreads,
      [threadId]: {
        ...current,
        snapshot: {
          ...current.snapshot!,
          messages: current.snapshot!.messages.map((message) =>
            message.role === 'user'
              ? ChatMessageSchema.parse({
                  ...message,
                  content: '/hearth-code-simplifier:code-simplifier',
                  document: {
                    version: 1,
                    contexts: [],
                    images: [],
                    inlineSkills: [
                      {
                        invocation: 'hearth-code-simplifier:code-simplifier',
                        start: 0,
                        end: '/hearth-code-simplifier:code-simplifier'.length,
                      },
                    ],
                  },
                })
              : message,
          ),
        },
      },
    },
  });
  useAppStore.getState().setChatDraft(threadId, '');
  Object.assign(window, {
    composerResourcesFixture: {
      draft: () => useAppStore.getState().chatThreads[ThreadIdSchema.parse('fixture-chat')]?.draft,
      draftDocument: () => useAppStore.getState().chatThreads[threadId]?.draftDocument,
      catalogReads: () => catalogReads,
      resourceReads: () => resourceReads,
      sentDrafts: () => [...sentDrafts],
      invalidateResources: notifyResponseFixturePluginsChanged,
      invalidateSkills: notifyResponseFixtureSkillsChanged,
      setSessionReady(ready: boolean) {
        sessionReady = ready;
      },
      setNativeInit(value: boolean) {
        nativeInit = value;
      },
      setResourceMode(mode: typeof resourceMode, invalidate = true) {
        resourceMode = mode;
        if (invalidate) {
          // Model changes invalidate the session catalog without remounting the editor.
          useAppStore.setState((store) => {
            const chat = store.chatThreads[threadId]!;
            return {
              chatThreads: {
                ...store.chatThreads,
                [threadId]: {
                  ...chat,
                  snapshot: {
                    ...chat.snapshot!,
                    thread: {
                      ...chat.snapshot!.thread,
                      modelId: `${chat.snapshot!.thread.modelId}-changed`,
                    },
                  },
                },
              },
            };
          });
        }
      },
      finishLoading() {
        resourceMode = 'ready';
        finishLoading?.();
      },
      restoreDraft(invocation: string) {
        useAppStore.getState().setChatDraft(threadId, `/${invocation}`, {
          version: 1,
          contexts: [],
          images: [],
          inlineSkills: [{ invocation, start: 0, end: invocation.length + 1 }],
        });
      },
      assertComplete() {
        const rows = Array.from(document.querySelectorAll<HTMLElement>('[cmdk-item]'));
        const ids = rows.map((row) => row.dataset.value);
        for (const command of commands)
          if (!ids.includes(`command:${command.name}`))
            throw new Error(`Missing Provider command: ${command.name}`);
        const firstCommand = Math.min(
          ...commands.map((command) => ids.indexOf(`command:${command.name}`)),
        );
        for (const command of commands) {
          const row = rows[ids.indexOf(`command:${command.name}`)];
          if (
            row?.closest('[cmdk-group]')?.querySelector('[cmdk-group-heading]')?.textContent !==
            '命令'
          )
            throw new Error(`Missing command group heading: ${command.name}`);
        }
        const lastCommand = Math.max(
          ...commands.map((command) => ids.indexOf(`command:${command.name}`)),
        );
        for (const skill of skills)
          if (ids.indexOf(`skill:${skill.name}`) <= lastCommand)
            throw new Error(`Skill is missing or precedes Provider commands: ${skill.name}`);
        for (const plugin of plugins) {
          if (plugin.kind !== 'skill') continue;
          const index = ids.indexOf(`skill:${plugin.pluginOwner!.componentId}`);
          if (index < 0 || index >= firstCommand)
            throw new Error(`Plugin is missing or outside its group: ${plugin.name}`);
          if (
            rows[index]?.closest('[cmdk-group]')?.querySelector('[cmdk-group-heading]')
              ?.textContent !== '插件'
          )
            throw new Error(`Missing plugin group heading: ${plugin.name}`);
        }
      },
    },
  });
  document.querySelector('#report')!.textContent = 'Composer resources fixture ready';
}
void mount();
