import { describe, expect, test } from 'bun:test';
import {
  CHAT_ACTIVITY_DETAIL_MAX_LENGTH,
  ChatActivitySchema,
  ChatAgentDescriptorSchema,
  ChatMessageSchema,
  ChatMessageIdSchema,
  ChatThreadSchema,
  ProjectIdSchema,
  ProviderAccountIdSchema,
  ProviderInstanceIdSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
  WorkspaceSessionSchema,
  type ChatAgentDescriptor,
  type ChatMessage,
  type ChatThread,
  type ProviderRuntimeEvent,
  type ProviderSession,
  type ThreadId,
  type TurnId,
} from '@hearth/contracts';
import { createWorkspaceSession, insertWorkspacePreviewTab } from '@hearth/core';

import {
  activeNativeCommand,
  ChatManager,
  formatAgentFiles,
  formatBoundedActivityDetail,
  normalizeProviderChangedFilePath,
} from './chat-manager';
import { RuntimeEventBus } from './event-bus';
import { OpenCodeAdapter } from './providers/opencode';
import { ClaudeAdapter } from './providers/claude';
import { PluginRegistry } from './plugin-registry';
import { SkillCatalog } from './skill-catalog';
import { ProviderRegistry } from './provider-registry';
import { createHash } from 'node:crypto';
import { mkdtempSync, mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

test('formats Runtime-owned file paths as Provider-readable attachment context', () => {
  expect(
    formatAgentFiles([
      {
        file: {
          id: '00000000-0000-4000-8000-000000000001',
          name: 'notes.txt',
          mimeType: 'text/plain',
          sizeBytes: 12,
        },
        path: '/managed/chat/files/notes.txt',
      },
    ]),
  ).toEqual([
    'Uploaded file: notes.txt\nPath: /managed/chat/files/notes.txt\nMIME: text/plain\nSize: 12 bytes',
  ]);
});

test('uses native command metadata only while it matches the submitted text', () => {
  expect(activeNativeCommand('/skill:audit', 'skill:audit')).toBe('skill:audit');
  expect(activeNativeCommand('/skill:audit carefully', 'skill:audit')).toBe('skill:audit');
  expect(activeNativeCommand('/review carefully', 'skill:audit')).toBeUndefined();
  expect(activeNativeCommand('prefix /skill:audit', 'skill:audit')).toBeUndefined();
});

for (const [label, content, marker, nativeAudit, expectedCommand, nativeSkillName = 'beui'] of [
  ['uppercase native Skill', '/Review inspect', 'Review', true, 'Review', 'Review'],
  [
    'underscore native Skill',
    '/code_review inspect',
    undefined,
    true,
    'code_review',
    'code_review',
  ],
  ['inline uppercase native Skill', 'Please use /Review now', 'Review', true, undefined, 'Review'],
  [
    'inline underscore native Skill',
    'Please use /code_review now',
    undefined,
    true,
    undefined,
    'code_review',
  ],
  [
    'namespaced native Skill',
    '/tools:Review.v2 inspect',
    undefined,
    true,
    'tools:Review.v2',
    'tools:Review.v2',
  ],
  ['mixed native spellings', '/Review /audit inspect', 'Review', true, undefined, 'Review'],
  [
    'plugin composition',
    '/beui /hearth-code-simplifier:code-simplifier focus on parser',
    'beui',
    true,
    undefined,
  ],
  ['inline native-only Skill', 'Please use /beui now', 'beui', true, undefined],
  ['inline multiple native Skills', 'Please use /beui /audit now', 'audit', true, undefined],
  [
    'plugin before native Skill',
    '/hearth-code-simplifier:code-simplifier /beui inspect',
    undefined,
    true,
    undefined,
  ],
  [
    'ordinary same-name plugin command',
    '/code-simplifier inspect',
    undefined,
    true,
    'code-simplifier',
  ],
  ['file Skill marker shadowed by command', '/review inspect', undefined, true, 'review'],
  ['typed second Skill', '/beui /audit inspect this', 'beui', true, undefined],
  ['menu-selected second Skill', '/beui /audit inspect this', 'audit', true, undefined],
  [
    'multiple Skills without command metadata',
    '/beui /audit inspect this',
    undefined,
    true,
    undefined,
  ],
  ['multiline Skills', '/beui\n/audit inspect this', 'audit', true, undefined],
  ['file-only first Skill', '/local /audit inspect this', 'audit', true, undefined],
  ['file-only second Skill', '/beui /audit inspect this', 'beui', false, undefined],
  ['repeated second Skill', '/beui /audit /audit inspect this', 'beui', true, undefined],
  ['unknown slash argument', '/beui /tmp inspect this', 'beui', true, 'beui'],
  ['single Skill', '/beui inspect this', 'beui', true, 'beui'],
  ['typed single Skill', '/beui inspect this', undefined, true, 'beui'],
  ['typed single command', '/review inspect this', undefined, true, 'review'],
  ['pasted multiline command', '  /review\n inspect this ', undefined, true, 'review'],
  ['Skill with a fenced example', '/beui explain:\n```text\n/audit\n```', 'beui', true, 'beui'],
  ['typed Skill with an inline example', '/beui explain ` /audit `', undefined, true, 'beui'],
  [
    'ordinary command with a Skill argument',
    '/review /audit inspect this',
    'review',
    true,
    'review',
  ],
] as const) {
  test(`OpenCode Skill dispatch: ${label}`, async () => {
    const createdAt = '2026-01-01T00:00:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: 'skill-plugin-thread',
      workspaceId: 'skill-plugin-workspace',
      title: 'Skill composition',
      providerInstanceId: 'opencode',
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const plugins = new PluginRegistry(
      () => [],
      () => undefined,
    );
    const adapter = new OpenCodeAdapter({
      instanceId: 'opencode',
      kind: 'opencode',
      binaryPath: 'opencode',
    } as any) as any;
    adapter.chatPlugins = {};
    adapter.serverOwner.withServer = async (
      _signal: AbortSignal,
      operation: (server: { url: string }) => Promise<unknown>,
    ) => operation({ url: 'http://localhost' });
    adapter.createClient = () => ({
      command: {
        list: async () => ({
          data: [
            { name: nativeSkillName, source: 'skill', template: 'Build the UI using beUI.' },
            { name: 'review', source: 'command', template: 'Custom command.' },
            { name: 'code-simplifier', source: 'command', template: 'User command.' },
            ...(nativeAudit
              ? [{ name: 'audit', source: 'skill', template: 'Audit native instructions.' }]
              : []),
          ],
        }),
      },
    });
    let exists = true;
    let sent: any;
    let excluded: string[] = [];
    const storage = {
      getWorkspace: () => ({
        id: thread.workspaceId,
        path: '/workspace',
        availability: 'available',
      }),
      getChatThread: () => (exists ? thread : undefined),
      getChatMessage: () => undefined,
      getSession: () => undefined,
    };
    const providers = {
      get: () => adapter,
      getOpenCode: () => adapter,
      list: () => [],
      plugins,
      expandSkillPrompt: async (
        _adapter: unknown,
        _cwd: string,
        prompt: string,
        excludedNames: string[] = [],
      ) => {
        excluded = excludedNames;
        return prompt.includes('/local')
          ? `Local first instructions.\n\n${prompt}`
          : prompt.includes('/audit') && !excludedNames.includes('audit')
            ? `Audit local instructions.\n\n${prompt}`
            : prompt;
      },
    };
    const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('skill-plugin-runtime'));
    const manager = new ChatManager(storage as never, providers as never, events) as any;
    manager.ensureProviderSession = async () => undefined;
    manager.resolveModelSelection = () => ({ model: 'model' });
    manager.sessions.sendTurn = async (input: unknown) => {
      sent = input;
      exists = false;
      return { threadId: thread.id, turnId: 'skill-plugin-turn' };
    };
    try {
      await manager.dispatchAcceptedTurn(
        {
          threadId: thread.id,
          commandId: 'skill-plugin-command',
          content,
          document: {
            version: 1,
            contexts: [],
            images: [],
            nativeCommand: marker,
            ...(label === 'file Skill marker shadowed by command'
              ? { inlineSkills: [{ invocation: 'review', start: 0, end: 7 }] }
              : {}),
          },
        },
        { id: 'skill-plugin-message' },
        content,
        thread,
      );
      expect(sent.command).toBe(expectedCommand);
      if (!expectedCommand) {
        if (content.includes(`/${nativeSkillName}`))
          expect(sent.input.split('Build the UI using beUI.')).toHaveLength(2);
        if (content.includes('/local'))
          expect(sent.input.split('Local first instructions.')).toHaveLength(2);
        if (content.includes('/audit'))
          expect(
            sent.input.split(
              nativeAudit ? 'Audit native instructions.' : 'Audit local instructions.',
            ),
          ).toHaveLength(2);
        expect(excluded).toContain(nativeSkillName);
        expect(excluded).toContain('review');
        if (nativeAudit) expect(excluded).toContain('audit');
      } else {
        expect(sent.input).toBe(content);
      }
      expect(sent.input).toContain(content);
      expect(sent.pluginCalls).toEqual(plugins.calls(content));
    } finally {
      await manager.close();
      events.close();
    }
  });
}

for (const providerKind of ['opencode', 'claude', 'codex', 'pi'] as const) {
  for (const failureStage of ['discovery', 'session', 'skills'] as const) {
    if (providerKind === 'opencode' && failureStage === 'session') continue;
    test(`${providerKind} retains enabled plugins after ${failureStage} failure and retries fresh`, async () => {
      const createdAt = '2026-01-01T00:00:00.000Z';
      const thread = ChatThreadSchema.parse({
        id: 'partial-resources-thread',
        workspaceId: 'partial-resources-workspace',
        title: 'Resources',
        providerInstanceId: providerKind,
        modelId: 'model',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt,
        updatedAt: createdAt,
      });
      const disabled: string[] = [];
      const plugins = new PluginRegistry(
        () => disabled,
        () => undefined,
      );
      let unavailable = true;
      let skillReads = 0;
      const piSession = providerKind === 'pi' && failureStage === 'session';
      const piSkill = {
        kind: 'skill',
        name: 'Review',
        description: 'Pi Skill',
        execution: 'native',
        invocation: 'skill:Review',
      } as const;
      const readNative = async () => {
        if (unavailable && failureStage !== 'skills') throw new Error('catalog unavailable');
        const command = {
          kind: 'command',
          name: 'Review',
          description: 'Review changes',
          argumentHint: '<commit>',
        };
        return piSession ? { prompts: [command], skills: [{ name: 'Review' }] } : [command];
      };
      const adapter = {
        kind: providerKind,
        hasSession: () => true,
        ...(failureStage === 'session' ? {} : { discoverResources: readNative }),
        listCommands: readNative,
        listSkills: readNative,
        commands: readNative,
      };
      const storage = {
        getChatThread: () => thread,
        getSession: () => undefined,
        getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
        listPendingChatActivities: () => [],
        getWorkspace: () => ({
          id: thread.workspaceId,
          path: '/workspace',
          availability: 'available',
        }),
      };
      const events = new RuntimeEventBus(
        RuntimeInstanceIdSchema.parse('partial-resources-runtime'),
      );
      const manager = new ChatManager(
        storage as never,
        {
          get: () => adapter,
          getOpenCode: () => adapter,
          getClaude: () => adapter,
          getCodex: () => adapter,
          getPi: () => adapter,
          plugins,
          listComposerSkills: async () => {
            skillReads++;
            if (unavailable && failureStage === 'skills')
              throw new Error('skill inventory unavailable');
            return [...plugins.resources(), ...(piSession ? [piSkill] : [])];
          },
        } as never,
        events,
      );
      try {
        expect(plugins.resources().length).toBeGreaterThan(0);
        expect(await manager.action(thread.id, { action: 'resources' })).toEqual({
          action: 'resources',
          resources: plugins.resources(),
          providerResourcesUnavailable: true,
        });
        expect(skillReads).toBe(failureStage === 'skills' ? 1 : 0);
        disabled.push(...plugins.list().map((plugin) => plugin.id));
        expect(await manager.action(thread.id, { action: 'resources' })).toEqual({
          action: 'resources',
          resources: [],
          providerResourcesUnavailable: true,
        });
        unavailable = false;
        expect(await manager.action(thread.id, { action: 'resources' })).toEqual({
          action: 'resources',
          resources: [
            ...(piSession ? [piSkill] : []),
            {
              kind: 'command',
              name: 'Review',
              description: 'Review changes',
              argumentHint: '<commit>',
            },
          ],
        });
        expect(skillReads).toBe(failureStage === 'skills' ? 3 : 1);
      } finally {
        await manager.close();
        events.close();
      }
    });
  }
}

