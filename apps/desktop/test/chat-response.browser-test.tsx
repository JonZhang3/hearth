import { createRoot, type Root } from 'react-dom/client';
import { Profiler, type ProfilerOnRenderCallback } from 'react';
import { flushSync } from 'react-dom';
import {
  ChatActivitySchema,
  ChatMessageSchema,
  ChatTabSchema,
  ChatThreadSchema,
  ProviderSettingsEntrySchema,
  ThreadIdSchema,
  WorkspaceIdSchema,
  type ChatActivity,
  type ChatThreadSnapshot,
} from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ChatView } from '../src/renderer/features/chat/chat-view';
import { initializeI18n } from '../src/renderer/i18n';
import { useAppStore } from '../src/renderer/store/app-store';

const threadId = ThreadIdSchema.parse('fixture-chat');
const workspaceId = WorkspaceIdSchema.parse('fixture-workspace');
const createdAt = '2026-09-12T10:00:00.000Z';
let root: Root | undefined;
let host: HTMLElement | undefined;
let sequence = 0;
const decisions: string[] = [];
let lastAnswer:
  | {
      answers: Record<string, string[]>;
      answerDetails?: Record<string, { selected: string[]; custom?: string }>;
    }
  | undefined;

/** Builds representative responses without starting Providers or changing files. */
function snapshot(scenario: string): ChatThreadSnapshot {
  if (scenario === 'answered') {
    const value = snapshot('question');
    value.thread = { ...value.thread, status: 'idle', activeTurnId: null };
    value.activities = value.activities.map((activity) => ({
      ...activity,
      status: 'done',
      payload: {
        answers: lastAnswer?.answers ?? {
          q1: ['all'],
          q2: ['Custom response'],
          q3: ['tests'],
        },
      },
      answerDetails: lastAnswer?.answerDetails ?? {
        q1: { selected: ['all'] },
        q2: { selected: [], custom: 'Custom response' },
        q3: { selected: ['tests'] },
      },
    }));
    value.pendingInteractions = [];
    return value;
  }
  const running = scenario === 'approval' || scenario === 'question';
  const snapshotSequence = sequence++;
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId,
    title: 'Response fixture',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'plan',
    messageCount: 2,
    configurationLocked: true,
    status: running ? 'running' : 'idle',
    activeTurnId: running ? 'turn' : null,
    draft: '保留的草稿',
    usage: {
      usedTokens: 24919,
      maxTokens: 258400,
      totalProcessedTokens: 73000,
      compactsAutomatically: true,
    },
    createdAt,
    updatedAt: createdAt,
  });
  const messages = [
    ChatMessageSchema.parse({
      id: 'user',
      threadId,
      turnId: 'turn',
      role: 'user',
      content: '你好，你能帮我做什么？',
      ordinal: 0,
      status: 'done',
      createdAt,
      updatedAt: createdAt,
    }),
    ChatMessageSchema.parse({
      id: 'answer',
      threadId,
      turnId: 'turn',
      role: 'assistant',
      interactionMode: 'plan',
      content:
        scenario === 'plan'
          ? '# 修复计划\n\n1. 检查事件映射\n2. 验证交互状态'
          : '你好！我可以协助阅读、分析和修改代码。',
      proposedPlan: scenario === 'plan',
      ordinal: 5,
      status: 'done',
      createdAt,
      updatedAt: createdAt,
    }),
  ];
  const activities: ChatActivity[] = [];
  const activity = (value: Record<string, unknown>) =>
    ChatActivitySchema.parse({
      id: scenario,
      threadId,
      turnId: 'turn',
      ordinal: 2,
      title: 'Activity',
      status: 'done',
      payload: {},
      createdAt,
      updatedAt: createdAt,
      ...value,
    });
  if (scenario === 'warning')
    activities.push(
      activity({
        kind: 'warning',
        eventType: 'runtime.warning',
        detail: '该配置项已弃用，请检查设置。',
      }),
    );
  if (scenario === 'approval')
    activities.push(
      activity({
        id: 'command',
        itemId: 'command',
        toolCallId: 'command',
        ordinal: 1,
        kind: 'tool',
        status: 'running',
        eventType: 'item.started',
        payload: {
          toolName: 'commandExecution',
          toolCallId: 'command',
          itemType: 'command',
          action: 'run',
          target: 'rg --files apps/desktop',
          status: 'inProgress',
        },
      }),
    );
  if (running)
    activities.push(
      activity({
        itemId: scenario === 'approval' ? 'command' : undefined,
        requestId: scenario,
        kind: scenario === 'approval' ? 'approval' : 'user-input',
        eventType: scenario === 'approval' ? 'approval.requested' : 'userInput.requested',
        status: 'pending',
        interaction:
          scenario === 'approval'
            ? {
                description: 'rg --files apps/desktop',
                options: [
                  { id: 'accept', label: 'accept' },
                  { id: 'decline', label: 'decline' },
                ],
              }
            : {
                questions: [
                  {
                    id: 'q1',
                    title: '选择实施范围',
                    required: false,
                    allowCustom: true,
                    options: [
                      {
                        value: 'all',
                        label: '全部 Provider',
                        description: '统一响应展示和状态映射',
                      },
                      { value: 'one', label: '仅当前 Provider' },
                    ],
                  },
                  {
                    id: 'q2',
                    title: '补充验收要求',
                    required: false,
                    allowCustom: true,
                  },
                  {
                    id: 'q3',
                    title: '选择附加验证',
                    description: '可多选，也可以跳过。',
                    multiple: true,
                    required: false,
                    allowCustom: false,
                    options: [
                      { value: 'tests', label: '自动化测试' },
                      { value: 'electron', label: 'Electron 交互检查' },
                    ],
                  },
                ],
              },
      }),
    );
  if (scenario === 'tools')
    activities.push(
      activity({
        kind: 'tool',
        ordinal: 6,
        eventType: 'item.completed',
        status: 'failed',
        detail: 'FAIL: expected successful response\n1 test failed',
        payload: {
          toolName: 'commandExecution',
          toolCallId: 'tool',
          itemType: 'command',
          action: 'run',
          target: 'bun test',
          exitCode: 1,
          status: 'failed',
        },
      }),
    );
  return {
    snapshotSequence,
    thread,
    messages,
    activities,
    pendingInteractions: activities.filter((activity) => activity.status === 'pending'),
  };
}