test('Claude merges SDK Skills with enabled file state without duplicate command entries', async () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-claude-skill-resources-'));
  const home = join(root, 'home');
  const workspace = join(root, 'workspace');
  const files = (['project', 'personal'] as const).map((scope) => {
    const directory = join(scope === 'project' ? workspace : home, '.agents', 'skills', 'review');
    mkdirSync(directory, { recursive: true });
    const path = join(directory, 'SKILL.md');
    writeFileSync(
      path,
      `---\nname: review\ndescription: Review\nargument-hint: <file>\ncontext: fork\n---\n${scope} body sentinel\nReview $ARGUMENTS\n!\`git diff\``,
    );
    return {
      name: 'review',
      description: 'Review',
      scope,
      path: realpathSync(path),
      enabled: true,
    };
  });
  const disabled: string[] = [];
  const adapter = new ClaudeAdapter({
    instanceId: 'claude',
    kind: 'claude',
    binaryPath: 'claude',
  } as any) as any;
  adapter.chatPlugins = {};
  adapter.discoverSkills = async () => files;
  adapter.withMetadataQuery = async (
    _cwd: unknown,
    _signal: unknown,
    read: (runtime: unknown) => unknown,
  ) =>
    read({
      supportedCommands: async () => [
        { name: 'review', description: 'SDK review', argumentHint: '<file>', aliases: ['audit'] },
        { name: 'remote:review', description: 'Provider-only Skill', argumentHint: '' },
      ],
    });
  adapter.commands = () => adapter.discoverResources(workspace, new AbortController().signal);
  const localDirectory = join(workspace, '.agents', 'skills', 'local-only');
  mkdirSync(localDirectory, { recursive: true });
  writeFileSync(
    join(localDirectory, 'SKILL.md'),
    '---\nname: local-only\ndescription: Local instructions\n---\nLocal body sentinel',
  );
  const plugins = new PluginRegistry(
    () => [],
    () => undefined,
  );
  const skills = new SkillCatalog(
    () => [adapter],
    () => disabled,
    () => undefined,
    home,
  );
  const providers: ProviderRegistry = Object.assign(Object.create(ProviderRegistry.prototype), {
    plugins,
    skills,
    get: () => adapter,
    list: () => [],
  });
  const createdAt = '2026-01-01T00:00:00.000Z';
  const thread = ChatThreadSchema.parse({
    id: 'claude-skill-thread',
    workspaceId: 'claude-skill-workspace',
    title: 'Skills',
    providerInstanceId: 'claude',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 0,
    configurationLocked: false,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  let exists = true;
  let failure: string | undefined;
  const storage = {
    getChatThread: () => (exists ? thread : undefined),
    getChatThreadSequence: () => 0,
    getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
    listPendingChatActivities: () => [],
    getSession: () => undefined,
    getChatMessage: () => undefined,
    getWorkspace: () => ({ id: thread.workspaceId, path: workspace, availability: 'available' }),
    saveChatThread: (next: ChatThread) => next,
    saveChatMessageProjection: () => undefined,
    updateComposerMessage: (_id: string, update: { error?: string }) => {
      if (update.error) failure = update.error;
    },
  };
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('claude-skill-runtime'));
  const manager = new ChatManager(storage as never, providers, events) as any;
  try {
    for (const disabledScope of ['none', 'personal', 'project', 'all']) {
      disabled.splice(
        0,
        disabled.length,
        ...files
          .filter((file) => disabledScope === 'all' || file.scope === disabledScope)
          .map((file) => createHash('sha256').update(`path\0${file.path}`).digest('base64url')),
      );
      const result = await manager.action(thread.id, { action: 'resources' });
      expect(result.action).toBe('resources');
      expect(result.resources.some((resource: any) => resource.kind === 'command')).toBeFalse();
      const review = result.resources.filter((resource: any) => resource.name === 'review');
      if (disabledScope === 'all') expect(review).toEqual([]);
      else
        expect(review).toEqual([
          {
            kind: 'skill',
            name: 'review',
            description: 'SDK review',
            execution: disabledScope === 'none' ? 'native' : 'file',
            invocation: 'review',
            scope: disabledScope === 'project' ? 'personal' : 'project',
            argumentHint: '<file>',
            aliases: ['audit'],
          },
        ]);
      expect(
        result.resources.find((resource: any) => resource.name === 'remote:review'),
      ).toMatchObject({
        kind: 'skill',
        execution: 'native',
        invocation: 'remote:review',
      });
    }
    let sent: any;
    manager.ensureProviderSession = async () => undefined;
    manager.resolveModelSelection = () => ({ model: 'model' });
    manager.sessions.sendTurn = async (input: unknown) => {
      sent = input;
      exists = false;
      return { threadId: thread.id, turnId: 'claude-skill-turn' };
    };
    const dispatch = async (content: string, nativeCommand?: string, expectSend = true) => {
      exists = true;
      sent = undefined;
      failure = undefined;
      await manager.dispatchAcceptedTurn(
        {
          threadId: thread.id,
          commandId: 'claude-skill-command',
          content,
          ...(nativeCommand
            ? { document: { version: 1, images: [], contexts: [], nativeCommand } }
            : {}),
        },
        ChatMessageSchema.parse({
          id: 'claude-skill-message',
          threadId: thread.id,
          role: 'user',
          content,
          status: 'pending',
          createdAt,
          updatedAt: createdAt,
        }),
        content,
        thread,
      );
      if (expectSend) expect(sent).toBeDefined();
      else expect(sent).toBeUndefined();
      return sent;
    };
    disabled.length = 0;
    // Typed input and menu selection must both retain the CLI's native preprocessing.
    for (const marker of [undefined, 'review']) {
      await dispatch('/review src/app.ts', marker);
      expect(sent.command).toBe('review');
      expect(sent.input).toBe('/review src/app.ts');
      expect(sent.input).not.toContain('$ARGUMENTS');
      expect(sent.input).not.toContain('context: fork');
    }
    await dispatch('/remote:review src/app.ts');
    expect(sent.command).toBe('remote:review');
    expect(sent.input).toBe('/remote:review src/app.ts');

    for (const content of [
      '/review /hearth-code-simplifier:code-simplifier inspect',
      'Please use /review to inspect src/app.ts',
      '/review /remote:review inspect src/app.ts',
      '/review /local-only inspect src/app.ts',
    ]) {
      await dispatch(content, 'review');
      expect(sent.command).toBeUndefined();
      expect(sent.input).toContain('Invoke each with the Skill tool');
      expect(sent.input).toContain(JSON.stringify({ skill: 'review' }));
      expect(sent.input).not.toContain('project body sentinel');
      expect(sent.input).not.toContain('personal body sentinel');
      expect(sent.input).not.toContain('$ARGUMENTS');
      expect(sent.input).not.toContain('!`git diff`');
      expect(sent.pluginCalls).toEqual(plugins.calls(content));
      if (content.includes('/local-only'))
        expect(sent.input.split('Local body sentinel')).toHaveLength(2);
      if (content.includes('/remote:review'))
        expect(sent.input).toContain(JSON.stringify({ skill: 'remote:review' }));
    }

    await dispatch('/local-only inspect');
    expect(sent.command).toBeUndefined();
    expect(sent.input.split('Local body sentinel')).toHaveLength(2);
    expect(sent.input).not.toContain('Invoke each with the Skill tool');

    // A stale native marker must not execute a disabled same-name copy.
    for (const file of files) {
      disabled.splice(
        0,
        disabled.length,
        createHash('sha256').update(`path\0${file.path}`).digest('base64url'),
      );
      await dispatch('/review inspect', 'review');
      expect(sent.command).toBeUndefined();
      expect(sent.input).not.toContain(`${file.scope} body sentinel`);
      const enabledScope = file.scope === 'personal' ? 'project' : 'personal';
      expect(sent.input.split(`${enabledScope} body sentinel`)).toHaveLength(2);
    }
    disabled.splice(
      0,
      disabled.length,
      ...files.map((file) => createHash('sha256').update(`path\0${file.path}`).digest('base64url')),
    );
    await dispatch('/review inspect', 'review', false);
    expect(failure).toBe('Enable this Skill in Settings → Skills.');
  } finally {
    await manager.close();
    events.close();
    rmSync(root, { recursive: true, force: true });
  }
});

for (const disabledScope of ['personal', 'project', 'all'] as const) {
  for (const inline of [false, true]) {
    test(`OpenCode preserves enabled file fallbacks: disabled=${disabledScope}, inline=${inline}`, async () => {
      const root = mkdtempSync(join(tmpdir(), 'hearth-skill-fallback-'));
      const workspace = join(root, 'workspace');
      const home = join(root, 'home');
      const files = (['project', 'personal'] as const).map((scope) => {
        const directory = join(
          scope === 'project' ? workspace : home,
          '.agents',
          'skills',
          'review',
        );
        mkdirSync(directory, { recursive: true });
        writeFileSync(
          join(directory, 'SKILL.md'),
          `---\nname: review\ndescription: Review\n---\n${scope} file instructions`,
        );
        return {
          name: 'review',
          description: 'Review',
          scope,
          path: realpathSync(join(directory, 'SKILL.md')),
          enabled: true,
        };
      });
      const disabledIds = files
        .filter((file) => disabledScope === 'all' || file.scope === disabledScope)
        .map((file) => createHash('sha256').update(`path\0${file.path}`).digest('base64url'));
      const adapter = new OpenCodeAdapter({
        instanceId: 'opencode',
        kind: 'opencode',
        binaryPath: 'opencode',
      } as any) as any;
      adapter.chatPlugins = {};
      adapter.discoverSkills = async () => files;
      adapter.serverOwner.withServer = async (
        _signal: unknown,
        operation: (server: { url: string }) => Promise<unknown>,
      ) => operation({ url: 'http://localhost' });
      adapter.createClient = () => ({
        command: {
          list: async () => ({
            data: [{ name: 'review', source: 'skill', template: 'Native body must stay excluded' }],
          }),
        },
      });
      const plugins = new PluginRegistry(
        () => [],
        () => undefined,
      );
      const skills = new SkillCatalog(
        () => [adapter],
        () => disabledIds,
        () => undefined,
        home,
      );
      const providers: ProviderRegistry = Object.assign(Object.create(ProviderRegistry.prototype), {
        plugins,
        skills,
        get: () => adapter,
        getOpenCode: () => adapter,
        list: () => [],
      });
      const createdAt = '2026-01-01T00:00:00.000Z';
      const thread = ChatThreadSchema.parse({
        id: 'fallback-thread',
        workspaceId: 'fallback-workspace',
        title: 'Fallback',
        providerInstanceId: 'opencode',
        modelId: 'model',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt,
        updatedAt: createdAt,
      });
      let exists = true;
      let sent: any;
      const storage = {
        getWorkspace: () => ({
          id: thread.workspaceId,
          path: workspace,
          availability: 'available',
        }),
        getChatThread: () => (exists ? thread : undefined),
        getChatMessage: () => undefined,
        getSession: () => undefined,
      };
      const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('fallback-runtime'));
      const manager = new ChatManager(storage as never, providers, events) as any;
      manager.ensureProviderSession = async () => undefined;
      manager.resolveModelSelection = () => ({ model: 'model' });
      manager.sessions.sendTurn = async (input: unknown) => {
        sent = input;
        exists = false;
        return { threadId: thread.id, turnId: 'fallback-turn' };
      };
      try {
        const catalog = await adapter.readCommandCatalog(workspace);
        const resources = (
          await providers.listComposerSkills(adapter, workspace, catalog.resources)
        ).filter((resource) => resource.name === 'review');
        const content = inline ? 'Please use /review now' : '/review inspect';
        await manager.dispatchAcceptedTurn(
          { threadId: thread.id, commandId: 'fallback-command', content },
          { id: 'fallback-message' },
          content,
          thread,
        );
        expect(sent.command).toBeUndefined();
        expect(sent.input).not.toContain('Native body must stay excluded');
        if (disabledScope === 'all') {
          expect(resources).toEqual([]);
          expect(sent.input).toBe(content);
        } else {
          const enabledScope = disabledScope === 'personal' ? 'project' : 'personal';
          expect(resources).toMatchObject([
            { kind: 'skill', name: 'review', scope: enabledScope, execution: 'file' },
          ]);
          expect(sent.input).toContain(`${enabledScope} file instructions`);
          expect(sent.input).not.toContain(`${disabledScope} file instructions`);
        }
      } finally {
        await manager.close();
        events.close();
        rmSync(root, { recursive: true, force: true });
      }
    });
  }
}

describe('managed Agent lifecycle actions', () => {
  const createdAt = '2026-01-01T00:00:00.000Z';

  function threads() {
    const parent = ChatThreadSchema.parse({
      id: 'managed-action-parent',
      workspaceId: 'managed-action-workspace',
      title: 'Parent',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const child = ChatThreadSchema.parse({
      ...parent,
      id: 'managed-action-child',
      title: 'Child',
      parentThreadId: parent.id,
      createdBy: 'agent',
      status: 'running',
      activeTurnId: 'managed-action-turn',
    });
    return { parent, child };
  }

  test('detaches active work without canceling its queue', async () => {
    const { parent, child } = threads();
    let detached = child;
    let canceled = false;
    const storage = {
      getChatThread: (id: ThreadId) => (id === parent.id ? parent : detached),
      getChatSnapshot: (id: ThreadId) => ({
        thread: id === parent.id ? parent : detached,
        messages: [],
        activities: [],
      }),
      getChatThreadSequence: () => 1,
      getSession: () => undefined,
      listChatChildThreads: (id: ThreadId) => (id === parent.id ? [detached] : []),
      listPendingChatActivities: () => [],
      activeChatAgentCommand: () => undefined,
      nextChatAgentCommand: () => undefined,
      listActiveChatAgentCommands: () => [],
      listChatProviderAgents: () => [],
      cancelChatAgentCommands: () => {
        canceled = true;
      },
      detachChatAgent: (next: ChatThread) => {
        detached = ChatThreadSchema.parse(next);
        return detached;
      },
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-managed-detach'));
    const manager = new ChatManager(storage as never, { list: () => [] } as never, bus);

    await manager.manageAgent(
      { action: 'detach', parentThreadId: parent.id, threadId: child.id },
      {} as never,
    );

    expect(canceled).toBeFalse();
    expect(detached.parentThreadId).toBeNull();
    expect(detached.status).toBe('running');
    expect(detached.activeTurnId).toBe(child.activeTurnId);
    manager.close();
    bus.close();
  });

  test('stops active work before archiving it', async () => {
    const { parent, child } = threads();
    let currentChild = child;
    const actions: string[] = [];
    const storage = {
      getChatThread: (id: ThreadId) => (id === parent.id ? parent : currentChild),
      getChatSnapshot: (id: ThreadId) => ({
        thread: id === parent.id ? parent : currentChild,
        messages: [],
        activities: [],
      }),
      getChatThreadSequence: () => 1,
      getSession: () => undefined,
      listChatChildThreads: (id: ThreadId) => (id === parent.id ? [currentChild] : []),
      listPendingChatActivities: () => [],
      activeChatAgentCommand: () => undefined,
      nextChatAgentCommand: () => undefined,
      listActiveChatAgentCommands: () => [],
      listChatProviderAgents: () => [],
      cancelChatAgentCommands: () => actions.push('cancel-queue'),
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-managed-archive'));
    const manager = new ChatManager(storage as never, { list: () => [] } as never, bus);
    (manager as any).interrupt = async () => {
      actions.push('interrupt');
      currentChild = ChatThreadSchema.parse({
        ...currentChild,
        status: 'interrupted',
        activeTurnId: null,
      });
    };
    (manager as any).manage = async () => {
      actions.push('archive');
      currentChild = ChatThreadSchema.parse({
        ...currentChild,
        archivedAt: '2026-01-01T00:00:01.000Z',
      });
      return { thread: currentChild, workspaceSession: null };
    };

    await manager.manageAgent(
      { action: 'archive', parentThreadId: parent.id, threadId: child.id },
      {} as never,
    );

    expect(actions).toEqual(['interrupt', 'cancel-queue', 'archive']);
    expect(currentChild.archivedAt).toBe('2026-01-01T00:00:01.000Z');
    manager.close();
    bus.close();
  });
});

describe('Chat manager recovery', () => {
  test('keeps the logical Turn running after the Provider finishes while a managed child is active', () => {
    const createdAt = '2026-01-01T00:00:00.000Z';
    const threadId = ThreadIdSchema.parse('thread-agent-wait');
    const turnId = TurnIdSchema.parse('turn-agent-wait');
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId: 'workspace-agent-wait',
      title: 'Agent wait',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      agentTurn: { logicalTurnId: turnId, phase: 'provider-running' },
      latestTurn: {
        turnId,
        state: 'running',
        requestedAt: createdAt,
        startedAt: createdAt,
        completedAt: null,
        assistantMessageId: null,
      },
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const storage = {
      hasChatEvent: () => false,
      getChatThreadSequence: () => 1,
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      saveChatThread: (next: ChatThread) => {
        thread = ChatThreadSchema.parse(next);
        return thread;
      },
      listPendingChatActivities: () => [],
      listActiveChatAgentCommands: () => [
        {
          id: 'child-command',
          parentThreadId: threadId,
          threadId: 'child-thread',
          ownerTurnId: turnId,
          kind: 'task',
          prompt: 'Inspect',
          status: 'running',
          createdAt,
          updatedAt: createdAt,
        },
      ],
      activeChatAgentCommand: () => undefined,
      listChatProviderAgents: () => [],
      listChatChildThreads: () => [],
      nextChatAgentCommand: () => undefined,
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-agent-wait'));
    const manager = new ChatManager(storage as never, { list: () => [] } as never, bus);

    bus.publish({
      eventId: 'parent-native-completed',
      type: 'turn.completed',
      createdAt: '2026-01-01T00:00:01.000Z',
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      threadId,
      turnId,
      payload: {},
    });

    expect(thread).toMatchObject({
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId: turnId, phase: 'waiting-agents' },
      latestTurn: { turnId, state: 'running', completedAt: null },
    });
    manager.close();
    bus.close();
  });

  test('finishes a waiting logical Turn after its last Provider child settles', () => {
    const createdAt = '2026-01-01T00:00:00.000Z';
    const threadId = ThreadIdSchema.parse('thread-provider-agent-wait');
    const turnId = TurnIdSchema.parse('turn-provider-agent-wait');
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId: 'workspace-provider-agent-wait',
      title: 'Provider Agent wait',
      providerInstanceId: ProviderInstanceIdSchema.parse('claude'),
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId: turnId, phase: 'waiting-agents' },
      latestTurn: {
        turnId,
        state: 'running',
        requestedAt: createdAt,
        startedAt: createdAt,
        completedAt: null,
        assistantMessageId: null,
      },
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let agent = ChatAgentDescriptorSchema.parse({
      id: 'provider-child',
      kind: 'provider',
      workspaceId: thread.workspaceId,
      parentThreadId: threadId,
      parentAgentId: null,
      originTurnId: turnId,
      threadId: null,
      providerInstanceId: 'claude',
      providerKind: 'claude',
      modelId: 'model',
      title: 'Inspect',
      detailMode: 'provider-timeline',
      status: 'running',
      createdAt,
      updatedAt: createdAt,
    });
    const storage = {
      hasChatEvent: () => false,
      getChatThreadSequence: () => 1,
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      saveChatThread: (next: ChatThread) => {
        thread = ChatThreadSchema.parse(next);
        return thread;
      },
      listPendingChatActivities: () => [],
      listActiveChatAgentCommands: () => [],
      activeChatAgentCommand: () => undefined,
      nextChatAgentCommand: () => undefined,
      listChatProviderAgents: () => [agent],
      getChatProviderAgent: () => agent,
      getChatProviderAgentSnapshot: () => ({
        agent,
        snapshotSequence: 1,
        messages: [],
        activities: [],
      }),
      saveChatProviderAgentProjection: (next: typeof agent) => {
        agent = ChatAgentDescriptorSchema.parse(next);
      },
      listChatChildThreads: () => [],
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-provider-agent-wait'));
    const manager = new ChatManager(
      storage as never,
      { list: () => [{ instanceId: 'claude', kind: 'claude' }] } as never,
      bus,
    );

    bus.publish({
      eventId: 'provider-child-completed',
      type: 'agent.completed',
      createdAt: '2026-01-01T00:00:02.000Z',
      provider: 'claude',
      providerInstanceId: ProviderInstanceIdSchema.parse('claude'),
      threadId,
      turnId,
      agentId: agent.id,
      payload: { status: 'completed' },
    });

    expect(agent.status).toBe('completed');
    expect(thread).toMatchObject({
      status: 'idle',
      activeTurnId: null,
      agentTurn: null,
      latestTurn: { turnId, state: 'done', completedAt: '2026-01-01T00:00:02.000Z' },
    });
    manager.close();
    bus.close();
  });

  test('settles each internal continuation command while other children still run', () => {
    const createdAt = '2026-01-01T00:00:00.000Z';
    const threadId = ThreadIdSchema.parse('thread-agent-continuation');
    const logicalTurnId = TurnIdSchema.parse('turn-agent-root');
    const continuationTurnId = TurnIdSchema.parse('turn-agent-continuation');
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId: 'workspace-agent-continuation',
      title: 'Agent continuation',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: continuationTurnId,
      agentTurn: { logicalTurnId, phase: 'continuation-running' },
      latestTurn: {
        turnId: logicalTurnId,
        state: 'running',
        requestedAt: createdAt,
        startedAt: createdAt,
        completedAt: null,
        assistantMessageId: null,
      },
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const updates: Array<[string, string]> = [];
    const notification = {
      id: 'notification-command',
      parentThreadId: threadId,
      threadId,
      ownerTurnId: logicalTurnId,
      kind: 'notification' as const,
      prompt: 'Agent finished',
      status: 'running' as const,
      createdAt,
      updatedAt: createdAt,
    };
    const child = {
      ...notification,
      id: 'child-command',
      threadId: ThreadIdSchema.parse('child-thread'),
      kind: 'task' as const,
      status: 'pending' as const,
    };
    const storage = {
      hasChatEvent: () => false,
      getChatThreadSequence: () => 1,
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      saveChatThread: (next: ChatThread) => {
        thread = ChatThreadSchema.parse(next);
        return thread;
      },
      listPendingChatActivities: () => [],
      listActiveChatAgentCommands: () => [notification, child],
      activeChatAgentCommand: () => notification,
      updateChatAgentCommand: (id: string, status: string) => updates.push([id, status]),
      listChatProviderAgents: () => [],
      listChatChildThreads: () => [],
      nextChatAgentCommand: () => undefined,
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-agent-continuation'));
    const manager = new ChatManager(storage as never, { list: () => [] } as never, bus);

    bus.publish({
      eventId: 'continuation-completed',
      type: 'turn.completed',
      createdAt: '2026-01-01T00:00:01.000Z',
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      threadId,
      turnId: continuationTurnId,
      payload: {},
    });

    expect(updates).toContainEqual(['notification-command', 'done']);
    expect(thread).toMatchObject({
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId, phase: 'waiting-agents' },
    });
    manager.close();
    bus.close();
  });

  test('reconciles an interrupted running Chat without eagerly recovering its native Session', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-recovery');
    const threadId = ThreadIdSchema.parse('thread-recovery');
    const turnId = TurnIdSchema.parse('turn-recovery');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread: ChatThread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Recovery',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let message: ChatMessage = ChatMessageSchema.parse({
      id: `${turnId}:assistant`,
      threadId,
      turnId,
      role: 'assistant',
      stream: 'assistant',
      content: 'partial',
      status: 'streaming',
      createdAt,
      updatedAt: createdAt,
    });
    let session: ProviderSession = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'codex',
      status: 'running',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
      activeTurnId: turnId,
      createdAt,
      updatedAt: createdAt,
    });
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      listProjects: () => [],
      listRecoverableSessions: () => [session],
      saveTurn: () => undefined,
      saveSession: (next: ProviderSession) => {
        session = next;
      },
      getChatThread: () => thread,
      getChatActivity: () => undefined,
      getChatSnapshot: () => ({ thread, messages: [message], activities: [] }),
      saveChatMessageProjection: (nextThread: ChatThread, nextMessage: ChatMessage) => {
        thread = nextThread;
        message = ChatMessageSchema.parse(nextMessage);
      },
      saveChatThread: (next: ChatThread) => {
        thread = next;
        return next;
      },
      saveChatActivityProjection: (next: ChatThread) => {
        thread = next;
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-test'));
    let recoverCalls = 0;
    const adapter = {
      recoverSession: async () => {
        recoverCalls += 1;
        return session;
      },
    };
    const manager = new ChatManager(
      storage as never,
      { get: () => adapter, accountExists: () => true } as never,
      eventBus,
    );

    await manager.start();

    expect(thread.status).toBe('interrupted');
    expect(thread.activeTurnId).toBeNull();
    expect(message.status).toBe('done');
    expect(session.status).toBe('interrupted');
    expect(recoverCalls).toBe(0);

    thread = ChatThreadSchema.parse({ ...thread, status: 'running', activeTurnId: turnId });
    message = ChatMessageSchema.parse({ ...message, status: 'streaming' });
    eventBus.publish({
      eventId: 'session-exited',
      type: 'session.exited',
      createdAt: '2026-01-01T00:00:02.000Z',
      provider: 'codex',
      providerInstanceId,
      threadId,
      payload: { reason: 'stopped' },
    });
    expect(thread.status).toBe('interrupted');
    expect(thread.activeTurnId).toBeNull();
    expect(message.status).toBe('done');
    manager.close();
    eventBus.close();
  });

  test('reports a removed bound account without resolving its adapter', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-missing-provider-account');
    const threadId = ThreadIdSchema.parse('thread-missing-provider-account');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Missing account',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const session = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      providerAccountId: accountId,
      provider: 'codex',
      status: 'interrupted',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
      createdAt,
      updatedAt: createdAt,
    });
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-missing-provider-account'),
    );
    const manager = new ChatManager(
      {
        getChatThread: () => thread,
        getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
        listPendingChatActivities: () => [],
        getSession: () => session,
      } as never,
      {
        accountExists: () => false,
        get: () => {
          throw new Error('removed account adapter must not be resolved');
        },
      } as never,
      eventBus,
    );

    expect(await manager.inspectSessionAccess(threadId)).toMatchObject({
      status: 'account_missing',
    });
    manager.close();
    eventBus.close();
  });

  test('settles an imported active Turn without synchronizing history at startup', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-import-recovery');
    const threadId = ThreadIdSchema.parse('thread-import-recovery');
    const turnId = TurnIdSchema.parse('turn-import-recovery');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let historyReads = 0;
    let recoverCalls = 0;
    let thread: ChatThread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Recovery',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      draft: '',
      createdAt,
      updatedAt: createdAt,
      latestTurn: {
        turnId,
        state: 'running',
        requestedAt: createdAt,
        startedAt: createdAt,
        completedAt: null,
        assistantMessageId: `${turnId}:assistant`,
      },
    });
    let message: ChatMessage = ChatMessageSchema.parse({
      id: `${turnId}:assistant`,
      threadId,
      turnId,
      role: 'assistant',
      stream: 'assistant',
      content: 'partial',
      status: 'streaming',
      createdAt,
      updatedAt: createdAt,
    });
    let session: ProviderSession = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'codex',
      status: 'running',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
      activeTurnId: turnId,
      createdAt,
      updatedAt: createdAt,
    });
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      listProjects: () => [],
      listRecoverableSessions: () => [session],
      saveTurn: () => undefined,
      saveSession: (next: ProviderSession) => {
        session = next;
      },
      getSession: () => session,
      getWorkspace: () => ({ id: workspaceId, path: '/workspace', availability: 'available' }),
      getProviderHistoryBinding: () => ({
        providerInstanceId,
        providerAccountId: null,
        nativeSessionId: 'native-thread',
        threadId,
        synchronizedAt: createdAt,
        activatedAt: createdAt,
        nativeUpdatedAt: null,
        lastSyncError: null,
      }),
      getChatThread: () => thread,
      getChatActivity: () => undefined,
      getChatSnapshot: () => ({ thread, messages: [message], activities: [] }),
      saveChatMessageProjection: (nextThread: ChatThread, nextMessage: ChatMessage) => {
        thread = nextThread;
        message = ChatMessageSchema.parse(nextMessage);
      },
      saveChatThread: (next: ChatThread) => {
        thread = next;
        return next;
      },
      saveChatActivityProjection: (next: ChatThread) => {
        thread = next;
      },
      recordProviderHistorySyncFailure: () => undefined,
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-import-recovery'));
    const adapter = {
      kind: 'codex' as const,
      config: { instanceId: providerInstanceId, displayName: 'Codex' },
      listHistory: async () => {
        historyReads += 1;
        return [
          {
            nativeSessionId: 'native-thread',
            title: 'Imported',
            createdAt,
            updatedAt: createdAt,
            messageCount: 1,
          },
        ];
      },
      readHistory: async () => {
        historyReads += 1;
        throw new Error('native history unavailable');
      },
      recoverSession: async () => {
        recoverCalls += 1;
        return { ...session, status: 'ready' as const };
      },
    };
    const manager = new ChatManager(storage as never, { get: () => adapter } as never, eventBus);

    await manager.start();

    expect(historyReads).toBe(0);
    expect(recoverCalls).toBe(0);
    expect(thread.status).toBe('interrupted');
    expect(thread.activeTurnId).toBeNull();
    expect(message.status).toBe('done');
    expect(session.status).toBe('interrupted');
    manager.close();
    eventBus.close();
  });

  test('keeps terminal subagent status and bounds Provider presentation text', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-subagent-projection');
    const threadId = ThreadIdSchema.parse('thread-subagent-projection');
    const turnId = TurnIdSchema.parse('turn-subagent-projection');
    const providerInstanceId = ProviderInstanceIdSchema.parse('claude');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Subagent projection',
      providerInstanceId,
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let storedAgent: ChatAgentDescriptor | undefined;
    const storage = {
      hasChatEvent: () => false,
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [], agents: [] }),
      getChatProviderAgent: () => storedAgent,
      listChatProviderAgents: () => (storedAgent ? [storedAgent] : []),
      getChatProviderAgentSnapshot: () => undefined,
      saveChatProviderAgentProjection: (agent: ChatAgentDescriptor) => {
        storedAgent = agent;
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-subagent'));
    const manager = new ChatManager(
      storage as never,
      { list: () => [{ instanceId: providerInstanceId, kind: 'claude' }] } as never,
      eventBus,
    );
    const longText = 'progress '.repeat(500);
    const publish = (eventId: string, status: 'completed' | 'running') =>
      eventBus.publish({
        eventId,
        type: status === 'completed' ? 'agent.completed' : 'agent.updated',
        createdAt,
        provider: 'claude',
        providerInstanceId,
        threadId,
        turnId,
        agentId: 'agent-tool',
        itemId: 'agent-tool',
        payload: {
          title: 'Inspect implementation',
          description: longText,
          progress: longText,
          status,
        },
      });

    publish('agent-completed', 'completed');
    publish('late-agent-progress', 'running');

    const agent = manager.get(threadId).agents[0];
    expect(agent).toMatchObject({ id: 'agent-tool', status: 'completed' });
    expect(agent?.title.length).toBeLessThanOrEqual(160);
    expect(agent?.description?.length).toBeLessThanOrEqual(2_000);
    expect(agent?.progress?.length).toBeLessThanOrEqual(2_000);
    manager.close();
    eventBus.close();
  });

  test('does not turn managed Agent tool activity into duplicate Provider agents', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-managed-agent-projection');
    const threadId = ThreadIdSchema.parse('thread-managed-agent-projection');
    const turnId = TurnIdSchema.parse('turn-managed-agent-projection');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Managed Agent projection',
      providerInstanceId,
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const activities = new Map<string, ReturnType<typeof ChatActivitySchema.parse>>();
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getChatThread: () => thread,
      getChatActivity: (id: string) => activities.get(id),
      getChatSnapshot: () => ({ thread, messages: [], activities: [...activities.values()] }),
      listChatProviderAgents: () => [],
      saveChatActivityProjection: (
        next: ChatThread,
        activity: ReturnType<typeof ChatActivitySchema.parse>,
      ) => {
        thread = next;
        activities.set(activity.id, activity);
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-managed-agent'));
    const manager = new ChatManager(
      storage as never,
      { list: () => [{ instanceId: providerInstanceId, kind: 'codex' }] } as never,
      eventBus,
    );

    eventBus.publish({
      eventId: 'managed-agent-tool-completed',
      type: 'item.completed',
      createdAt,
      provider: 'codex',
      providerInstanceId,
      threadId,
      turnId,
      itemId: 'create-agent-call',
      payload: {
        toolName: 'create_agent',
        toolCallId: 'create-agent-call',
        itemType: 'subagent',
        action: 'tool',
        title: 'Create Agent',
        status: 'completed',
      },
    });

    expect(manager.get(threadId).agents).toEqual([]);
    manager.close();
    eventBus.close();
  });

  test('uses durable Provider agents instead of re-projecting parent timeline activities', () => {
    const thread = ChatThreadSchema.parse({
      id: 'thread-durable-agent',
      workspaceId: 'workspace-durable-agent',
      title: 'Durable Provider Agent',
      providerInstanceId: 'codex',
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
    });
    const storedAgent = ChatAgentDescriptorSchema.parse({
      id: 'native-child',
      kind: 'provider',
      workspaceId: thread.workspaceId,
      parentThreadId: thread.id,
      parentAgentId: null,
      threadId: null,
      providerInstanceId: 'codex',
      providerKind: 'codex',
      modelId: 'model',
      title: 'Native child',
      description: 'Inspect the project',
      subtitle: null,
      detailMode: 'provider-timeline',
      status: 'completed',
      progress: null,
      createdAt: thread.createdAt,
      updatedAt: thread.updatedAt,
    });
    const phantomRoot = ChatAgentDescriptorSchema.parse({
      ...storedAgent,
      id: 'native-root',
      title: 'Root thread',
    });
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-durable-agent'));
    const manager = new ChatManager(
      {
        getSession: () => ({ resumeCursor: { provider: 'codex', threadId: 'native-root' } }),
        listChatProviderAgents: () => [storedAgent, phantomRoot],
      } as never,
      { list: () => [] } as never,
      eventBus,
    );
    const duplicateActivity = ChatActivitySchema.parse({
      id: 'duplicate-agent-activity',
      threadId: thread.id,
      turnId: 'turn-durable-agent',
      ordinal: 0,
      kind: 'tool',
      eventType: 'item.completed',
      title: 'Used agent',
      status: 'done',
      toolCallId: 'duplicate-agent-activity',
      payload: {
        toolName: 'spawnAgent',
        toolCallId: 'duplicate-agent-activity',
        itemType: 'subagent',
        action: 'tool',
        status: 'completed',
      },
      createdAt: thread.createdAt,
      updatedAt: thread.updatedAt,
    });

    expect(
      (manager as any).listProviderAgentDescriptors({ thread, activities: [duplicateActivity] }),
    ).toEqual([storedAgent]);
    manager.close();
    eventBus.close();
  });
});