/** Replaces fixture data while exercising real rendering and interaction components. */
export function setResponseFixtureScenario(scenario: string): void {
  const value = snapshot(scenario);
  const current = useAppStore.getState().chatThreads[threadId];
  flushSync(() =>
    useAppStore.setState({
      chatThreads: {
        [threadId]: {
          snapshot: value,
          draft: current?.draft ?? value.thread.draft,
          draftDocument: current?.draftDocument,
          draftDirty: false,
          draftSaving: false,
          loading: false,
          status: value.thread.status,
          observedSequence: value.snapshotSequence,
        },
      },
    }),
  );
}

const pluginListeners = new Set<() => void>();
const skillListeners = new Set<() => void>();

/** Delivers the same invalidation event as an in-app plugin configuration change. */
export function notifyResponseFixturePluginsChanged(): void {
  for (const listener of pluginListeners) listener();
}

/** Delivers Runtime resource invalidation without changing Provider or Model configuration. */
export function notifyResponseFixtureSkillsChanged(): void {
  for (const listener of skillListeners) listener();
}

/** Mounts a real Chat View with isolated state and recorded responses. */
export async function mountResponseFixture(
  onRender: ProfilerOnRenderCallback = () => {},
): Promise<void> {
  await initializeI18n(['zh-CN']);
  pluginListeners.clear();
  skillListeners.clear();
  Object.assign(window, {
    hearth: {
      clipboard: { writeText: async () => null },
      openExternal: async () => null,
      files: { resolveReferences: async () => [], onChanged: () => () => {} },
      git: { turnChanges: async () => [] },
      providers: {
        onSkillsChanged: (listener: () => void) => {
          skillListeners.add(listener);
          return () => skillListeners.delete(listener);
        },
      },
      plugins: {
        list: async () => [],
        onChanged: (listener: () => void) => {
          pluginListeners.add(listener);
          return () => pluginListeners.delete(listener);
        },
      },
      chat: {
        action: async () => ({ action: 'resources', resources: [] }),
        onUpdated: () => () => {},
        inspectSessionAccess: async () => ({ status: 'available', checkedAt: createdAt }),
      },
    },
  });
  const provider = ProviderSettingsEntrySchema.parse({
    config: {
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
      environmentBindings: [],
    },
    snapshot: {
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      status: 'ready',
      installed: true,
      auth: { status: 'authenticated' },
      version: '1',
      models: [
        {
          id: 'model',
          name: 'Model',
          reasoning: false,
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities: { provider: 'codex', resume: true, features: [] },
      checkedAt: createdAt,
    },
    terminalLaunchable: true,
    isDefault: true,
    maintenance: { methods: [], latestVersion: null, updateAvailable: false, checking: false },
  });
  useAppStore.setState({
    providerEntries: [provider],
    loadProviders: async () => {},
    loadChatThread: async () => {},
    setChatDraft: (id, draft, draftDocument) =>
      useAppStore.setState((state) => ({
        chatThreads: {
          ...state.chatThreads,
          [id]: { ...state.chatThreads[id]!, draft, draftDocument },
        },
      })),
    respondChatApproval: async (_id, request, decision) => {
      decisions.push(decision);
      const current = useAppStore.getState().chatThreads[threadId]!;
      const pendingInteractions = current.snapshot!.pendingInteractions!.filter(
        (activity) => activity.requestId !== request,
      );
      if (pendingInteractions.length)
        useAppStore.setState({
          chatThreads: {
            [threadId]: { ...current, snapshot: { ...current.snapshot!, pendingInteractions } },
          },
        });
      else setResponseFixtureScenario('normal');
    },
    respondChatUserInput: async (input) => {
      lastAnswer = input;
      decisions.push(JSON.stringify(input.answers));
      setResponseFixtureScenario('answered');
    },
    interruptChatThread: async () => setResponseFixtureScenario('normal'),
  });
  setResponseFixtureScenario('normal');
  host = document.createElement('div');
  host.style.cssText = 'display:flex;height:100%;min-height:0';
  document.body.appendChild(host);
  root = createRoot(host);
  const tab = ChatTabSchema.parse({
    id: 'fixture-tab',
    kind: 'chat',
    status: 'ready',
    threadId,
    workspaceId,
    title: 'Chat',
    createdAt,
  });
  flushSync(() =>
    root!.render(
      <Profiler id="chat" onRender={onRender}>
        <TooltipProvider>
          <ChatView tab={tab} />
        </TooltipProvider>
      </Profiler>,
    ),
  );
}

/** Returns submitted responses and the untouched ordinary draft for browser assertions. */
export function responseFixtureState() {
  const thread = useAppStore.getState().chatThreads[threadId];
  return { decisions, draft: thread?.draft, draftDocument: thread?.draftDocument };
}

/** Releases the isolated fixture without affecting any live conversation. */
export function disposeResponseFixture(): void {
  root?.unmount();
  host?.remove();
  root = undefined;
  host = undefined;
}

/** Exercises queue replacement and failed submissions without sending native requests. */
export function configureResponseFixtureInteraction({
  queued = false,
  busy = false,
  error,
}: {
  queued?: boolean;
  busy?: boolean;
  error?: string;
}): void {
  const current = useAppStore.getState().chatThreads[threadId]!;
  const snapshot = current.snapshot!;
  const first = snapshot.pendingInteractions?.[0];
  const pendingInteractions =
    queued && first
      ? [
          first,
          {
            ...first,
            id: 'next-request',
            requestId: 'next-request',
            interaction: { ...first.interaction, description: 'git status --short' },
          },
        ]
      : snapshot.pendingInteractions;
  flushSync(() =>
    useAppStore.setState({
      chatThreads: {
        [threadId]: {
          ...current,
          error,
          mutation: busy ? 'approval' : undefined,
          snapshot: { ...snapshot, pendingInteractions },
        },
      },
    }),
  );
}