test('projects Provider child messages and tools into one durable read-only timeline', () => {
  const createdAt = '2026-01-01T00:00:00.000Z';
  const workspaceId = WorkspaceIdSchema.parse('workspace-provider-child');
  const threadId = ThreadIdSchema.parse('thread-provider-child');
  const turnId = TurnIdSchema.parse('turn-provider-child');
  const providerInstanceId = ProviderInstanceIdSchema.parse('claude');
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId,
    title: 'Provider child',
    providerInstanceId,
    modelId: 'claude-test',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 0,
    configurationLocked: true,
    status: 'running',
    activeTurnId: turnId,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  let sequence = 0;
  const agents = new Map<string, any>();
  const messages = new Map<string, ChatMessage>();
  const activities = new Map<string, ReturnType<typeof ChatActivitySchema.parse>>();
  const storage = {
    hasChatEvent: () => false,
    getChatThread: () => thread,
    getChatThreadSequence: () => sequence,
    getChatSnapshot: () => ({
      snapshotSequence: sequence,
      thread,
      messages: [],
      activities: [],
      agents: [],
    }),
    listPendingChatActivities: () => [],
    listChatProviderAgents: () => [...agents.values()],
    getChatProviderAgent: (_parent: string, id: string) => agents.get(id),
    getChatProviderAgentNextOrdinal: () => messages.size + activities.size,
    getChatProviderAgentMessage: (_parent: string, _agent: string, id: string) => messages.get(id),
    getChatProviderAgentActivity: (_parent: string, _agent: string, id: string) =>
      activities.get(id),
    getChatProviderAgentSnapshot: (_parent: string, id: string) => {
      const agent = agents.get(id);
      return agent
        ? {
            agent,
            snapshotSequence: sequence,
            messages: [...messages.values()],
            activities: [...activities.values()],
          }
        : undefined;
    },
    saveChatProviderAgentProjection: (agent: any, _eventId: string, _type: string, item?: any) => {
      sequence += 1;
      agents.set(agent.id, agent);
      if (item?.role) messages.set(item.id, item);
      else if (item?.kind) activities.set(item.id, item);
    },
  };
  const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-provider-child'));
  const manager = new ChatManager(
    storage as never,
    { list: () => [{ instanceId: providerInstanceId, kind: 'claude' }] } as never,
    bus,
  );
  const publish = (
    eventId: string,
    type: ProviderRuntimeEvent['type'],
    payload: Record<string, unknown>,
    itemId?: string,
  ) => {
    const event: ProviderRuntimeEvent = {
      eventId,
      type,
      createdAt,
      provider: 'claude',
      providerInstanceId,
      threadId,
      turnId,
      agentId: 'agent-1',
      ...(itemId ? { itemId } : {}),
      payload,
    };
    bus.publish(event);
  };

  publish('agent-started', 'agent.started', {
    title: 'Explore',
    description: 'Inspect the implementation',
    prompt: 'Inspect the implementation',
    status: 'running',
  });
  publish(
    'tool-started',
    'item.started',
    {
      toolName: 'Read',
      toolCallId: 'read-1',
      itemType: 'file-read',
      action: 'read',
      target: 'README.md',
      status: 'inProgress',
    },
    'read-1',
  );
  publish(
    'tool-completed',
    'item.completed',
    {
      toolName: 'Read',
      toolCallId: 'read-1',
      itemType: 'file-read',
      action: 'read',
      target: 'README.md',
      detail: 'README contents',
      status: 'completed',
    },
    'read-1',
  );
  const toolDetail = manager.readAgent(threadId, 'agent-1');
  expect(toolDetail.agent.status).toBe('running');
  expect(toolDetail.activities).toHaveLength(1);
  expect(toolDetail.activities[0]).toMatchObject({ status: 'done', toolCallId: 'read-1' });

  publish('answer', 'content.completed', {
    stream: 'assistant',
    blockId: 'answer-1',
    delta: '# Final report',
  });
  publish('agent-completed', 'agent.completed', {
    status: 'completed',
    summary: '# Final report',
  });

  const detail = manager.readAgent(threadId, 'agent-1');
  expect(detail.agent.status).toBe('completed');
  expect(detail.messages.map(({ content }) => content)).toEqual([
    'Inspect the implementation',
    '# Final report',
  ]);
  expect(detail.activities).toHaveLength(1);
  expect(detail.activities[0]).toMatchObject({ status: 'done', toolCallId: 'read-1' });

  // Providers without streamed child prose still expose their terminal summary.
  messages.clear();
  activities.clear();
  const summaryDetail = manager.readAgent(threadId, 'agent-1');
  expect(summaryDetail.messages).toMatchObject([
    { source: 'agent-notification', content: '# Final report' },
  ]);
  expect(summaryDetail.activities).toEqual([]);

  manager.close();
  bus.close();
});

test('does not project Claude hook lifecycle events into Chat activities', () => {
  const createdAt = '2026-01-01T00:00:00.000Z';
  const threadId = ThreadIdSchema.parse('thread-claude-hook');
  const providerInstanceId = ProviderInstanceIdSchema.parse('claude');
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId: WorkspaceIdSchema.parse('workspace-claude-hook'),
    title: 'Claude hook',
    providerInstanceId,
    modelId: 'claude-test',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 0,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  let savedActivities = 0;
  const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-claude-hook'));
  const manager = new ChatManager(
    {
      hasChatEvent: () => false,
      getChatThread: () => thread,
      saveChatActivityProjection: () => {
        savedActivities += 1;
      },
    } as never,
    { list: () => [{ instanceId: providerInstanceId, kind: 'claude' }] } as never,
    bus,
  );

  bus.publish({
    eventId: 'claude-hook-started',
    type: 'claude.hook.updated',
    createdAt,
    provider: 'claude',
    providerInstanceId,
    threadId,
    payload: {
      message: {
        type: 'system',
        subtype: 'hook_started',
        hook_event: 'SessionStart',
      },
    },
  });

  expect(savedActivities).toBe(0);
  manager.close();
  bus.close();
});

describe('Chat context compaction', () => {
  test('persists one activity without adding a Chat message', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-compaction');
    const threadId = ThreadIdSchema.parse('thread-compaction');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Compaction',
      providerInstanceId,
      modelId: 'gpt-test',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const session = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'codex',
      status: 'ready',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      modelSelection: { instanceId: providerInstanceId, model: 'gpt-test' },
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
      createdAt,
      updatedAt: createdAt,
    });
    let activity: ReturnType<typeof ChatActivitySchema.parse> | undefined;
    let finish!: () => void;
    const compact = new Promise<void>((resolve) => {
      finish = resolve;
    });
    const adapter = {
      capabilities: {
        provider: 'codex' as const,
        resume: true as const,
        features: ['session.compact'] as const,
      },
      hasSession: () => true,
      compact: async () => compact,
    };
    const storage = {
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: activity ? [activity] : [] }),
      getChatThreadSequence: () => 1,
      getWorkspace: () => ({ workspaceId, path: '/workspace', availability: 'available' }),
      getSession: () => session,
      getProviderHistoryBinding: () => undefined,
      listPendingChatActivities: () => (activity?.status === 'running' ? [activity] : []),
      getChatActivity: () => activity,
      saveChatThread: (next: ChatThread) => {
        thread = next;
        return next;
      },
      saveChatActivityProjection: (
        next: ChatThread,
        nextActivity: ReturnType<typeof ChatActivitySchema.parse>,
      ) => {
        thread = next;
        activity = nextActivity;
      },
    };
    const providers = {
      get: () => adapter,
      list: () => [
        {
          instanceId: providerInstanceId,
          status: 'ready',
          modelsStale: false,
          models: [
            {
              id: 'gpt-test',
              name: 'GPT Test',
              reasoningEfforts: [],
              serviceTiers: [],
              availability: 'available',
            },
          ],
        },
      ],
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-compaction'));
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    expect(await manager.action(threadId, { action: 'session.compact' })).toEqual({
      action: 'session.compact',
      status: 'accepted',
    });
    expect(thread.status).toBe('running');
    expect(thread.messageCount).toBe(1);
    expect(activity).toMatchObject({ kind: 'compaction', status: 'running' });

    finish();
    await compact;
    await Promise.resolve();
    expect(thread.status).toBe('idle');
    expect(thread.messageCount).toBe(1);
    expect(activity).toMatchObject({ kind: 'compaction', status: 'done' });

    manager.close();
    eventBus.close();
  });
});

describe('Chat command acceptance', () => {
  test('acknowledges a durable send before Provider work completes', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-command-acceptance');
    const threadId = ThreadIdSchema.parse('thread-command-acceptance');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'New Chat',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      nextOrdinal: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: 'hello',
      createdAt,
      updatedAt: createdAt,
    });
    const session = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'codex',
      status: 'ready',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      createdAt,
      updatedAt: createdAt,
    });
    let sendTurnCalled = false;
    let historyReads = 0;
    let catalogReady = false;
    let acceptedCommands = 0;
    const never = new Promise<never>(() => undefined);
    const adapter = {
      kind: 'codex' as const,
      config: { instanceId: providerInstanceId, displayName: 'Codex' },
      hasSession: () => true,
      listHistory: async () => {
        historyReads += 1;
        return [];
      },
      readHistory: async () => {
        historyReads += 1;
        throw new Error('unexpected history replay');
      },
      sendTurn: async () => {
        sendTurnCalled = true;
        return never;
      },
    };
    const storage = {
      getChatMessage: () => undefined,
      getChatThreadSequence: () => 1,
      getChatCommandReceipt: () => undefined,
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      listPendingChatActivities: () => [],
      listChatThreads: () => [thread],
      getWorkspace: () => ({ id: workspaceId, path: '/workspace', availability: 'available' }),
      getSession: () => session,
      getProviderHistoryBinding: () => ({
        providerInstanceId,
        providerAccountId: null,
        nativeSessionId: 'native-thread',
        threadId,
        synchronizedAt: createdAt,
        activatedAt: createdAt,
        nativeUpdatedAt: null,
        lastSyncError: null,
      }),
      getTurnStatus: () => undefined,
      saveSession: () => undefined,
      acceptChatTurnCommand: ({
        commandId,
        message,
      }: {
        commandId: string;
        message: ChatMessage;
      }) => {
        acceptedCommands += 1;
        thread = ChatThreadSchema.parse({
          ...thread,
          status: 'running',
          configurationLocked: true,
          messageCount: 1,
          nextOrdinal: 1,
          draft: '',
          draftRevision: thread.draftRevision + 1,
          updatedAt: message.createdAt,
        });
        return {
          receipt: { commandId, threadId, sequence: 1, acceptedAt: message.createdAt },
          thread,
          replayed: false,
        };
      },
    };
    const providers = {
      get: () => adapter,
      list: () => [
        {
          instanceId: providerInstanceId,
          status: catalogReady ? 'ready' : 'error',
          modelsStale: !catalogReady,
          models: [
            { id: 'gpt-5.6', name: 'GPT-5.6', availability: 'available', reasoningEfforts: [] },
          ],
        },
      ],
    };
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-command-acceptance'),
    );
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    const input = {
      commandId: 'command-acceptance' as never,
      threadId,
      messageId: 'message-command-acceptance' as never,
      content: 'hello',
      createdAt,
    };
    await expect(manager.send(input)).rejects.toMatchObject({ code: 'PROVIDER_NOT_READY' });
    expect(acceptedCommands).toBe(0);
    catalogReady = true;
    const result = await manager.send(input);
    for (let index = 0; index < 10 && !sendTurnCalled; index += 1) await Promise.resolve();

    expect(String(result.commandId)).toBe('command-acceptance');
    expect(result.sequence).toBe(1);
    for (let i = 0; i < 30 && !sendTurnCalled; i++) await Promise.resolve();
    expect(sendTurnCalled).toBe(true);
    expect(historyReads).toBe(0);
    manager.close();
    eventBus.close();
  });
});

describe('Chat session ownership', () => {
  test('inspects a persisted native session without acquiring its writer', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-session-inspection');
    const threadId = ThreadIdSchema.parse('thread-session-inspection');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Persisted',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const session = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'codex',
      status: 'interrupted',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
      createdAt,
      updatedAt: createdAt,
    });
    let recoveries = 0;
    const adapter = {
      hasSession: () => false,
      inspectSessionAccess: async () => ({ status: 'occupied' as const, checkedAt: createdAt }),
      recoverSession: async () => {
        recoveries += 1;
        return session;
      },
    };
    const storage = {
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      listPendingChatActivities: () => [],
      getSession: () => session,
    };
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-session-inspection'),
    );
    const manager = new ChatManager(
      storage as never,
      { get: () => adapter, accountExists: () => true } as never,
      eventBus,
    );

    expect(await manager.inspectSessionAccess(threadId)).toEqual({
      status: 'occupied',
      checkedAt: createdAt,
    });
    expect(recoveries).toBe(0);
    manager.close();
    eventBus.close();
  });

  test('discovers Composer resources without acquiring a conversation writer', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-session-resources');
    const threadId = ThreadIdSchema.parse('thread-session-resources');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Resources',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const nativeSkill = {
      kind: 'skill' as const,
      name: 'beui',
      description: 'Native UI skill',
      execution: 'native' as const,
      invocation: 'beui',
    };
    let starts = 0;
    const adapter = {
      kind: 'codex' as const,
      hasSession: () => false,
      discoverResources: async () => [
        { name: 'code-review', description: 'Review changes', aliases: ['review', null, ''] },
        { name: 'simplify', description: 'Review changed code for simplification' },
        nativeSkill,
        {
          kind: 'command',
          name: 'review',
          description: 'Custom command',
          source: 'command',
          argumentHint: '<target>',
        },
      ],
      startSession: async () => {
        starts += 1;
        throw new Error('unexpected writer acquisition');
      },
    };
    const storage = {
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      listPendingChatActivities: () => [],
      getWorkspace: () => ({ id: workspaceId, path: '/workspace', availability: 'available' }),
    };
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-session-resources'),
    );
    let discoveryEnabled = true;
    const manager = new ChatManager(
      storage as never,
      {
        get: () => (discoveryEnabled ? adapter : { ...adapter, discoverResources: undefined }),
        listComposerSkills: async (
          _adapter: unknown,
          _cwd: string,
          nativeSkills: unknown[] = [],
        ) => [
          {
            kind: 'skill' as const,
            name: 'review',
            description: 'Review changes',
            scope: 'project' as const,
            execution: 'file' as const,
            invocation: 'review',
          },
          ...nativeSkills,
        ],
      } as never,
      eventBus,
    );

    expect(await manager.action(threadId, { action: 'resources' })).toEqual({
      action: 'resources',
      resources: [
        {
          kind: 'skill',
          name: 'review',
          description: 'Review changes',
          scope: 'project',
          execution: 'file',
          invocation: 'review',
        },
        nativeSkill,
        {
          kind: 'command',
          name: 'code-review',
          description: 'Review changes',
          aliases: ['review'],
        },
        {
          kind: 'command',
          name: 'simplify',
          description: 'Review changed code for simplification',
        },
        {
          kind: 'command',
          name: 'review',
          description: 'Custom command',
          source: 'command',
          argumentHint: '<target>',
        },
      ],
    });
    expect(starts).toBe(0);
    discoveryEnabled = false;
    expect(await manager.action(threadId, { action: 'resources' })).toMatchObject({
      action: 'resources',
      resources: [{ kind: 'skill', name: 'review' }],
    });
    manager.close();
    eventBus.close();
  });

  test('recovers an activated Provider session by cursor without replaying native history', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-session-resume');
    const threadId = ThreadIdSchema.parse('thread-session-resume');
    const providerInstanceId = ProviderInstanceIdSchema.parse('pi');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Local conversation',
      providerInstanceId,
      modelId: 'pi-model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 2,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let session = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'pi',
      status: 'interrupted',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      resumeCursor: {
        provider: 'pi',
        sessionId: 'native-session',
        sessionFile: '/workspace/native-session.jsonl',
      },
      createdAt,
      updatedAt: createdAt,
    });
    let historyReads = 0;
    let recoveries = 0;
    const adapter = {
      kind: 'pi' as const,
      hasSession: () => false,
      listHistory: async () => {
        historyReads += 1;
        return [];
      },
      readHistory: async () => {
        historyReads += 1;
        throw new Error('unexpected history replay');
      },
      recoverSession: async () => {
        recoveries += 1;
        return { ...session, status: 'ready' as const };
      },
    };
    const storage = {
      getSession: () => session,
      saveSession: (next: ProviderSession) => {
        session = next;
      },
      getProviderHistoryBinding: () => ({
        providerInstanceId,
        providerAccountId: null,
        nativeSessionId: 'native-session',
        threadId,
        synchronizedAt: createdAt,
        activatedAt: createdAt,
        nativeUpdatedAt: null,
        lastSyncError: null,
      }),
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-session-resume'));
    const manager = new ChatManager(storage as never, { get: () => adapter } as never, eventBus);

    const recovered = await (
      manager as unknown as {
        ensureProviderSession(
          value: ChatThread,
          cwd: string,
          selection: ProviderSession['modelSelection'],
        ): Promise<ProviderSession>;
      }
    ).ensureProviderSession(thread, '/workspace', {
      instanceId: providerInstanceId,
      model: 'pi-model',
      options: {},
    });

    expect(recovered.status).toBe('ready');
    expect(recoveries).toBe(1);
    expect(historyReads).toBe(0);
    manager.close();
    eventBus.close();
  });
});

describe('Chat defaults', () => {
  test('applies the application model and effort when creating a new Chat', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-default-chat');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const currentSession = WorkspaceSessionSchema.parse({
      ...createWorkspaceSession(workspaceId),
      updatedAt: createdAt,
    });
    let savedThread: ChatThread | undefined;
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getWorkspace: () => ({ availability: 'available' }),
      createChatThreadWithWorkspaceSession: (thread: ChatThread) => {
        savedThread = thread;
      },
    };
    const providers = {
      resolveDefaultChatSelection: () => ({
        instanceId: ProviderInstanceIdSchema.parse('codex'),
        model: 'gpt-5.6',
        options: { reasoningEffort: 'high' },
      }),
      list: () => [
        {
          instanceId: ProviderInstanceIdSchema.parse('codex'),
          supportsPlan: true,
          runtimeModes: ['codex-default', 'codex-full-access'],
          defaultRuntimeMode: 'codex-default',
        },
      ],
    };
    const sessions = {
      getWorkspace: () => currentSession,
      adoptPersistedWorkspace: () => undefined,
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-default-chat'));
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    const result = manager.createTab(
      {
        workspaceId,
        tabId: 'tab-default-chat',
        targetGroupId: currentSession.focusedGroupId,
        openMode: 'preview',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
      },
      sessions as never,
    );

    expect(result.snapshot.thread).toMatchObject({
      providerInstanceId: 'codex',
      modelId: 'gpt-5.6',
      modelOptions: { reasoningEffort: 'high' },
    });
    expect(savedThread).toEqual(result.snapshot.thread);
    expect(result.workspaceSession.tabGroups[0]?.previewTabId).toBe('tab-default-chat');
    manager.close();
    eventBus.close();
  });
});

describe('empty Chat Workspace moves', () => {
  test('preserves text and images while rejecting Workspace-bound draft context', async () => {
    const sourceWorkspaceId = WorkspaceIdSchema.parse('workspace-move-source');
    const targetWorkspaceId = WorkspaceIdSchema.parse('workspace-move-target');
    const threadId = ThreadIdSchema.parse('thread-move-empty');
    const now = new Date(0).toISOString();
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId: sourceWorkspaceId,
      title: 'New Chat',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: 'Change the world',
      draftDocument: {
        version: 1,
        contexts: [
          {
            id: '00000000-0000-4000-8000-000000000001',
            kind: 'file',
            label: 'old.ts',
            text: 'old',
          },
        ],
        images: [
          {
            id: '00000000-0000-4000-8000-000000000002',
            name: 'idea.png',
            mimeType: 'image/png',
            sizeBytes: 12,
          },
        ],
      },
      createdAt: now,
      updatedAt: now,
    });
    const tab = {
      id: 'tab-move-empty',
      kind: 'chat' as const,
      title: thread.title,
      status: 'ready' as const,
      workspaceId: sourceWorkspaceId,
      threadId,
      createdAt: now,
    };
    let sourceSession = insertWorkspacePreviewTab(createWorkspaceSession(sourceWorkspaceId), tab);
    let targetSession = createWorkspaceSession(targetWorkspaceId);
    const storage = {
      getChatThreadSequence: () => 1,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      listPendingChatActivities: () => [],
      getSession: () => undefined,
      getWorkspace: (workspaceId: typeof sourceWorkspaceId) => ({
        id: workspaceId,
        path: `/tmp/${workspaceId}`,
        availability: 'available',
      }),
      moveEmptyChatThreadWithWorkspaceSessions: (
        nextThread: ChatThread,
        nextSource: typeof sourceSession,
        nextTarget: typeof targetSession,
      ) => {
        thread = nextThread;
        sourceSession = nextSource;
        targetSession = nextTarget;
      },
    };
    const sessions = {
      getWorkspace: (workspaceId: typeof sourceWorkspaceId) =>
        workspaceId === sourceWorkspaceId ? sourceSession : targetSession,
      adoptPersistedWorkspace: (session: typeof sourceSession) => {
        if (session.workspaceId === sourceWorkspaceId) sourceSession = session;
        else targetSession = session;
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-move-empty'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);
    const input = {
      threadId,
      tabId: tab.id,
      targetWorkspaceId,
      targetGroupId: targetSession.focusedGroupId,
    };

    await expect(manager.moveEmptyTab(input, sessions as never)).rejects.toThrow(
      'Remove Workspace context',
    );
    thread = ChatThreadSchema.parse({
      ...thread,
      draftDocument: { ...thread.draftDocument!, contexts: [] },
    });
    const result = await manager.moveEmptyTab(input, sessions as never);

    expect(result.snapshot.thread).toMatchObject({
      workspaceId: targetWorkspaceId,
      draft: 'Change the world',
    });
    expect(result.snapshot.thread.draftDocument?.images[0]?.name).toBe('idea.png');
    expect(result.sourceWorkspaceSession.tabs).toHaveLength(0);
    expect(result.targetWorkspaceSession.tabs[0]).toMatchObject({
      id: tab.id,
      workspaceId: targetWorkspaceId,
      threadId,
    });
    expect(result.targetWorkspaceSession.tabGroups[0]?.previewTabId).toBe(tab.id);
    manager.close();
    eventBus.close();
  });
});

describe('Chat Plan dismissal', () => {
  test('persists dismissal through the Runtime action and removes the active Plan', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-plan-dismiss');
    const threadId = ThreadIdSchema.parse('thread-plan-dismiss');
    const now = new Date(0).toISOString();
    const plan = ChatMessageSchema.parse({
      id: 'plan-message',
      threadId,
      role: 'assistant',
      stream: 'assistant',
      content: '# Plan',
      proposedPlan: true,
      status: 'done',
      ordinal: 1,
      createdAt: now,
      updatedAt: now,
    });
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Plan',
      providerInstanceId: 'codex',
      modelId: 'gpt-5',
      runtimeMode: 'provider-default',
      interactionMode: 'plan',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt: now,
      updatedAt: now,
    });
    const storage = {
      dismissChatPlanRequest: () => {
        thread = { ...thread, pendingPlanRequest: undefined, dismissedPlanMessageIds: [plan.id] };
        return thread;
      },
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [plan], activities: [] }),
      getChatPlan: () => (thread.dismissedPlanMessageIds?.includes(plan.id) ? undefined : plan),
      saveChatThread: (next: ChatThread) => {
        thread = ChatThreadSchema.parse(next);
        return thread;
      },
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getSession: () => undefined,
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-plan-dismiss'));
    const manager = new ChatManager(storage as never, {} as never, bus);

    const result = await manager.action(threadId, { action: 'plan.dismiss', messageId: plan.id });

    expect(result).toEqual({ action: 'plan.dismiss', sequence: 1 });
    expect(thread.dismissedPlanMessageIds).toEqual([plan.id]);
    expect(manager.get(threadId).activePlan).toBeUndefined();
    manager.close();
    bus.close();
  });
});

describe('Chat Plan implementation', () => {
  function buildHarness(input: {
    sourceThreadId: ThreadId;
    targetThreadId: ThreadId;
    workspaceId: ReturnType<typeof WorkspaceIdSchema.parse>;
  }) {
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const plan = ChatMessageSchema.parse({
      id: 'plan-message',
      threadId: input.sourceThreadId,
      role: 'assistant',
      stream: 'assistant',
      content: '# Plan\n\nDo the thing.',
      proposedPlan: true,
      status: 'done',
      ordinal: 1,
      createdAt,
      updatedAt: createdAt,
    });
    const threads = new Map<ThreadId, ChatThread>();
    for (const threadId of [input.sourceThreadId, input.targetThreadId]) {
      threads.set(
        threadId,
        ChatThreadSchema.parse({
          id: threadId,
          workspaceId: input.workspaceId,
          title: 'Plan',
          pendingPlanRequest:
            threadId === input.sourceThreadId
              ? { id: 'request-plan', messageId: plan.id, turnId: 'plan-turn' }
              : undefined,
          providerInstanceId,
          modelId: 'gpt-5.6',
          runtimeMode: 'provider-default',
          interactionMode: 'default',
          messageCount: 1,
          nextOrdinal: 1,
          configurationLocked: false,
          status: 'idle',
          activeTurnId: null,
          draft: '',
          createdAt,
          updatedAt: createdAt,
        }),
      );
    }
    const session = ProviderSessionSchema.parse({
      threadId: input.targetThreadId,
      providerInstanceId,
      provider: 'codex',
      status: 'ready',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      createdAt,
      updatedAt: createdAt,
    });
    let sentInput: string | undefined;
    const never = new Promise<never>(() => undefined);
    const adapter = {
      kind: 'codex' as const,
      config: { instanceId: providerInstanceId, displayName: 'Codex' },
      hasSession: () => true,
      sendTurn: async (turn: { input: string }) => {
        sentInput = turn.input;
        return never;
      },
    };
    const storage = {
      getChatThreadSequence: () => 1,
      getChatCommandReceipt: () => undefined,
      getChatThread: (id: ThreadId) => threads.get(id),
      getChatMessage: (id: string) => (id === plan.id ? plan : undefined),
      getChatPlan: (threadId: ThreadId) => (threadId === input.sourceThreadId ? plan : undefined),
      getChatSnapshot: () => ({
        thread: threads.get(input.targetThreadId)!,
        messages: [],
        activities: [],
      }),
      listPendingChatActivities: () => [],
      listChatThreads: () => [...threads.values()],
      getWorkspace: () => ({
        id: input.workspaceId,
        path: '/workspace',
        availability: 'available',
      }),
      getSession: () => session,
      getProviderHistoryBinding: () => undefined,
      getTurnStatus: () => undefined,
      saveSession: () => undefined,
      acceptChatTurnCommand: ({
        commandId,
        message,
      }: {
        commandId: string;
        message: ChatMessage;
      }) => {
        const current = threads.get(input.targetThreadId)!;
        const next = ChatThreadSchema.parse({
          ...current,
          status: 'running',
          configurationLocked: true,
          messageCount: current.messageCount + 1,
          nextOrdinal: current.nextOrdinal + 1,
          draft: '',
          draftRevision: current.draftRevision + 1,
          updatedAt: message.createdAt,
        });
        threads.set(input.targetThreadId, next);
        return {
          receipt: {
            commandId,
            threadId: input.targetThreadId,
            sequence: 1,
            acceptedAt: message.createdAt,
          },
          thread: next,
          replayed: false,
        };
      },
    };
    const providers = {
      get: () => adapter,
      list: () => [
        {
          instanceId: providerInstanceId,
          status: 'ready',
          models: [
            { id: 'gpt-5.6', name: 'GPT-5.6', availability: 'available', reasoningEfforts: [] },
          ],
        },
      ],
    };
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse(`runtime-plan-implement-${input.targetThreadId}`),
    );
    const manager = new ChatManager(storage as never, providers as never, eventBus);
    return { manager, eventBus, plan, getSentInput: () => sentInput };
  }

  test('sends a short instruction when implementing the Plan in the Thread that proposed it', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-plan-implement-same');
    const threadId = ThreadIdSchema.parse('thread-plan-implement-same');
    const { manager, eventBus, plan, getSentInput } = buildHarness({
      sourceThreadId: threadId,
      targetThreadId: threadId,
      workspaceId,
    });

    await manager.send({
      commandId: 'command-plan-implement-same' as never,
      threadId,
      messageId: 'message-plan-implement-same' as never,
      content: `Implement the following plan:\n\n${plan.content}`,
      document: {
        version: 1,
        contexts: [],
        images: [],
        sourcePlan: { threadId, messageId: plan.id },
      },
      createdAt: '2026-01-01T00:01:00.000Z',
    });
    for (let index = 0; index < 10 && getSentInput() === undefined; index += 1)
      await Promise.resolve();

    expect(getSentInput()).toBe('Proceed with the plan above.');
    manager.close();
    eventBus.close();
  });

  test('restates the full Plan markdown when implementing it in a new Thread', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-plan-implement-new');
    const sourceThreadId = ThreadIdSchema.parse('thread-plan-implement-source');
    const targetThreadId = ThreadIdSchema.parse('thread-plan-implement-target');
    const { manager, eventBus, plan, getSentInput } = buildHarness({
      sourceThreadId,
      targetThreadId,
      workspaceId,
    });

    await manager.send({
      commandId: 'command-plan-implement-new' as never,
      threadId: targetThreadId,
      messageId: 'message-plan-implement-new' as never,
      content: `Implement the following plan:\n\n${plan.content}`,
      document: {
        version: 1,
        contexts: [],
        images: [],
        sourcePlan: { threadId: sourceThreadId, messageId: plan.id },
      },
      createdAt: '2026-01-01T00:01:00.000Z',
    });
    for (let index = 0; index < 10 && getSentInput() === undefined; index += 1)
      await Promise.resolve();

    expect(getSentInput()).toBe(`Implement the following plan:\n\n${plan.content}`);
    manager.close();
    eventBus.close();
  });
});

describe('Agent history import', () => {
  test('preserves the native model when live model discovery is unavailable', () => {
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-history-model'));
    let models: Array<{
      id: string;
      availability: 'available' | 'unavailable';
      isDefault: boolean;
    }> = [];
    const manager = new ChatManager(
      {} as never,
      {
        listSettings: () => [
          {
            config: { instanceId: 'codex' },
            snapshot: { status: 'error', models },
          },
        ],
        getApplicationSettings: () => ({
          defaultChatModel: {
            instanceId: 'codex',
            model: 'gpt-configured',
            options: { reasoningEffort: 'high' },
          },
        }),
      } as never,
      eventBus,
    );
    const resolve = (
      manager as unknown as {
        historyModelSelection(
          instanceId: string,
          nativeModel?: string,
        ): {
          instanceId: string;
          model: string;
          options: Record<string, unknown>;
        };
      }
    ).historyModelSelection.bind(manager);

    expect(resolve('codex', 'gpt-native')).toEqual({
      instanceId: 'codex',
      model: 'gpt-native',
      options: {},
    });
    expect(resolve('codex')).toEqual({
      instanceId: 'codex',
      model: 'gpt-configured',
      options: { reasoningEffort: 'high' },
    });
    models = [{ id: 'gpt-native', availability: 'unavailable', isDefault: true }];
    expect(() => resolve('codex', 'gpt-native')).toThrow('no usable fallback');

    manager.close();
    eventBus.close();
  });

  test('keeps Provider-injected agent hand-backs inside the preceding logical Turn', async () => {
    const threadId = ThreadIdSchema.parse('thread-agent-hand-back-history');
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-agent-hand-back-history'),
    );
    const manager = new ChatManager(
      {
        getProviderTurnIdByNativeTurn: () => undefined,
        getProviderHistoryProjection: () => undefined,
        getChatMessage: () => undefined,
        getChatThread: () => undefined,
      } as never,
      {} as never,
      eventBus,
    );
    const createdAt = '2026-01-01T00:00:00.000Z';
    const projected = await (
      manager as unknown as {
        projectProviderHistory(
          instanceId: string,
          providerAccountId: ProviderSession['providerAccountId'],
          nativeSessionId: string,
          targetThreadId: ThreadId,
          transcript: {
            resumeCursor: { provider: 'codex'; threadId: string };
            messages: Array<{
              key: string;
              nativeTurnId: string;
              sourceOrdinal: number;
              role: 'user' | 'assistant';
              source?: 'agent-notification';
              content: string;
              createdAt: string;
            }>;
            activities: Array<{
              key: string;
              nativeTurnId: string;
              sourceOrdinal: number;
              kind: 'status';
              title: string;
              status: 'resolved';
              createdAt: string;
            }>;
          },
        ): Promise<{
          messages: Array<{ value: ChatMessage }>;
          activities: Array<{ value: { turnId?: TurnId; logicalTurnId?: TurnId } }>;
        }>;
      }
    ).projectProviderHistory('codex', null, 'native-session', threadId, {
      resumeCursor: { provider: 'codex', threadId: 'native-session' },
      messages: [
        {
          key: 'root-user',
          nativeTurnId: 'native-root-turn',
          sourceOrdinal: 0,
          role: 'user',
          content: 'Inspect this project',
          createdAt,
        },
        {
          key: 'root-assistant',
          nativeTurnId: 'native-root-turn',
          sourceOrdinal: 1,
          role: 'assistant',
          content: 'Started an agent.',
          createdAt,
        },
        {
          key: 'agent-hand-back',
          nativeTurnId: 'native-continuation-turn',
          sourceOrdinal: 2,
          role: 'user',
          source: 'agent-notification',
          content: 'Agent finished.',
          createdAt,
        },
        {
          key: 'root-final',
          nativeTurnId: 'native-continuation-turn',
          sourceOrdinal: 4,
          role: 'assistant',
          content: 'Final response',
          createdAt,
        },
      ],
      activities: [
        {
          key: 'continuation-tool',
          nativeTurnId: 'native-continuation-turn',
          sourceOrdinal: 3,
          kind: 'status',
          title: 'Continued work',
          status: 'resolved',
          createdAt,
        },
      ],
    });

    const logicalTurnId = projected.messages[0]?.value.turnId;
    expect(logicalTurnId).toBeDefined();
    expect(projected.messages.map(({ value }) => value.turnId)).toEqual([
      logicalTurnId,
      logicalTurnId,
      logicalTurnId,
      logicalTurnId,
    ]);
    expect(projected.messages.map(({ value }) => value.logicalTurnId)).toEqual([
      logicalTurnId,
      logicalTurnId,
      logicalTurnId,
      logicalTurnId,
    ]);
    expect(projected.messages[2]?.value.source).toBe('agent-notification');
    expect(projected.activities[0]?.value).toMatchObject({
      turnId: logicalTurnId,
      logicalTurnId,
    });

    manager.close();
    eventBus.close();
  });

  test('settles the imported Thread while retaining a lazily recoverable native Session', async () => {
    const projectId = ProjectIdSchema.parse('project-history-import');
    const workspaceId = WorkspaceIdSchema.parse('workspace-history-import');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let activated = false;
    let importedThread: ChatThread | undefined;
    let importedSession: ProviderSession | undefined;
    let importedMessages: ChatMessage[] = [];
    let importedActivities: Array<{ ordinal: number; turnId?: TurnId }> = [];
    let transcriptVersion = 0;
    let durableSequence = 1;
    let importCount = 0;
    let historyReadBarrier: Promise<void> | undefined;
    let historyReadStarted = 0;
    let workspaceSession = WorkspaceSessionSchema.parse(createWorkspaceSession(workspaceId));
    const storage = {
      getChatThreadSequence: () => durableSequence,
      getWorkspace: () => ({
        id: workspaceId,
        projectId,
        path: '/tmp/history-import',
        availability: 'available',
      }),
      getProviderHistoryThread: () => importedThread?.id,
      getProviderTurnIdByNativeTurn: () => undefined,
      getProviderHistoryBinding: () =>
        importedThread
          ? {
              providerInstanceId,
              providerAccountId: null,
              nativeSessionId: 'native-history',
              threadId: importedThread.id,
              synchronizedAt: createdAt,
              activatedAt: activated ? createdAt : null,
              nativeUpdatedAt: createdAt,
              lastSyncError: null,
            }
          : undefined,
      getChatThread: () => importedThread,
      getSession: () => importedSession,
      getChatSnapshot: () =>
        importedThread
          ? {
              snapshotSequence: durableSequence,
              thread: importedThread,
              messages: importedMessages,
              activities: importedActivities,
            }
          : undefined,
      getChatPlan: () => undefined,
      listPendingChatActivities: () => [],
      importProviderHistory: (
        _instanceId: string,
        _nativeSessionId: string,
        thread: ChatThread,
        session: ProviderSession,
        messages: Array<{ value: ChatMessage }>,
        activities: Array<{ value: { ordinal: number; turnId?: TurnId } }>,
      ) => {
        importCount += 1;
        durableSequence += 1;
        importedMessages = messages.map(({ value }) => value);
        importedActivities = activities.map(({ value }) => value);
        const maxOrdinal = Math.max(
          -1,
          ...importedMessages.map(({ ordinal }) => ordinal),
          ...importedActivities.map(({ ordinal }) => ordinal),
        );
        importedThread = ChatThreadSchema.parse({
          ...thread,
          messageCount: importedMessages.length,
          nextOrdinal: maxOrdinal + 1,
        });
        importedSession = session;
        return importedThread;
      },
    };
    const snapshots = {
      getWorkspace: () => workspaceSession,
      updateWorkspace: (next: typeof workspaceSession) => {
        workspaceSession = next;
        return next;
      },
    };
    const adapter = {
      kind: 'codex' as const,
      config: { instanceId: providerInstanceId, displayName: 'Codex' },
      listHistory: async () => [
        {
          nativeSessionId: 'native-history',
          title: '🙂'.repeat(100),
          createdAt,
          updatedAt: createdAt,
          messageCount: 2,
          modelId: 'retired-model',
        },
      ],
      readHistory: async () => {
        historyReadStarted += 1;
        await historyReadBarrier;
        return {
          session: {
            nativeSessionId: 'native-history',
            title: '🙂'.repeat(100),
            createdAt,
            updatedAt: createdAt,
            messageCount: 5,
            modelId: 'retired-model',
          },
          resumeCursor: { provider: 'codex' as const, threadId: 'native-history' },
          messages: [
            {
              key: 'message-1',
              nativeTurnId: 'native-turn-1',
              sourceOrdinal: 0,
              role: 'user' as const,
              content: 'Continue this work',
              localImages: [
                { name: 'photo.png', path: '/tmp/photo.png' },
                { name: 'missing.png', path: '/tmp/missing.png' },
              ],
              createdAt,
            },
            {
              key: 'reasoning-1',
              nativeTurnId: 'native-turn-1',
              sourceOrdinal: 1,
              role: 'assistant' as const,
              stream: 'reasoning' as const,
              content: 'Private reasoning',
              createdAt,
            },
            {
              key: 'message-2',
              nativeTurnId: 'native-turn-1',
              sourceOrdinal: 3,
              role: 'assistant' as const,
              content: `Done ${'🙂'.repeat(1_100)}`,
              createdAt,
            },
            {
              key: 'plan-1',
              nativeTurnId: 'native-turn-1',
              sourceOrdinal: 4,
              role: 'assistant' as const,
              proposedPlan: true,
              content: '# Proposed work',
              createdAt,
            },
            {
              key: 'message-3',
              nativeTurnId: 'native-turn-2',
              sourceOrdinal: 5,
              role: 'user' as const,
              content: '   ',
              createdAt,
            },
            ...(transcriptVersion > 0
              ? [
                  {
                    key: 'message-4',
                    nativeTurnId: 'native-turn-2',
                    sourceOrdinal: 6,
                    role: 'assistant' as const,
                    content: 'External Provider response',
                    createdAt,
                  },
                ]
              : []),
          ],
          activities: [
            {
              key: 'activity-1',
              nativeTurnId: 'native-turn-1',
              sourceOrdinal: 2,
              kind: 'tool' as const,
              title: 'Read',
              status: 'done' as const,
              createdAt,
            },
          ],
        };
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-history-import'));
    const manager = new ChatManager(
      storage as never,
      {
        get: () => adapter,
        list: () => [
          {
            instanceId: providerInstanceId,
            supportsPlan: true,
            runtimeModes: ['codex-default', 'codex-full-access'],
            defaultRuntimeMode: 'codex-default',
          },
        ],
        listSettings: () => [
          {
            config: adapter.config,
            snapshot: {
              models: [
                { id: 'retired-model', isDefault: false, availability: 'unavailable' },
                { id: 'current-model', isDefault: true, availability: 'available' },
              ],
            },
          },
        ],
      } as never,
      eventBus,
      {
        importHistoryImage: async (_threadId: string, name: string) => {
          if (name === 'missing.png') throw new Error('Missing file');
          return {
            id: '00000000-0000-4000-8000-000000000001',
            name,
            mimeType: 'image/png',
            sizeBytes: 68,
          };
        },
      } as never,
    );
    let historyInvalidated = false;
    eventBus.on(({ event }) => {
      if (event.type === 'chat.updated' && event.invalidate) historyInvalidated = true;
    });

    const preview = await manager.previewProviderHistory({
      workspaceId,
      providerInstanceId,
      sessionKey: Buffer.from(JSON.stringify({ id: 'native-history' })).toString('base64url'),
    });
    expect(preview.firstPrompt?.content).toBe('Continue this work');
    expect(preview.recentMessages.map(({ role }) => role)).toEqual([
      'user',
      'assistant',
      'assistant',
    ]);
    expect(preview.recentMessages[1]?.content.length).toBe(1_999);
    expect(preview.recentMessages[1]?.content.endsWith('\ud83d')).toBe(false);
    expect(preview.messageCount).toBe(5);
    expect(preview.modelId).toBe('retired-model');

    const result = await manager.importProviderHistory(
      {
        workspaceId,
        providerInstanceId,
        sessionKey: Buffer.from(JSON.stringify({ id: 'native-history' })).toString('base64url'),
        tabId: 'history-tab',
        targetGroupId: workspaceSession.focusedGroupId,
      },
      snapshots as never,
    );

    expect(result.snapshot.thread.pendingPlanRequest).toBeUndefined();
    expect(result.snapshot.activePlan).toBeUndefined();
    expect(result.snapshot.thread.status).toBe('idle');
    expect(result.snapshot.thread.activeTurnId).toBeNull();
    expect(result.snapshot.thread.title.length).toBe(160);
    expect(result.snapshot.thread.title.endsWith('\ud83d')).toBe(false);
    expect(result.snapshot.thread.modelId).toBe('current-model');
    expect(importedMessages.map(({ ordinal }) => ordinal)).toEqual([0, 1, 3, 4, 5]);
    expect(importedMessages[3]).toEqual(
      expect.objectContaining({
        proposedPlan: true,
        interactionMode: 'plan',
        content: '# Proposed work',
      }),
    );
    expect(importedMessages[0]?.document?.images).toEqual([
      expect.objectContaining({ name: 'photo.png', mimeType: 'image/png' }),
    ]);
    expect(importedActivities.map(({ ordinal }) => ordinal)).toEqual([2]);
    expect(importedMessages.slice(0, 3).map(({ turnId }) => turnId)).toEqual([
      importedMessages[0]!.turnId,
      importedMessages[0]!.turnId,
      importedMessages[0]!.turnId,
    ]);
    expect(importedActivities[0]?.turnId).toBe(importedMessages[0]?.turnId);
    expect(result.snapshot.thread.nextOrdinal).toBe(6);
    expect(importedSession?.status).toBe('interrupted');
    expect(historyInvalidated).toBe(true);

    const restoreInput = {
      workspaceId,
      providerInstanceId,
      sessionKey: Buffer.from(JSON.stringify({ id: 'native-history' })).toString('base64url'),
      tabId: 'history-tab',
      targetGroupId: workspaceSession.focusedGroupId,
    };
    const restored = await manager.importProviderHistory(restoreInput, snapshots as never);
    expect(restored.snapshot.thread.id).toBe(result.snapshot.thread.id);
    expect(restored.snapshot.thread.pendingPlanRequest).toBeUndefined();
    expect(restored.snapshot.activePlan).toBeUndefined();

    transcriptVersion = 1;
    const barrier = Promise.withResolvers<void>();
    historyReadBarrier = barrier.promise;
    const synchronization = (
      manager as unknown as {
        synchronizeImportedProviderHistory(
          id: ThreadId,
          required: boolean,
          allowPendingTurn?: boolean,
        ): Promise<unknown>;
      }
    ).synchronizeImportedProviderHistory(importedThread!.id, true);
    while (historyReadStarted < 4) await Promise.resolve();
    importedThread = ChatThreadSchema.parse({
      ...importedThread!,
      title: 'Chosen title',
      manualTitle: true,
      usage: { usedTokens: 10 },
      updatedAt: importedThread!.updatedAt,
    });
    durableSequence += 1;
    barrier.resolve();
    await expect(synchronization).rejects.toThrow('conversation changed');

    expect(importCount).toBe(2);
    expect(importedThread).toMatchObject({
      title: 'Chosen title',
      manualTitle: true,
      usage: { usedTokens: 10 },
    });

    activated = true;
    const request = {
      id: 'local-plan-request',
      messageId: ChatMessageIdSchema.parse('local-plan'),
      turnId: TurnIdSchema.parse('local-plan-turn'),
    };
    importedThread = { ...importedThread!, pendingPlanRequest: request };
    const activatedRestore = await manager.importProviderHistory(restoreInput, snapshots as never);
    expect(activatedRestore.snapshot.thread.pendingPlanRequest).toEqual(request);
    expect(importCount).toBe(2);

    manager.close();
    eventBus.close();
  });
});

describe('Chat Sidebar summaries', () => {
  test('lists open Chat Tabs and prioritizes pending permission activity', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-sidebar-chat');
    const threadId = ThreadIdSchema.parse('thread-sidebar-chat');
    const turnId = TurnIdSchema.parse('turn-sidebar-chat');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Thread title',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const workspace = createWorkspaceSession(workspaceId);
    workspace.tabs = [
      {
        id: 'chat-tab',
        kind: 'chat',
        title: 'Review changes',
        status: 'ready',
        workspaceId,
        threadId,
        createdAt,
      },
    ];
    const storage = {
      getChatThread: () => thread,
      listChatThreads: () => [thread],
      getSession: () => undefined,
      getLatestChatUserMessageAt: () => undefined,
      getLatestChatAssistantResponseAt: () => createdAt,
      getChatThreadSequence: () => 3,
      hasCompletedChatPlan: () => false,
      listPendingChatActivities: () => [
        ChatActivitySchema.parse({
          id: 'approval',
          threadId,
          turnId,
          kind: 'approval',
          eventType: 'approval.requested',
          status: 'pending',
          title: 'Permission required',
          payload: {},
          createdAt,
          updatedAt: createdAt,
        }),
      ],
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-sidebar-chat'));
    const manager = new ChatManager(
      storage as never,
      { listSettings: () => [] } as never,
      eventBus,
    );

    expect(manager.listAgentSummaries([workspace])).toEqual([
      {
        kind: 'chat',
        sortAt: createdAt,
        canArchive: false,
        workspaceId,
        tabId: 'chat-tab',
        threadId,
        title: 'Thread title',
        modelId: null,
        providerKind: null,
        providerInstanceId: null,
        activity: 'waiting-permission',
        sequence: 3,
        createdAt,
        executionLive: false,
        updatedAt: createdAt,
        lastResponseAt: createdAt,
        completionId: null,
      },
    ]);
    workspace.tabs = [];
    expect(manager.listAgentSummaries([workspace])[0]).toMatchObject({
      threadId,
      tabId: null,
      title: 'Thread title',
      activity: 'waiting-permission',
    });
    thread.messageCount = 0;
    expect(manager.listAgentSummaries([workspace])).toEqual([]);
    manager.close();
    eventBus.close();
  });

  test('projects completed Plan Chats with provider identity and a stable completion receipt', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-sidebar-plan');
    const threadId = ThreadIdSchema.parse('thread-sidebar-plan');
    const turnId = TurnIdSchema.parse('turn-sidebar-plan');
    const providerInstanceId = ProviderInstanceIdSchema.parse('claude-work');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const completedAt = '2026-01-01T00:02:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Plan',
      pendingPlanRequest: { id: 'sidebar-plan-request', messageId: 'sidebar-plan-message', turnId },
      providerInstanceId,
      modelId: 'claude-sonnet',
      runtimeMode: 'provider-default',
      interactionMode: 'plan',
      messageCount: 2,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      latestTurn: {
        turnId,
        state: 'done',
        requestedAt: createdAt,
        startedAt: createdAt,
        completedAt,
        assistantMessageId: `${turnId}:assistant`,
      },
      draft: '',
      createdAt,
      updatedAt: completedAt,
    });
    const workspace = createWorkspaceSession(workspaceId);
    workspace.tabs = [
      {
        id: 'chat-plan',
        kind: 'chat',
        title: 'Plan',
        status: 'ready',
        workspaceId,
        threadId,
        createdAt,
      },
    ];
    const storage = {
      getChatThreadSequence: () => 4,
      getChatThread: () => thread,
      listChatThreads: () => [thread],
      getSession: () => undefined,
      getLatestChatUserMessageAt: () => undefined,
      getLatestChatAssistantResponseAt: () => createdAt,
      hasCompletedChatPlan: () => true,
      listPendingChatActivities: () => [],
    };
    const providers = {
      listSettings: () => [{ config: { instanceId: providerInstanceId, kind: 'claude' } }],
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-sidebar-plan'));
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    expect(manager.listAgentSummaries([workspace])).toEqual([
      expect.objectContaining({
        kind: 'chat',
        title: 'Plan',
        providerKind: 'claude',
        providerInstanceId,
        activity: 'plan-ready',
        completionId: null,
        lastResponseAt: createdAt,
      }),
    ]);
    manager.close();
    eventBus.close();
  });
});

describe('Chat configuration', () => {
  test('preserves stale model options for mode-only updates and rejects an explicit unsupported effort', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-chat-configuration');
    const threadId = ThreadIdSchema.parse('thread-chat-configuration');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Configured Chat',
      providerInstanceId,
      modelId: 'gpt-5.6',
      modelOptions: { serviceTier: 'fast', reasoningEffort: 'ultra' },
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let providerListCalls = 0;
    let catalogReady = true;
    let supportsAutoAcceptPermissions = true;
    const storage = {
      listPendingChatActivities: () => [],
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      updateChatThreadConfiguration: (_threadId: ThreadId, patch: Partial<ChatThread>) => {
        thread = ChatThreadSchema.parse({ ...thread, ...patch });
        return thread;
      },
      getChatThreadSequence: () => 1,
    };
    const providers = {
      list: () => {
        providerListCalls += 1;
        return [
          {
            instanceId: providerInstanceId,
            status: catalogReady ? 'ready' : 'error',
            modelsStale: !catalogReady,
            supportsPlan: true,
            supportsAutoAcceptPermissions,
            runtimeModes: ['codex-default', 'codex-full-access'],
            defaultRuntimeMode: 'codex-default',
            models: [
              {
                id: 'gpt-5.6',
                name: 'GPT-5.6',
                isDefault: true,
                reasoningEfforts: ['low'],
                serviceTiers: [],
                availability: 'available',
              },
            ],
          },
        ];
      },
    };
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-chat-configuration'),
    );
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    manager.updateConfiguration({
      threadId,
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'codex-full-access',
    });
    manager.updateConfiguration({
      threadId,
      providerInstanceId,
      modelId: 'gpt-5.6',
      modelOptions: { reasoningEffort: 'ultra', serviceTier: 'fast' },
      interactionMode: 'plan',
      autoAcceptPermissions: true,
    });

    expect(thread.runtimeMode).toBe('codex-full-access');
    expect(thread.interactionMode).toBe('plan');
    expect(thread.autoAcceptPermissions).toBe(true);
    expect(thread.modelOptions).toEqual({ serviceTier: 'fast', reasoningEffort: 'ultra' });
    expect(providerListCalls).toBe(2);
    expect(() =>
      manager.updateConfiguration({
        threadId,
        providerInstanceId,
        modelId: 'gpt-5.6',
        modelOptions: { serviceTier: 'fast', reasoningEffort: 'max' },
      }),
    ).toThrow('Reasoning effort max is unavailable');
    expect(providerListCalls).toBe(3);
    supportsAutoAcceptPermissions = false;
    manager.updateConfiguration({
      threadId,
      providerInstanceId,
      modelId: 'gpt-5.6',
      autoAcceptPermissions: true,
    });
    expect(thread.autoAcceptPermissions).toBe(false);
    catalogReady = false;
    expect(() =>
      (manager as any).resolveModelSelection(providerInstanceId, 'gpt-5.6', {}, false, true),
    ).toThrow('has not completed a live model check');
    manager.close();
    eventBus.close();
  });
});

describe('Chat activity detail bounds', () => {
  test('keeps exact limits and reserves room for the truncation marker', () => {
    const exact = formatBoundedActivityDetail({
      value: 'x'.repeat(CHAT_ACTIVITY_DETAIL_MAX_LENGTH - 17),
    });
    expect(exact?.length).toBe(CHAT_ACTIVITY_DETAIL_MAX_LENGTH);
    expect(exact?.endsWith('\n…')).toBe(false);

    const detail = formatBoundedActivityDetail({
      value: `🙂${'x'.repeat(CHAT_ACTIVITY_DETAIL_MAX_LENGTH)}`,
    });
    expect(detail?.length).toBe(CHAT_ACTIVITY_DETAIL_MAX_LENGTH);
    expect(detail?.endsWith('\n…')).toBe(true);
    expect(() => ChatActivitySchema.shape.detail.unwrap().parse(detail)).not.toThrow();
  });
});

describe('Chat snapshot pagination', () => {
  test('uses the latest bounded page for default reads and draft mutations', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-pagination');
    const threadId = ThreadIdSchema.parse('thread-pagination');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Pagination',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 100,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const pages: Array<{ turnLimit?: number; beforeCursor?: string } | undefined> = [];
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getChatSnapshot: (
        _threadId: ThreadId,
        page?: { turnLimit?: number; beforeCursor?: string },
      ) => {
        pages.push(page);
        return {
          thread,
          messages: [],
          activities: [],
          page: { beforeCursor: null, hasMore: false },
        };
      },
      updateChatDraft: (_threadId: ThreadId, _expectedDraftRevision: number, draft: string) => {
        thread = ChatThreadSchema.parse({
          ...thread,
          draft,
          draftRevision: thread.draftRevision + 1,
        });
        return thread;
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-pagination'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);

    manager.get(threadId);
    manager.updateDraft({ threadId, draft: 'unsent text', expectedDraftRevision: 0 });

    expect(pages).toEqual([{ turnLimit: 25 }, { turnLimit: 25 }]);
    manager.close();
    eventBus.close();
  });

  test('preserves an explicit history cursor', () => {
    const threadId = ThreadIdSchema.parse('thread-history-page');
    const pages: Array<{ turnLimit?: number; beforeCursor?: string } | undefined> = [];
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getChatSnapshot: (
        _threadId: ThreadId,
        page?: { turnLimit?: number; beforeCursor?: string },
      ) => {
        pages.push(page);
        return { thread: {} };
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-history-page'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);

    expect(() => manager.get(threadId, { turnLimit: 10, beforeCursor: '42' })).not.toThrow();
    expect(pages).toEqual([{ turnLimit: 10, beforeCursor: '42' }]);
    manager.close();
    eventBus.close();
  });
});

describe('Chat Provider tool patches', () => {
  test('normalizes Workspace-contained absolute paths and rejects paths outside the Workspace', () => {
    expect(
      normalizeProviderChangedFilePath('/workspace/project', '/workspace/project/src/app.ts'),
    ).toBe('src/app.ts');
    expect(
      normalizeProviderChangedFilePath('/workspace/project', '/workspace/other/secret.ts'),
    ).toBeNull();
    expect(
      normalizeProviderChangedFilePath(
        'C:\\workspace\\project',
        'C:\\workspace\\project\\src\\app.ts',
      ),
    ).toBe('src/app.ts');
  });

  test('reads valid provider patches from tool activity records', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-file-summary');
    const threadId = ThreadIdSchema.parse('thread-file-summary');
    const turnId = TurnIdSchema.parse('turn-file-summary');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'File summary',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const outsideActivity = ChatActivitySchema.parse({
      id: 'outside-file-change',
      threadId,
      turnId,
      ordinal: 0,
      kind: 'tool',
      eventType: 'item.completed',
      status: 'done',
      title: 'Edit file',
      payload: {
        toolName: 'edit',
        itemType: 'file-change',
        action: 'edit',
        status: 'completed',
        changedFiles: ['/outside/secret.ts'],
      },
      createdAt,
      updatedAt: createdAt,
    });
    const workspaceActivity = ChatActivitySchema.parse({
      ...outsideActivity,
      id: 'workspace-file-change',
      payload: {
        ...outsideActivity.payload,
        changedFiles: ['/workspace/project/src/app.ts', '/outside/secret.ts'],
        data: {
          item: {
            changes: [{ path: '/workspace/project/src/app.ts', diff: '@@ -1 +1 @@\n-old\n+new' }],
          },
        },
      },
    });
    const followupActivity = ChatActivitySchema.parse({
      ...workspaceActivity,
      id: 'workspace-file-change-followup',
      ordinal: 1,
      payload: {
        ...workspaceActivity.payload,
        changedFiles: ['/workspace/project/src/app.ts'],
        data: {
          item: {
            changes: [
              {
                path: '/workspace/project/src/app.ts',
                diff: '@@ -4 +4,2 @@\n-old followup\n+new followup\n+another line',
              },
            ],
          },
        },
      },
    });
    let activities = [outsideActivity];
    const storage = {
      getChatThreadSequence: () => 1,
      getWorkspace: () => ({ path: '/workspace/project' }),
      getChatThread: () => thread,
      getChatActivity: (activityId: string) => activities.find(({ id }) => id === activityId),
      listChatTurnActivities: (_threadId: string, requestedTurnId: string) =>
        activities.filter((activity) => activity.turnId === requestedTurnId),
      getChatSnapshot: () => ({ thread, messages: [], activities }),
      listPendingChatActivities: () => [],
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-file-summary'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);
    activities = [workspaceActivity];
    expect(
      manager.activityDiff(workspaceId, {
        kind: 'chat-activity',
        threadId,
        activityId: workspaceActivity.id,
        path: 'src/app.ts',
      }),
    ).toMatchObject({ state: 'patch', patch: '@@ -1 +1 @@\n-old\n+new' });
    activities = [workspaceActivity, followupActivity];
    expect(
      manager.activityDiff(workspaceId, {
        kind: 'chat-activity',
        threadId,
        activityId: workspaceActivity.id,
        path: 'src/app.ts',
      }),
    ).toMatchObject({
      state: 'patch',
      patch: '@@ -1 +1 @@\n-old\n+new',
    });

    manager.close();
    eventBus.close();
  });
});

describe('Chat provider projections', () => {
  test('preserves content and tool order while updating one logical tool row', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-projection');
    const threadId = ThreadIdSchema.parse('thread-projection');
    const turnId = TurnIdSchema.parse('turn-projection');
    const providerInstanceId = ProviderInstanceIdSchema.parse('pi');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Projection',
      providerInstanceId,
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const messages = new Map<string, ChatMessage>();
    const activities = new Map<string, ReturnType<typeof ChatActivitySchema.parse>>();
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getChatThread: () => thread,
      getChatMessage: (id: string) => messages.get(id),
      getChatActivity: (id: string) => activities.get(id),
      getChatSnapshot: () => ({
        thread,
        messages: [...messages.values()],
        activities: [...activities.values()],
      }),
      saveChatMessageProjection: (next: ChatThread, message: ChatMessage) => {
        thread = next;
        messages.set(message.id, message);
      },
      saveChatActivityProjection: (
        next: ChatThread,
        activity: ReturnType<typeof ChatActivitySchema.parse>,
      ) => {
        thread = next;
        activities.set(activity.id, activity);
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-projection'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);
    const summaryChanges: Array<string | undefined> = [];
    eventBus.on(({ event }) => {
      if (event.type === 'chat.updated') summaryChanges.push(event.summaryChange);
    });
    const publish = (
      eventId: string,
      type: 'content.delta' | 'content.completed' | 'item.started' | 'item.completed',
      payload: Record<string, unknown>,
      itemId?: string,
      eventAt = createdAt,
    ) =>
      eventBus.publish({
        eventId,
        type,
        createdAt: eventAt,
        provider: 'pi',
        providerInstanceId,
        threadId,
        turnId,
        ...(itemId ? { itemId } : {}),
        payload,
      });

    publish('content-1', 'content.delta', { stream: 'assistant', blockId: '0', delta: 'before' });
    publish(
      'tool-1-start',
      'item.started',
      {
        toolName: 'read',
        toolCallId: 'call-1',
        itemType: 'file-read',
        action: 'read',
        target: 'a.ts',
        status: 'inProgress',
      },
      'call-1',
    );
    publish(
      'tool-1-end',
      'item.completed',
      {
        toolName: 'read',
        toolCallId: 'call-1',
        itemType: 'file-read',
        action: 'read',
        target: 'a.ts',
        status: 'completed',
      },
      'call-1',
    );
    const lastResponseAt = '2026-01-01T00:00:04.000Z';
    publish(
      'content-2',
      'content.completed',
      { stream: 'assistant', blockId: '2', delta: 'after' },
      undefined,
      lastResponseAt,
    );

    expect([...messages.values()].map(({ content, ordinal }) => [content, ordinal])).toEqual([
      ['before', 0],
      ['after', 2],
    ]);
    expect([...messages.values()].at(-1)?.lastContentAt).toBe(lastResponseAt);
    expect([...activities.values()]).toHaveLength(1);
    expect(activities.get(`${threadId}:${turnId}:call-1`)).toMatchObject({
      status: 'done',
      ordinal: 1,
      title: 'Read file',
    });
    expect(thread.nextOrdinal).toBe(3);
    expect(summaryChanges).toEqual(['response', 'none', 'none', 'response']);
    manager.close();
    eventBus.close();
  });
});

describe('durable Chat views and metadata', () => {
  test('reopens one existing Thread and shares native metadata without changing response time', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-durable-chat');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: 'thread-durable-chat',
      workspaceId,
      title: 'First prompt',
      providerInstanceId,
      modelId: 'initial-model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let workspaceSession = WorkspaceSessionSchema.parse(createWorkspaceSession(workspaceId));
    let writes = 0;
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      saveChatThread: (next: ChatThread) => {
        thread = next;
        return next;
      },
    };
    const sessions = {
      getWorkspace: () => workspaceSession,
      updateWorkspace: (next: typeof workspaceSession) => {
        workspaceSession = next;
        writes += 1;
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-durable-chat'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);
    eventBus.publish({
      eventId: 'native-metadata',
      type: 'thread.metadata.updated',
      createdAt: '2026-01-02T00:00:00.000Z',
      provider: 'codex',
      providerInstanceId,
      threadId: thread.id,
      payload: { title: 'Native title', modelId: 'new-model' },
    });
    expect(thread.title).toBe('Native title');
    expect(thread.modelId).toBe('new-model');
    expect(thread.updatedAt).toBe(createdAt);
    const input = {
      workspaceId,
      threadId: thread.id,
      tabId: 'reopened-chat',
      targetGroupId: workspaceSession.focusedGroupId,
    };
    const opened = await manager.openTab(input, sessions as never);
    expect(opened.workspaceSession.tabs[0]?.title).toBe('Native title');
    const reused = await manager.openTab({ ...input, tabId: 'duplicate-view' }, sessions as never);
    expect(reused.workspaceSession.tabs).toHaveLength(1);
    expect(writes).toBe(1);
    await expect(
      manager.openTab(
        { ...input, workspaceId: WorkspaceIdSchema.parse('another-workspace') },
        sessions as never,
      ),
    ).rejects.toThrow('another Workspace');
    manager.close();
    eventBus.close();
  });
});

test('exposes only completions observed by the current Runtime', () => {
  const workspaceId = WorkspaceIdSchema.parse('workspace-completion-memory');
  const now = '2026-01-01T00:00:00.000Z';
  let thread = ChatThreadSchema.parse({
    id: 'thread-completion-memory',
    workspaceId,
    title: 'Task',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt: now,
    updatedAt: now,
    latestTurn: {
      turnId: 'turn-old',
      state: 'done',
      requestedAt: now,
      startedAt: now,
      completedAt: now,
      assistantMessageId: null,
    },
  });
  const storage = {
    getChatThreadSequence: () => 1,
    getChatThread: () => thread,
    listChatThreads: () => [thread],
    getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
    saveChatThread: (next: ChatThread) => {
      thread = next;
      return next;
    },
    listPendingChatActivities: () => [],
    getSession: () => undefined,
    getLatestChatUserMessageAt: () => undefined,
    getLatestChatAssistantResponseAt: () => now,
  };
  const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-completion-memory'));
  const providers = { listSettings: () => [] };
  const manager = new ChatManager(storage as never, providers as never, bus);
  const workspaces = [createWorkspaceSession(workspaceId)];
  expect(manager.listAgentSummaries(workspaces)[0]).toMatchObject({
    activity: 'idle',
    completionId: null,
  });
  bus.publish({
    eventId: 'new-completion',
    type: 'turn.completed',
    provider: 'codex',
    providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
    threadId: thread.id,
    turnId: TurnIdSchema.parse('turn-new'),
    createdAt: now,
    payload: {},
  });
  expect(manager.listAgentSummaries(workspaces)[0]).toMatchObject({
    activity: 'done',
    completionId: `turn-new:${now}`,
  });
  manager.close();
  const restarted = new ChatManager(storage as never, providers as never, bus);
  expect(restarted.listAgentSummaries(workspaces)[0]).toMatchObject({
    activity: 'idle',
    completionId: null,
  });
  expect(thread.latestTurn?.state).toBe('done');
  restarted.close();
  bus.close();
});

test.each(['idle', 'running'] as const)(
  'reconciles a late tool completion while %s without changing its original Turn or ordinal',
  (status) => {
    const at = '2026-09-30T00:00:00.000Z';
    const oldTurn = TurnIdSchema.parse('turn-background');
    const newTurn = TurnIdSchema.parse('turn-followup');
    let thread = ChatThreadSchema.parse({
      id: 'thread-background',
      workspaceId: 'workspace-background',
      title: 'Background command',
      providerInstanceId: 'codex',
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      draft: '',
      status,
      activeTurnId: status === 'running' ? newTurn : null,
      agentTurn:
        status === 'running' ? { logicalTurnId: newTurn, phase: 'provider-running' } : undefined,
      nextOrdinal: 10,
      createdAt: at,
      updatedAt: at,
    });
    const oldActivity = ChatActivitySchema.parse({
      id: `${thread.id}:${oldTurn}:exec-background`,
      threadId: thread.id,
      turnId: oldTurn,
      logicalTurnId: oldTurn,
      itemId: 'exec-background',
      toolCallId: 'exec-background',
      kind: 'tool',
      eventType: 'item.started',
      status: 'resolved',
      ordinal: 2,
      title: 'Run command',
      payload: {
        toolName: 'commandExecution',
        toolCallId: 'exec-background',
        itemType: 'command',
        action: 'run',
        status: 'stopped',
      },
      createdAt: at,
      updatedAt: at,
    });
    const activities = new Map([[oldActivity.id, oldActivity]]);
    const storage = {
      getChatThreadSequence: () => 1,
      getChatThread: () => thread,
      getChatActivity: (id: string) => activities.get(id),
      getChatSnapshot: () => ({ thread, messages: [], activities: [...activities.values()] }),
      saveChatActivityProjection: (next: ChatThread, activity: typeof oldActivity) => {
        thread = next;
        activities.set(activity.id, activity);
      },
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-background'));
    const manager = new ChatManager(storage as never, {} as never, bus);
    const previous = thread;
    bus.publish({
      eventId: 'late-output',
      type: 'item.updated',
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      threadId: thread.id,
      turnId: oldTurn,
      itemId: 'exec-background',
      createdAt: at,
      payload: {
        toolName: 'commandExecution',
        toolCallId: 'exec-background',
        itemType: 'command',
        action: 'run',
        status: 'inProgress',
        outputDelta: 'Finished',
      },
    });
    bus.publish({
      eventId: 'late-completion',
      type: 'item.completed',
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      threadId: thread.id,
      turnId: oldTurn,
      itemId: 'exec-background',
      createdAt: at,
      payload: {
        toolName: 'commandExecution',
        toolCallId: 'exec-background',
        itemType: 'command',
        action: 'run',
        status: 'completed',
        exitCode: 0,
      },
    });
    expect([...activities.values()]).toHaveLength(1);
    expect(activities.get(oldActivity.id)).toMatchObject({
      turnId: oldTurn,
      logicalTurnId: oldTurn,
      ordinal: 2,
      status: 'done',
      detail: 'Finished',
    });
    expect(thread).toMatchObject({
      activeTurnId: previous.activeTurnId,
      agentTurn: previous.agentTurn,
      status,
      nextOrdinal: 10,
    });
    if (status === 'running') {
      bus.publish({
        eventId: 'unknown-old-tool',
        type: 'item.completed',
        provider: 'codex',
        providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
        threadId: thread.id,
        turnId: oldTurn,
        itemId: 'unknown',
        createdAt: at,
        payload: {
          toolName: 'commandExecution',
          toolCallId: 'unknown',
          itemType: 'command',
          action: 'run',
          status: 'completed',
        },
      });
      expect(activities.size).toBe(1);
    }
    manager.close();
    bus.close();
  },
);

test('idle reclamation rechecks approvals and queued work, then resumes the same cursor', async () => {
  const createdAt = '2026-01-01T00:00:00.000Z';
  const threadId = ThreadIdSchema.parse('idle-test');
  const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
  let thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId: 'idle-workspace',
    title: 'Idle',
    providerInstanceId,
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  let session = ProviderSessionSchema.parse({
    threadId,
    providerInstanceId,
    provider: 'codex',
    status: 'ready',
    cwd: '/tmp',
    runtimeMode: 'provider-default',
    resumeCursor: { provider: 'codex', threadId: 'native-idle' },
    createdAt,
    updatedAt: createdAt,
  });
  let resident = true;
  let stopped = 0;
  let pending = false;
  let childRunning = false;
  const adapter = {
    hasSession: () => resident,
    stopSession: async () => {
      resident = false;
      stopped++;
    },
    recoverSession: async (input: { session: ProviderSession }) => {
      expect(input.session.resumeCursor).toEqual({ provider: 'codex', threadId: 'native-idle' });
      resident = true;
      return { ...input.session, status: 'ready' };
    },
  };
  const storage = {
    getSession: () => session,
    saveSession: (next: ProviderSession) => {
      session = next;
    },
    getChatThread: () => thread,
    listPendingChatActivities: () => (pending ? [{}] : []),
    listChatChildThreads: () => (childRunning ? [{ id: 'child', status: 'running' }] : []),
    listChatProviderAgents: () => [],
  };
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('idle-test-runtime'));
  const manager = new ChatManager(storage as never, { get: () => adapter } as never, events);
  const ready = () =>
    manager.sessions.ensureReady({
      threadId,
      providerInstanceId,
      cwd: '/tmp',
      runtimeMode: 'provider-default',
    });
  try {
    await ready();
    expect(await manager.cleanupIdleSessions(Date.parse(createdAt) + 5 * 60_000 - 1)).toBe(0);
    const now = Date.parse(createdAt) + 5 * 60_000;
    pending = true;
    expect(await manager.cleanupIdleSessions(now)).toBe(0);
    pending = false;
    childRunning = true;
    expect(await manager.cleanupIdleSessions(now)).toBe(0);
    childRunning = false;
    // Simulate a newly accepted turn between scheduling and entering the command queue.
    const race = manager.cleanupIdleSessions(now);
    thread = { ...thread, status: 'running' };
    expect(await race).toBe(0);
    thread = { ...thread, status: 'idle' };
    const first = manager.cleanupIdleSessions(now);
    expect(manager.cleanupIdleSessions(now)).toBe(first);
    expect(await first).toBe(1);
    expect(stopped).toBe(1);
    expect(thread.status).toBe('idle');
    await ready();
    expect(resident).toBeTrue();
    expect(session.status).toBe('ready');
  } finally {
    await manager.close();
    events.close();
  }
});

test('idle Provider shutdown does not hold the global command queue', async () => {
  const createdAt = '2026-01-01T00:00:00.000Z';
  const threadId = ThreadIdSchema.parse('idle-slow-stop');
  const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId: 'idle-workspace',
    title: 'Idle',
    providerInstanceId,
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  let session = ProviderSessionSchema.parse({
    threadId,
    providerInstanceId,
    provider: 'codex',
    status: 'ready',
    cwd: '/tmp',
    runtimeMode: 'provider-default',
    resumeCursor: { provider: 'codex', threadId: 'native-idle' },
    createdAt,
    updatedAt: createdAt,
  });
  let releaseStop!: () => void;
  const stopping = new Promise<void>((resolve) => {
    releaseStop = resolve;
  });
  let stopStarted!: () => void;
  const started = new Promise<void>((resolve) => {
    stopStarted = resolve;
  });
  const adapter = {
    hasSession: () => true,
    stopSession: async () => {
      stopStarted();
      await stopping;
    },
  };
  const storage = {
    getSession: () => session,
    saveSession: (next: ProviderSession) => {
      session = next;
    },
    getChatThread: () => thread,
    listPendingChatActivities: () => [],
    listChatChildThreads: () => [],
    listChatProviderAgents: () => [],
  };
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('idle-slow-stop-runtime'));
  const manager = new ChatManager(storage as never, { get: () => adapter } as never, events);
  try {
    await manager.sessions.ensureReady({
      threadId,
      providerInstanceId,
      cwd: '/tmp',
      runtimeMode: 'provider-default',
    });
    const cleanup = manager.cleanupIdleSessions(Date.parse(createdAt) + 5 * 60_000);
    await started;
    await expect(
      (
        manager as unknown as { enqueueCommand: <T>(operation: () => T) => Promise<T> }
      ).enqueueCommand(() => 'other-thread'),
    ).resolves.toBe('other-thread');
    releaseStop();
    await expect(cleanup).resolves.toBe(1);
  } finally {
    releaseStop();
    await manager.close();
    events.close();
  }
});

test('streaming emits bounded append events and retains durable full projections', async () => {
  const createdAt = new Date().toISOString();
  const threadId = ThreadIdSchema.parse('append-runtime');
  const turnId = TurnIdSchema.parse('append-turn');
  const providerInstanceId = ProviderInstanceIdSchema.parse('pi');
  let thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId: 'append-workspace',
    title: 'Append',
    providerInstanceId,
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'running',
    activeTurnId: turnId,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  let sequence = 0;
  let reads = 0;
  let committed: ChatMessage | undefined;
  const storage = {
    getChatThread: () => thread,
    getChatThreadSequence: () => sequence,
    getChatMessage: () => {
      reads++;
      return committed;
    },
    saveChatMessageProjection: (next: ChatThread, message: ChatMessage) => {
      thread = next;
      committed = message;
      sequence++;
    },
  };
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('append-test-runtime'));
  const manager = new ChatManager(storage as never, {} as never, events);
  const published: Array<import('@hearth/contracts').ChatUpdatedEvent> = [];
  events.on(({ event }) => {
    if (event.type === 'chat.updated') published.push(event);
  });
  const send = (type: string, delta: string) =>
    events.publish({
      eventId: crypto.randomUUID(),
      type,
      createdAt,
      provider: 'pi',
      providerInstanceId,
      threadId,
      turnId,
      payload: { delta, stream: 'assistant', blockId: '0' },
    } as never);
  try {
    send('content.delta', 'a'.repeat(2048));
    send('content.delta', 'b'.repeat(2048));
    expect(committed?.content).toBe('a'.repeat(2048) + 'b'.repeat(2048));
    expect(published[0]?.messages).toHaveLength(1);
    expect(published[1]?.messages).toBeUndefined();
    expect(published[1]?.messageAppends?.[0]).toMatchObject({
      text: 'b'.repeat(2048),
      contentLength: 2048,
    });
    expect(published[1]?.baseSequence).toBe(published[0]?.sequence);
    expect(reads).toBe(1);
    send('content.completed', 'final correction');
    expect(published.at(-1)?.messages?.[0]?.content).toBe('final correction');
    expect(committed?.status).toBe('done');
  } finally {
    await manager.close();
    events.close();
  }
});

test('Runtime close flushes received content and interrupts active resident Chats before disposal', async () => {
  const active = ThreadIdSchema.parse('active-at-restart');
  const idle = ThreadIdSchema.parse('idle-at-restart');
  const calls: string[] = [];
  const storage = {
    getChatThread: (id: ThreadId) => ({ status: id === active ? 'running' : 'idle' }),
  };
  const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-close-test'));
  const manager = new ChatManager(storage as never, { list: () => [] } as never, bus);
  const internals = manager as unknown as {
    sessions: { residentSessions(): unknown[] };
    closed: boolean;
    flushContent(): void;
  };
  internals.sessions.residentSessions = () => [{ threadId: active }, { threadId: idle }];
  internals.flushContent = () => {
    calls.push('flush');
  };
  manager.interrupt = async (id) => {
    expect(internals.closed).toBeTrue();
    calls.push(id);
    return {} as never;
  };
  await manager.close();
  expect(calls).toEqual(['flush', active, 'flush']);
  bus.close();
});

for (const mode of ['plan', 'default'] as const) {
  test(`only a live completed plan turn requests a decision (mode: ${mode})`, () => {
    const now = '2026-01-01T00:00:00.000Z';
    const turnId = TurnIdSchema.parse('decision-turn');
    let thread = ChatThreadSchema.parse({
      id: 'decision-thread',
      workspaceId: 'decision-workspace',
      providerInstanceId: 'codex',
      modelId: 'gpt-5',
      title: 'Decision',
      runtimeMode: 'provider-default',
      interactionMode: mode,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      agentTurn: { logicalTurnId: turnId, phase: 'provider-running' },
      turnConfiguration: {
        providerInstanceId: 'codex',
        modelId: 'gpt-5',
        runtimeMode: 'provider-default',
        interactionMode: mode,
      },
      messageCount: 1,
      draft: '',
      createdAt: now,
      updatedAt: now,
    });
    let message = ChatMessageSchema.parse({
      id: 'decision-plan',
      threadId: thread.id,
      turnId,
      ordinal: 0,
      role: 'assistant',
      proposedPlan: true,
      content: '# Plan',
      status: 'done',
      createdAt: now,
      updatedAt: now,
    });
    let requests = 0;
    let sequence = 0;
    const storage = {
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [message], activities: [] }),
      getChatThreadSequence: () => sequence,
      getChatPlan: () => (thread.pendingPlanRequest ? message : undefined),
      listPendingChatActivities: () => [],
      saveChatThread: (next: ChatThread) => {
        thread = next;
        sequence++;
        return thread;
      },
      saveChatMessageProjection: (next: ChatThread, value: ChatMessage) => {
        thread = next;
        message = value;
        sequence++;
      },
      createChatPlanRequest: (_id: ThreadId, _turn: TurnId, next: ChatThread) => {
        expect(next.latestTurn?.state).toBe('done');
        expect(next.activeTurnId).toBeNull();
        requests++;
        thread = {
          ...next,
          pendingPlanRequest: { id: 'decision-request', messageId: message.id, turnId },
        };
        sequence++;
        return thread;
      },
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('decision-runtime'));
    const manager = new ChatManager(storage as never, {} as never, bus);
    let authoritativePlan: unknown;
    bus.on(({ event }) => {
      if (event.type === 'chat.updated') authoritativePlan = event.activePlan;
    });
    const completed = {
      eventId: 'decision-completed',
      type: 'turn.completed' as const,
      threadId: thread.id,
      turnId,
      provider: 'codex' as const,
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      createdAt: now,
      payload: {},
    };
    try {
      bus.publish(completed);
      expect(requests).toBe(mode === 'plan' ? 1 : 0);
      expect(authoritativePlan).toEqual(mode === 'plan' ? message : null);
      thread = { ...thread, pendingPlanRequest: undefined };
      bus.publish({ ...completed, eventId: 'decision-completed-replay' });
      expect(requests).toBe(mode === 'plan' ? 1 : 0);
      expect(authoritativePlan).toBeNull();
    } finally {
      manager.close();
      bus.close();
    }
  });
}
