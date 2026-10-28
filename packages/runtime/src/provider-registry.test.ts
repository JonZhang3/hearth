import { describe, expect, spyOn, test } from 'bun:test';
import { mkdtempSync, mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  DEFAULT_COMMIT_MESSAGE_PROMPT,
  ProviderAccountIdSchema,
  ProviderApplicationSettingsSchema,
  ProviderInstanceConfigSchema,
  ProviderInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  type ProviderInstanceId,
  type ProviderModel,
  type ProviderRuntimeEvent,
  type ProviderSession,
} from '@hearth/contracts';

import type { ProviderAdapter } from './provider-adapter';
import { ProviderRegistry } from './provider-registry';
import { SkillCatalog } from './skill-catalog';
import { SkillMaintenance } from './skill-maintenance';

const TEXT_GENERATION_CONFIG = ProviderInstanceConfigSchema.parse({
  instanceId: 'codex',
  kind: 'codex',
  displayName: 'Codex',
  enabled: true,
  binaryPath: 'codex',
});

test('routes Codex live limits by adapter ownership instead of the selected or reported account', async () => {
  const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
  const event: ProviderRuntimeEvent = {
    eventId: 'live-quota',
    type: 'codex.rateLimits.updated',
    provider: 'codex',
    providerInstanceId: TEXT_GENERATION_CONFIG.instanceId,
    createdAt: '2026-10-17T00:00:00.000Z',
    payload: { accountId: 'untrusted-account', params: { rateLimits: {} } },
  };
  const makeAdapter = () =>
    ({
      kind: 'codex',
      config: TEXT_GENERATION_CONFIG,
      events: {
        async *[Symbol.asyncIterator]() {
          yield event;
        },
      },
    }) as unknown as ProviderAdapter;
  const managed = makeAdapter();
  const system = makeAdapter();
  const registry = createTextGenerationRegistry(system);
  const internal = registry as unknown as {
    accountAdapterIds: WeakMap<ProviderAdapter, typeof accountId>;
    eventBus: { publish(event: ProviderRuntimeEvent): void };
    consumeEvents(adapter: ProviderAdapter): Promise<void>;
  };
  internal.accountAdapterIds.set(managed, accountId);
  internal.eventBus = { publish() {} };
  const received: Array<string | null> = [];
  const dispose = registry.onCodexRateLimits((_event, owner) => received.push(owner));
  await internal.consumeEvents(managed);
  await internal.consumeEvents(system);
  expect(received).toEqual([accountId, null]);
  dispose();
  await internal.consumeEvents(managed);
  expect(received).toHaveLength(2);
});

test('invalidates Pi catalogs on session start and resource reload, not ordinary turns', async () => {
  const adapter = {
    kind: 'pi',
    config: TEXT_GENERATION_CONFIG,
    events: {
      async *[Symbol.asyncIterator]() {
        for (const type of [
          'session.started',
          'turn.started',
          'turn.completed',
          'pi.resources.updated',
        ])
          yield {
            eventId: type,
            type,
            provider: 'pi',
            providerInstanceId: TEXT_GENERATION_CONFIG.instanceId,
            threadId: ThreadIdSchema.parse('pi-catalog'),
            createdAt: new Date().toISOString(),
            payload: {},
          };
      },
    },
  } as unknown as ProviderAdapter;
  const registry = createTextGenerationRegistry(adapter);
  const received: string[] = [];
  const internal = registry as unknown as {
    eventBus: { publish(event: { type: string }): void };
    consumeEvents(adapter: ProviderAdapter): Promise<void>;
  };
  internal.eventBus = { publish: (event) => received.push(event.type) };
  await internal.consumeEvents(adapter);
  expect(received).toEqual([
    'session.started',
    'provider.skills.changed',
    'turn.started',
    'turn.completed',
    'pi.resources.updated',
    'provider.skills.changed',
  ]);
});

function markSnapshotVerified(registry: ProviderRegistry, instanceId: ProviderInstanceId): void {
  const internal = registry as any;
  const generation =
    internal.adapterGenerations.get(instanceId) ?? internal.advanceAdapterGeneration(instanceId);
  internal.settledAdapterGenerations.set(instanceId, generation);
  internal.verifiedAdapterGenerations.set(instanceId, generation);
}

function markSnapshotSettled(registry: ProviderRegistry, instanceId: ProviderInstanceId): void {
  const internal = registry as any;
  const generation =
    internal.adapterGenerations.get(instanceId) ?? internal.advanceAdapterGeneration(instanceId);
  internal.settledAdapterGenerations.set(instanceId, generation);
}

function createTextGenerationRegistry(
  adapter: ProviderAdapter,
  config = TEXT_GENERATION_CONFIG,
): ProviderRegistry {
  const registry = new ProviderRegistry(
    {
      insertProviderIfMissing: () => undefined,
      upsertProvider: () => undefined,
      listProviders: () => [config],
    } as never,
    { on: () => () => undefined } as never,
  );
  (registry as unknown as { adapters: Map<ProviderInstanceId, ProviderAdapter> }).adapters.set(
    config.instanceId,
    adapter,
  );
  (registry as unknown as { snapshots: Map<ProviderInstanceId, unknown> }).snapshots.set(
    config.instanceId,
    {
      instanceId: config.instanceId,
      kind: config.kind,
      displayName: config.displayName,
      status: 'ready',
      installed: true,
      auth: { status: 'authenticated' },
      version: null,
      models: [
        {
          id: 'gpt-5',
          name: 'GPT-5',
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities: { provider: config.kind, resume: true, features: [] },
      checkedAt: '2026-09-02T00:00:00.000Z',
    },
  );
  markSnapshotVerified(registry, config.instanceId);
  return registry;
}

describe('Provider Skill inventory', () => {
  test('preserves provenance and cached update status when toggling Skill enablement', async () => {
    const home = mkdtempSync(join(tmpdir(), 'hearth-skill-enable-metadata-'));
    try {
      const directory = join(home, '.agents', 'skills', 'review');
      mkdirSync(directory, { recursive: true });
      writeFileSync(join(directory, 'SKILL.md'), '---\nname: review\ndescription: Test\n---\n');
      const hash = 'a'.repeat(40);
      const timestamp = '2026-01-01T00:00:00.000Z';
      writeFileSync(
        join(home, '.agents', '.skill-lock.json'),
        JSON.stringify({
          version: 3,
          skills: {
            review: {
              source: 'owner/repository',
              sourceType: 'github',
              skillPath: 'skills/review/SKILL.md',
              skillFolderHash: hash,
              installedAt: timestamp,
              updatedAt: timestamp,
            },
          },
        }),
      );
      let disabledIds: string[] = [];
      const adapter = {
        config: TEXT_GENERATION_CONFIG,
        kind: 'codex',
        skillCatalogMode: 'file',
        discoverSkills: async () => [],
      } as unknown as ProviderAdapter;
      const skills = new SkillCatalog(
        () => [adapter],
        () => disabledIds,
        (ids) => {
          disabledIds = ids;
        },
        home,
      );
      let checks = 0;
      const maintenance = new SkillMaintenance(
        (id) => skills.resolvePath(id),
        () => {},
        home,
        (async () => {
          checks++;
          return Response.json({
            sha: hash,
            tree: [
              { path: 'skills/review', type: 'tree', sha: hash },
              { path: 'skills/review/SKILL.md', type: 'blob', sha: hash },
            ],
          });
        }) as unknown as typeof fetch,
        Date.now,
        '',
      );
      const resourceEvents: string[] = [];
      const registry = Object.assign(Object.create(ProviderRegistry.prototype), {
        eventBus: { publish: (event: { type: string }) => resourceEvents.push(event.type) },
        skills,
        listAdapters: () => [],
        skillMaintenance: maintenance,
      }) as ProviderRegistry;
      const checked = await registry.checkSkillUpdates(true);
      const original = checked.skills[0]!;
      expect(original.update?.status).toBe('current');
      expect(original.source).toMatchObject({
        repository: 'owner/repository',
        installedAt: timestamp,
        updatedAt: timestamp,
      });
      for (const enabled of [false, true]) {
        const inventory = await registry.setSkillEnabled(original.id, enabled);
        expect(inventory.skills[0]!.enabled).toBe(enabled);
        expect(inventory.skills[0]!.source).toEqual(original.source);
        expect(inventory.skills[0]!.update).toEqual(original.update);
      }
      expect(resourceEvents).toEqual(['provider.skills.changed', 'provider.skills.changed']);
      await expect(registry.setSkillEnabled('missing-skill', false)).rejects.toThrow();
      expect(resourceEvents).toHaveLength(2);
      const created = await registry.createPersonalSkill('fresh-skill');
      expect(created.name).toBe('fresh-skill');
      expect(resourceEvents).toHaveLength(3);
      await expect(registry.createPersonalSkill('fresh-skill')).rejects.toThrow();
      expect(resourceEvents).toHaveLength(3);
      expect(checks).toBe(1);
    } finally {
      rmSync(home, { recursive: true, force: true });
    }
  });

  test('deduplicates real paths, excludes Project Skills, and preserves partial failures', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-provider-registry-skills-'));
    try {
      const skillDirectory = join(directory, 'shared');
      const skillPath = join(skillDirectory, 'SKILL.md');
      mkdirSync(skillDirectory);
      writeFileSync(skillPath, '---\nname: shared\ndescription: Shared Skill\n---\n');
      const configs = [
        ProviderInstanceConfigSchema.parse({
          instanceId: 'codex-skills',
          kind: 'codex',
          displayName: 'Codex Skills',
          enabled: true,
          binaryPath: 'codex',
        }),
        ProviderInstanceConfigSchema.parse({
          instanceId: 'claude-skills',
          kind: 'claude',
          displayName: 'Claude Skills',
          enabled: true,
          binaryPath: 'claude',
        }),
        ProviderInstanceConfigSchema.parse({
          instanceId: 'opencode-skills',
          kind: 'opencode',
          displayName: 'OpenCode Skills',
          enabled: true,
          binaryPath: 'opencode',
        }),
      ];
      const registry = new ProviderRegistry(
        {
          insertProviderIfMissing: () => undefined,
          upsertProvider: () => undefined,
          listProviders: () => configs,
        } as never,
        { publish: () => undefined } as never,
      );
      const adapters = (
        registry as unknown as {
          adapters: Map<ProviderInstanceId, ProviderAdapter>;
        }
      ).adapters;
      for (const config of configs.slice(0, 2)) {
        adapters.set(config.instanceId, {
          kind: config.kind,
          config,
          discoverSkills: async () => [
            {
              name: 'shared',
              description: 'Shared Skill',
              scope: config.kind === 'codex' ? 'personal' : 'plugin',
              path: skillPath,
              enabled: config.kind === 'codex',
            },
            {
              name: 'project-only',
              description: '',
              scope: 'project',
              enabled: true,
            },
          ],
        } as unknown as ProviderAdapter);
      }
      adapters.set(configs[2]!.instanceId, {
        kind: configs[2]!.kind,
        config: configs[2]!,
        discoverSkills: async () => {
          throw new Error('Unavailable');
        },
      } as unknown as ProviderAdapter);

      const inventory = await registry.listSkills();

      expect(inventory.failures).toEqual([
        {
          instanceId: configs[2]!.instanceId,
          displayName: 'OpenCode Skills',
          message: 'Unavailable',
        },
      ]);
      expect(inventory.skills.filter((skill) => !skill.pluginOwner)).toHaveLength(1);
      expect(inventory.skills[0]).toMatchObject({
        name: 'shared',
        scope: 'plugin',
        revealable: true,
        providers: [
          { displayName: 'Claude Skills', enabled: false },
          { displayName: 'Codex Skills', enabled: true },
        ],
      });
      await expect(registry.resolveSkillNativeTarget(inventory.skills[0]!.id)).resolves.toEqual({
        absolutePath: realpathSync(skillPath),
      });
      await expect(registry.readSkill(inventory.skills[0]!.id)).resolves.toEqual({
        markdown: '---\nname: shared\ndescription: Shared Skill\n---\n',
      });
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });
});

/** Creates a deletable Provider with an optional verified fallback model. */
function createDeletionRegistry(applicationSettingsInput: unknown, withFallback = true) {
  const deletedConfig = ProviderInstanceConfigSchema.parse({
    instanceId: 'custom-codex',
    kind: 'codex',
    displayName: 'Custom Codex',
    enabled: true,
    binaryPath: 'codex',
  });
  const fallbackConfig = ProviderInstanceConfigSchema.parse({
    instanceId: 'custom-claude',
    kind: 'claude',
    displayName: 'Custom Claude',
    enabled: true,
    binaryPath: 'claude',
  });
  let configs = withFallback ? [deletedConfig, fallbackConfig] : [deletedConfig];
  let applicationSettings = ProviderApplicationSettingsSchema.parse(applicationSettingsInput);
  const registry = new ProviderRegistry(
    {
      insertProviderIfMissing: () => undefined,
      upsertProvider: () => undefined,
      listProviders: () => configs,
      deleteProvider: (instanceId: ProviderInstanceId) => {
        const next = configs.filter((config) => config.instanceId !== instanceId);
        const removed = next.length !== configs.length;
        configs = next;
        return removed;
      },
      getProviderApplicationSettings: () => applicationSettings,
      saveProviderApplicationSettings: (settings: typeof applicationSettings) =>
        (applicationSettings = settings),
    } as never,
    { publish: () => undefined } as never,
  );
  const internal = registry as unknown as {
    adapters: Map<ProviderInstanceId, ProviderAdapter>;
    snapshots: Map<ProviderInstanceId, unknown>;
  };
  internal.adapters.set(deletedConfig.instanceId, {
    dispose: async () => undefined,
  } as ProviderAdapter);
  if (withFallback) {
    internal.snapshots.set(fallbackConfig.instanceId, {
      instanceId: fallbackConfig.instanceId,
      kind: fallbackConfig.kind,
      displayName: fallbackConfig.displayName,
      status: 'ready',
      installed: true,
      auth: { status: 'authenticated' },
      version: null,
      models: [
        {
          id: 'claude-ready',
          name: 'Claude Ready',
          isDefault: true,
          reasoningEfforts: ['low', 'high'],
          defaultReasoningEffort: 'high',
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities: { provider: fallbackConfig.kind, resume: true, features: [] },
      checkedAt: '2026-09-02T00:00:00.000Z',
    });
    markSnapshotVerified(registry, fallbackConfig.instanceId);
  }
  return {
    registry,
    deletedConfig,
    fallbackConfig,
    readSettings: () => applicationSettings,
  };
}

describe('Provider settings registry', () => {
  test('resolves an OpenCode Terminal launch only from a verified live instance', () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'opencode-remote',
      kind: 'opencode',
      displayName: 'Remote OpenCode',
      enabled: true,
      binaryPath: '/opt/tools/opencode',
      serverUrl: 'http://agent:p%40ss@127.0.0.1:4096',
    });
    const published: ProviderRuntimeEvent[] = [];
    const registry = new ProviderRegistry(
      { listProviders: () => [config] } as never,
      { publish: (event: ProviderRuntimeEvent) => published.push(event) } as never,
    );
    const instanceId = config.instanceId;
    const snapshot = {
      instanceId,
      kind: config.kind,
      displayName: config.displayName,
      status: 'ready',
      installed: true,
      auth: { status: 'not_required' },
      version: '1.0.0',
      models: [],
      capabilities: { provider: 'opencode', resume: true, features: [] },
      checkedAt: '2026-09-08T00:00:00.000Z',
    } as const;
    (registry as unknown as { snapshots: Map<ProviderInstanceId, unknown> }).snapshots.set(
      instanceId,
      snapshot,
    );

    expect(() => registry.resolveTerminalLaunch(instanceId, '/workspace')).toThrow('cannot start');
    const publishSnapshot = (
      registry as unknown as {
        publishSnapshot(
          value: unknown,
          providerConfig: unknown,
          applicationSettings: unknown,
        ): void;
      }
    ).publishSnapshot.bind(registry);
    publishSnapshot(snapshot, config, ProviderApplicationSettingsSchema.parse({}));
    expect(published.at(-1)?.payload.terminalLaunchable).toBeFalse();
    markSnapshotVerified(registry, instanceId);

    expect(registry.resolveTerminalLaunch(instanceId, '/workspace')).toMatchObject({
      agent: 'opencode',
      executable: '/opt/tools/opencode',
      args: ['attach', 'http://127.0.0.1:4096/', '--dir', '/workspace'],
      environment: {
        OPENCODE_SERVER_USERNAME: 'agent',
        OPENCODE_SERVER_PASSWORD: 'p@ss',
      },
    });
    expect(registry.listSettings()[0]?.terminalLaunchable).toBeTrue();
    publishSnapshot(snapshot, config, ProviderApplicationSettingsSchema.parse({}));
    expect(published.at(-1)?.payload.terminalLaunchable).toBeTrue();

    config.serverUrl = 'http://agent:%ZZ@127.0.0.1:4096';
    expect(() => registry.resolveTerminalLaunch(instanceId, '/workspace')).toThrow();
  });

  test('allows an installed unauthenticated Provider to open its interactive CLI', () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex-login',
      kind: 'codex',
      displayName: 'Codex Login',
      enabled: true,
      binaryPath: '/opt/tools/codex',
    });
    const published: ProviderRuntimeEvent[] = [];
    const registry = new ProviderRegistry(
      { listProviders: () => [config] } as never,
      { publish: (event: ProviderRuntimeEvent) => published.push(event) } as never,
    );
    const snapshot = {
      instanceId: config.instanceId,
      kind: config.kind,
      displayName: config.displayName,
      status: 'unauthenticated',
      installed: true,
      auth: { status: 'unauthenticated', loginCommand: 'codex login' },
      version: '1.0.0',
      models: [],
      capabilities: { provider: 'codex', resume: true, features: [] },
      checkedAt: '2026-09-08T00:00:00.000Z',
    } as const;
    (registry as unknown as { snapshots: Map<ProviderInstanceId, unknown> }).snapshots.set(
      config.instanceId,
      snapshot,
    );
    markSnapshotSettled(registry, config.instanceId);

    expect(registry.listSettings()[0]?.terminalLaunchable).toBeTrue();
    expect(registry.resolveTerminalLaunch(config.instanceId, '/workspace')).toMatchObject({
      agent: 'codex',
      executable: '/opt/tools/codex',
      args: ['--dangerously-bypass-approvals-and-sandbox'],
    });
    (
      registry as unknown as {
        publishSnapshot(
          value: unknown,
          providerConfig: unknown,
          applicationSettings: unknown,
        ): void;
      }
    ).publishSnapshot(snapshot, config, ProviderApplicationSettingsSchema.parse({}));
    expect(published.at(-1)?.payload.terminalLaunchable).toBeTrue();
  });

  test('settles active Sessions for both stopped and crashed exits', () => {
    const instanceId = ProviderInstanceIdSchema.parse('codex');
    const threadId = ThreadIdSchema.parse('thread-exit');
    const turnId = TurnIdSchema.parse('turn-exit');
    let stored: ProviderSession = {
      threadId,
      providerInstanceId: instanceId,
      provider: 'codex',
      status: 'running',
      activeTurnId: turnId,
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
    };
    const turns: string[] = [];
    const registry = new ProviderRegistry(
      {
        getSession: () => stored,
        saveSession: (session: ProviderSession) => {
          stored = session;
        },
        saveTurn: (_threadId: string, _turnId: string, status: string) => {
          turns.push(status);
        },
      } as never,
      {} as never,
    );
    const applySessionEvent = (
      registry as unknown as { applySessionEvent(event: ProviderRuntimeEvent): void }
    ).applySessionEvent.bind(registry);

    applySessionEvent({
      eventId: 'exit-stopped',
      type: 'session.exited',
      createdAt: '2026-01-01T00:00:01.000Z',
      threadId,
      payload: { reason: 'stopped' },
    });
    expect(stored.status).toBe('stopped');
    expect(stored.activeTurnId).toBeUndefined();
    expect(turns).toEqual(['interrupted']);

    stored = { ...stored, status: 'running', activeTurnId: turnId };
    applySessionEvent({
      eventId: 'exit-crashed',
      type: 'session.exited',
      createdAt: '2026-01-01T00:00:02.000Z',
      threadId,
      payload: { reason: 'crashed', message: 'process exited' },
    });
    expect(stored.status).toBe('interrupted');
    expect(stored.lastError).toBe('process exited');
    expect(turns).toEqual(['interrupted', 'interrupted']);
  });

  test('returns disabled settings without hidden environment values', () => {
    const configs = [
      ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: false,
        binaryPath: '/custom/codex',
        environmentVariables: { TOKEN: 'SYSTEM_TOKEN' },
      }),
    ];
    let applicationSettings = ProviderApplicationSettingsSchema.parse({});
    const storage = {
      insertProviderIfMissing: () => undefined,
      upsertProvider: (config: (typeof configs)[number]) => {
        configs[0] = config;
      },
      listProviders: () => configs,
      deleteProvider: () => false,
      getProviderApplicationSettings: () => applicationSettings,
      saveProviderApplicationSettings: (settings: typeof applicationSettings) =>
        (applicationSettings = settings),
    };
    const registry = new ProviderRegistry(storage as never, { publish: () => undefined } as never);
    registry.initialize();

    expect(registry.listSettings()).toMatchObject([
      {
        config: {
          instanceId: configs[0]!.instanceId,
          kind: 'codex',
          displayName: 'Codex',
          enabled: false,
          binaryPath: '/custom/codex',
          environmentBindings: [{ targetName: 'TOKEN', sourceName: 'SYSTEM_TOKEN' }],
        },
        snapshot: null,
        isDefault: true,
      },
    ]);
  });

  test('preserves hidden values and rejects fields owned by another Provider', async () => {
    const configs = [
      ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: false,
        binaryPath: 'codex',
        environmentVariables: { TOKEN: 'SYSTEM_TOKEN' },
      }),
    ];
    let applicationSettings = ProviderApplicationSettingsSchema.parse({});
    const storage = {
      insertProviderIfMissing: () => undefined,
      upsertProvider: (config: (typeof configs)[number]) => {
        configs[0] = config;
      },
      listProviders: () => configs,
      deleteProvider: () => false,
      getProviderApplicationSettings: () => applicationSettings,
      saveProviderApplicationSettings: (settings: typeof applicationSettings) =>
        (applicationSettings = settings),
    };
    const registry = new ProviderRegistry(storage as never, { publish: () => undefined } as never);
    registry.initialize();

    await registry.updateSettings({
      instanceId: configs[0]!.instanceId,
      binaryPath: '/custom/codex',
      homePath: '/tmp/codex',
    });
    expect(configs[0]?.environmentVariables).toEqual({ TOKEN: 'SYSTEM_TOKEN' });
    expect(configs[0]?.binaryPath).toBe('/custom/codex');
    await expect(
      registry.updateSettings({
        instanceId: configs[0]!.instanceId,
        serverUrl: 'http://localhost:4096',
      }),
    ).rejects.toMatchObject({ code: 'INVALID_PROVIDER_CONFIG' });
  });

  test('settles a refresh when an adapter ignores the abort signal', async () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
    });
    const published: unknown[] = [];
    const registry = new ProviderRegistry(
      {
        insertProviderIfMissing: () => undefined,
        upsertProvider: () => undefined,
        listProviders: () => [config],
      } as never,
      { publish: (event: unknown) => published.push(event) } as never,
      5,
    );
    let probeSignal: AbortSignal | undefined;
    const adapter = {
      kind: config.kind,
      config,
      capabilities: { provider: config.kind, resume: true, features: [] },
      events: { async *[Symbol.asyncIterator]() {} },
      probe: (signal: AbortSignal) => {
        probeSignal = signal;
        return new Promise<never>(() => undefined);
      },
    } as unknown as ProviderAdapter;
    const adapters = (
      registry as unknown as {
        adapters: Map<ProviderInstanceId, ProviderAdapter>;
      }
    ).adapters;
    adapters.set(config.instanceId, adapter);

    const snapshots = await registry.refresh(config.instanceId);

    expect(snapshots).toHaveLength(1);
    expect(snapshots[0]).toMatchObject({
      instanceId: config.instanceId,
      status: 'error',
      message: 'Provider probe timed out.',
    });
    expect(probeSignal?.aborted).toBe(true);
    expect(published).toHaveLength(1);
  });

  test('resolves an isolated commit-message launch without starting a Provider session', () => {
    let sessionCalls = 0;
    const adapter = {
      kind: TEXT_GENERATION_CONFIG.kind,
      config: TEXT_GENERATION_CONFIG,
      startSession: async () => {
        sessionCalls += 1;
        return {} as ProviderSession;
      },
    } as unknown as ProviderAdapter;
    const registry = createTextGenerationRegistry(adapter);
    expect(
      registry.resolveCommitMessageLaunch({
        instanceId: TEXT_GENERATION_CONFIG.instanceId,
        model: 'gpt-5',
      }),
    ).toMatchObject({
      kind: 'codex',
      executable: 'codex',
      selection: { instanceId: 'codex', model: 'gpt-5' },
    });
    expect(sessionCalls).toBe(0);
  });

  test('preserves OpenCode server attachment and credentials for commit-message generation', () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'opencode-remote-generation',
      kind: 'opencode',
      displayName: 'Remote OpenCode',
      enabled: true,
      binaryPath: '/opt/tools/opencode',
      serverUrl: 'http://agent:p%40ss@127.0.0.1:4096',
    });
    const adapter = { kind: config.kind, config } as unknown as ProviderAdapter;
    const registry = createTextGenerationRegistry(adapter, config);

    expect(
      registry.resolveCommitMessageLaunch({ instanceId: config.instanceId, model: 'gpt-5' }),
    ).toMatchObject({
      kind: 'opencode',
      executable: '/opt/tools/opencode',
      serverUrl: 'http://127.0.0.1:4096/',
      environment: {
        OPENCODE_SERVER_USERNAME: 'agent',
        OPENCODE_SERVER_PASSWORD: 'p@ss',
      },
    });
  });

  test('limits update discovery to the refreshed Provider instance', async () => {
    const configs = [
      ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath: 'codex',
      }),
      ProviderInstanceConfigSchema.parse({
        instanceId: 'claude',
        kind: 'claude',
        displayName: 'Claude Code',
        enabled: true,
        binaryPath: 'claude',
      }),
    ];
    let applicationSettings = ProviderApplicationSettingsSchema.parse({ checkForUpdates: true });
    const registry = new ProviderRegistry(
      {
        insertProviderIfMissing: () => undefined,
        upsertProvider: () => undefined,
        listProviders: () => configs,
        deleteProvider: () => false,
        getProviderApplicationSettings: () => applicationSettings,
        saveProviderApplicationSettings: (settings: typeof applicationSettings) =>
          (applicationSettings = settings),
      } as never,
      { publish: () => undefined } as never,
    );
    const createAdapter = (config: (typeof configs)[number]) =>
      ({
        kind: config.kind,
        config,
        capabilities: { provider: config.kind, resume: true, features: [] },
        events: { async *[Symbol.asyncIterator]() {} },
        probe: async () => ({
          instanceId: config.instanceId,
          kind: config.kind,
          displayName: config.displayName,
          status: 'available',
          installed: true,
          auth: { status: 'unknown' },
          version: null,
          models: [],
          capabilities: { provider: config.kind, resume: true, features: [] },
          checkedAt: '2026-08-31T01:00:00.000Z',
        }),
      }) as unknown as ProviderAdapter;
    const checkedInstances: Array<[string | undefined, boolean | undefined]> = [];
    const internal = registry as unknown as {
      adapters: Map<ProviderInstanceId, ProviderAdapter>;
      refreshMaintenance(instanceId?: ProviderInstanceId, force?: boolean): Promise<void>;
    };
    for (const config of configs) internal.adapters.set(config.instanceId, createAdapter(config));
    internal.refreshMaintenance = async (instanceId, force) => {
      checkedInstances.push([instanceId, force]);
    };

    await registry.refreshSettings(configs[0]!.instanceId);

    expect(checkedInstances).toEqual([['codex', true]]);
  });

  test('hydrates a cached catalog and retains it when live discovery is empty', async () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
    });
    let applicationSettings = ProviderApplicationSettingsSchema.parse({});
    const storage: any = {
      insertProviderIfMissing: () => undefined,
      upsertProvider: () => undefined,
      listProviders: () => [config],
      deleteProvider: () => false,
      getProviderApplicationSettings: () => applicationSettings,
      saveProviderApplicationSettings: (settings: typeof applicationSettings) =>
        (applicationSettings = settings),
    };
    const registry = new ProviderRegistry(storage, { publish: () => undefined } as never);
    const adapter = {
      kind: config.kind,
      config,
      capabilities: { provider: config.kind, resume: true, features: [] },
      events: { async *[Symbol.asyncIterator]() {} },
      probe: async () => ({
        instanceId: config.instanceId,
        kind: config.kind,
        displayName: config.displayName,
        status: 'error',
        installed: true,
        auth: { status: 'unknown' },
        version: null,
        models: [],
        capabilities: { provider: config.kind, resume: true, features: [] },
        checkedAt: '2026-08-31T01:00:00.000Z',
      }),
    } as unknown as ProviderAdapter;
    const internal = registry as any;
    internal.adapters.set(config.instanceId, adapter);
    storage.getProviderModelCatalog = () => ({
      instanceId: config.instanceId,
      kind: config.kind,
      configFingerprint: internal.modelCatalogFingerprint(config),
      models: [
        {
          id: 'cached-model',
          name: 'Cached Model',
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
      discoveredAt: '2026-08-31T00:00:00.000Z',
    });

    internal.hydrateCachedSnapshot(adapter);
    expect(registry.list()[0]?.models.map(({ id }) => id)).toEqual(['cached-model']);
    expect(registry.list()[0]?.modelsStale).toBe(true);

    const [snapshot] = await registry.refresh(config.instanceId);
    expect(snapshot?.models.map(({ id }) => id)).toEqual(['cached-model']);
  });

  test('marks a cached snapshot checking and non-operational until a live probe succeeds', async () => {
    const config = ProviderInstanceConfigSchema.parse({ ...TEXT_GENERATION_CONFIG });
    const model: ProviderModel = {
      id: 'cached-model',
      name: 'Cached Model',
      isDefault: true,
      reasoningEfforts: [],
      supportsAutoReasoning: false,
      serviceTiers: [],
      availability: 'available',
    };
    let probeStatus: 'ready' | 'error' = 'ready';
    const cachedDefault = { instanceId: config.instanceId, model: model.id };
    const storage: any = {
      listProviders: () => [config],
      getProviderApplicationSettings: () =>
        ProviderApplicationSettingsSchema.parse({ defaultChatModel: cachedDefault }),
      saveProviderApplicationSettings: (settings: unknown) => settings,
    };
    const registry = new ProviderRegistry(storage, { publish: () => undefined } as never);
    const adapter = {
      kind: config.kind,
      config,
      capabilities: { provider: config.kind, resume: true, features: [] },
      probe: async () => ({
        instanceId: config.instanceId,
        kind: config.kind,
        displayName: config.displayName,
        status: probeStatus,
        installed: true,
        auth: { status: probeStatus === 'ready' ? 'authenticated' : 'unknown' },
        version: null,
        models: probeStatus === 'ready' ? [model] : [],
        capabilities: { provider: config.kind, resume: true, features: [] },
        checkedAt: '2026-09-06T00:00:00.000Z',
      }),
    } as unknown as ProviderAdapter;
    const internal = registry as any;
    internal.adapters.set(config.instanceId, adapter);
    internal.advanceAdapterGeneration(config.instanceId);
    storage.getProviderSnapshotCache = () => ({
      instanceId: config.instanceId,
      kind: config.kind,
      configFingerprint: internal.modelCatalogFingerprint(config),
      snapshot: {
        instanceId: config.instanceId,
        kind: config.kind,
        displayName: config.displayName,
        status: 'ready',
        installed: true,
        auth: { status: 'authenticated' },
        version: null,
        models: [model],
        capabilities: { provider: config.kind, resume: true, features: [] },
        checkedAt: '2026-09-05T00:00:00.000Z',
      },
      checkedAt: '2026-09-05T00:00:00.000Z',
    });

    internal.hydrateCachedSnapshot(adapter);
    expect(registry.list()[0]?.status).toBe('checking');
    expect(registry.list()[0]?.modelsStale).toBe(true);
    expect(internal.isKnownSelection({ instanceId: config.instanceId, model: model.id })).toBe(
      true,
    );
    expect(registry.resolveDefaultChatSelection()).toEqual(cachedDefault);
    expect(
      internal.isOperationalSelection({ instanceId: config.instanceId, model: model.id }),
    ).toBe(false);

    await registry.refresh(config.instanceId);
    expect(registry.list()[0]?.modelsStale).toBe(false);
    expect(
      internal.isOperationalSelection({ instanceId: config.instanceId, model: model.id }),
    ).toBe(true);

    probeStatus = 'error';
    await registry.refresh(config.instanceId);
    expect(registry.list()[0]?.models).toEqual([model]);
    expect(registry.list()[0]?.modelsStale).toBe(true);
    expect(registry.resolveDefaultChatSelection()).toEqual(cachedDefault);
    expect(
      internal.isOperationalSelection({ instanceId: config.instanceId, model: model.id }),
    ).toBe(false);
  });

  test('persists the first available model after the first ready Provider probe', async () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
    });
    let applicationSettings = ProviderApplicationSettingsSchema.parse({});
    const registry = new ProviderRegistry(
      {
        insertProviderIfMissing: () => undefined,
        upsertProvider: () => undefined,
        listProviders: () => [config],
        deleteProvider: () => false,
        getProviderApplicationSettings: () => applicationSettings,
        saveProviderApplicationSettings: (settings: typeof applicationSettings) =>
          (applicationSettings = settings),
      } as never,
      { publish: () => undefined } as never,
    );
    const adapter = {
      kind: config.kind,
      config,
      capabilities: { provider: config.kind, resume: true, features: [] },
      events: { async *[Symbol.asyncIterator]() {} },
      probe: async () => ({
        instanceId: config.instanceId,
        kind: config.kind,
        displayName: config.displayName,
        status: 'ready',
        installed: true,
        auth: { status: 'authenticated' },
        version: null,
        models: [
          {
            id: 'first-model',
            name: 'First',
            isDefault: false,
            reasoningEfforts: [],
            serviceTiers: [],
            availability: 'available',
          },
          {
            id: 'default-model',
            name: 'Default',
            isDefault: true,
            reasoningEfforts: ['low', 'high'],
            defaultReasoningEffort: 'high',
            serviceTiers: [],
            availability: 'available',
          },
        ],
        capabilities: { provider: config.kind, resume: true, features: [] },
        checkedAt: '2026-09-02T00:00:00.000Z',
      }),
    } as unknown as ProviderAdapter;
    (registry as unknown as { adapters: Map<ProviderInstanceId, ProviderAdapter> }).adapters.set(
      config.instanceId,
      adapter,
    );

    await registry.refresh(config.instanceId);

    const expectedSelection = {
      instanceId: config.instanceId,
      model: 'default-model',
      options: { reasoningEffort: 'high' },
    };
    expect(applicationSettings.commitMessageModel).toEqual(expectedSelection);
    expect(applicationSettings.defaultChatModel).toEqual(expectedSelection);
  });

  test('does not let a later Provider win the initial selection while an earlier Provider is checking', () => {
    const configs = [
      ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath: 'codex',
      }),
      ProviderInstanceConfigSchema.parse({
        instanceId: 'claude',
        kind: 'claude',
        displayName: 'Claude Code',
        enabled: true,
        binaryPath: 'claude',
      }),
    ];
    const registry = new ProviderRegistry(
      {
        insertProviderIfMissing: () => undefined,
        upsertProvider: () => undefined,
        listProviders: () => configs,
        deleteProvider: () => false,
        getProviderApplicationSettings: () => ProviderApplicationSettingsSchema.parse({}),
        saveProviderApplicationSettings: (settings: unknown) => settings,
      } as never,
      { publish: () => undefined } as never,
    );
    const internal = registry as unknown as {
      snapshots: Map<ProviderInstanceId, unknown>;
      firstSettledOperationalSelection(): { instanceId: ProviderInstanceId; model: string } | null;
    };
    const capabilities = { provider: 'codex', resume: true, features: [] };
    internal.snapshots.set(configs[0]!.instanceId, {
      instanceId: configs[0]!.instanceId,
      kind: 'codex',
      displayName: 'Codex',
      status: 'checking',
      installed: false,
      auth: { status: 'unknown' },
      version: null,
      models: [],
      capabilities,
      checkedAt: '2026-09-02T00:00:00.000Z',
    });
    internal.snapshots.set(configs[1]!.instanceId, {
      instanceId: configs[1]!.instanceId,
      kind: 'claude',
      displayName: 'Claude Code',
      status: 'ready',
      installed: true,
      auth: { status: 'authenticated' },
      version: null,
      models: [
        {
          id: 'claude-ready',
          name: 'Claude Ready',
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities: { ...capabilities, provider: 'claude' },
      checkedAt: '2026-09-02T00:00:00.000Z',
    });
    markSnapshotVerified(registry, configs[1]!.instanceId);

    expect(internal.firstSettledOperationalSelection()).toBeNull();
    internal.snapshots.set(configs[0]!.instanceId, {
      ...(internal.snapshots.get(configs[0]!.instanceId) as object),
      status: 'error',
    });
    markSnapshotSettled(registry, configs[0]!.instanceId);
    expect(internal.firstSettledOperationalSelection()).toEqual({
      instanceId: configs[1]!.instanceId,
      model: 'claude-ready',
    });
  });

  test('moves the persisted commit-message selection when its Provider is disabled', async () => {
    const configs = [
      ProviderInstanceConfigSchema.parse({
        instanceId: 'custom-codex',
        kind: 'codex',
        displayName: 'Custom Codex',
        enabled: true,
        binaryPath: 'codex',
      }),
      ProviderInstanceConfigSchema.parse({
        instanceId: 'claude',
        kind: 'claude',
        displayName: 'Claude Code',
        enabled: true,
        binaryPath: 'claude',
      }),
    ];
    let applicationSettings = ProviderApplicationSettingsSchema.parse({
      defaultChatModel: { instanceId: configs[0]!.instanceId, model: 'gpt-5' },
      commitMessageModel: { instanceId: configs[0]!.instanceId, model: 'gpt-5' },
    });
    const registry = new ProviderRegistry(
      {
        insertProviderIfMissing: () => undefined,
        upsertProvider: (next: (typeof configs)[number]) => {
          const index = configs.findIndex(({ instanceId }) => instanceId === next.instanceId);
          configs[index] = next;
        },
        listProviders: () => configs,
        deleteProvider: () => false,
        getProviderApplicationSettings: () => applicationSettings,
        saveProviderApplicationSettings: (settings: typeof applicationSettings) =>
          (applicationSettings = settings),
      } as never,
      { publish: () => undefined } as never,
    );
    const internal = registry as unknown as {
      adapters: Map<ProviderInstanceId, ProviderAdapter>;
      snapshots: Map<ProviderInstanceId, unknown>;
    };
    internal.adapters.set(configs[0]!.instanceId, {
      dispose: async () => undefined,
    } as ProviderAdapter);
    internal.snapshots.set(configs[1]!.instanceId, {
      instanceId: configs[1]!.instanceId,
      kind: 'claude',
      displayName: 'Claude Code',
      status: 'ready',
      installed: true,
      auth: { status: 'authenticated' },
      version: null,
      models: [
        {
          id: 'claude-ready',
          name: 'Claude Ready',
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities: { provider: 'claude', resume: true, features: [] },
      checkedAt: '2026-09-02T00:00:00.000Z',
    });
    markSnapshotVerified(registry, configs[1]!.instanceId);

    await registry.updateSettings({ instanceId: configs[0]!.instanceId, enabled: false });

    expect(applicationSettings.commitMessageModel).toEqual({
      instanceId: configs[1]!.instanceId,
      model: 'claude-ready',
    });
    expect(applicationSettings.defaultChatModel).toEqual({
      instanceId: configs[0]!.instanceId,
      model: 'gpt-5',
    });
  });

  test('moves both persisted model selections when their Provider is deleted', async () => {
    const setup = createDeletionRegistry({
      defaultChatModel: { instanceId: 'custom-codex', model: 'gpt-5' },
      commitMessageModel: { instanceId: 'custom-codex', model: 'gpt-5' },
    });

    const result = await setup.registry.deleteSettings(setup.deletedConfig.instanceId);

    const fallback = {
      instanceId: setup.fallbackConfig.instanceId,
      model: 'claude-ready',
      options: { reasoningEffort: 'high' },
    };
    expect(result.removed).toBeTrue();
    expect(result.settings.defaultChatModel).toEqual(fallback);
    expect(result.settings.commitMessageModel).toEqual(fallback);
  });

  test('moves only the default Chat selection when deleting its Provider', async () => {
    const setup = createDeletionRegistry({
      defaultChatModel: { instanceId: 'custom-codex', model: 'gpt-5' },
      commitMessageModel: {
        instanceId: 'custom-claude',
        model: 'claude-ready',
        options: { reasoningEffort: 'low' },
      },
    });

    await setup.registry.deleteSettings(setup.deletedConfig.instanceId);

    expect(setup.readSettings().defaultChatModel).toEqual({
      instanceId: setup.fallbackConfig.instanceId,
      model: 'claude-ready',
      options: { reasoningEffort: 'high' },
    });
    expect(setup.readSettings().commitMessageModel).toEqual({
      instanceId: setup.fallbackConfig.instanceId,
      model: 'claude-ready',
      options: { reasoningEffort: 'low' },
    });
  });

  test('clears persisted model selections when deleting the last available Provider', async () => {
    const setup = createDeletionRegistry(
      {
        defaultChatModel: { instanceId: 'custom-codex', model: 'gpt-5' },
        commitMessageModel: { instanceId: 'custom-codex', model: 'gpt-5' },
      },
      false,
    );

    await setup.registry.deleteSettings(setup.deletedConfig.instanceId);

    expect(setup.readSettings().defaultChatModel).toBeNull();
    expect(setup.readSettings().commitMessageModel).toBeNull();
  });

  test('preserves the persisted selection while Provider discovery is unsettled', () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
    });
    let applicationSettings = ProviderApplicationSettingsSchema.parse({
      defaultChatModel: { instanceId: 'codex', model: 'gpt-5' },
      commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
    });
    let saveCount = 0;
    const registry = new ProviderRegistry(
      {
        insertProviderIfMissing: () => undefined,
        upsertProvider: () => undefined,
        listProviders: () => [config],
        deleteProvider: () => false,
        getProviderApplicationSettings: () => applicationSettings,
        saveProviderApplicationSettings: (settings: typeof applicationSettings) => {
          saveCount += 1;
          applicationSettings = settings;
          return settings;
        },
      } as never,
      { publish: () => undefined } as never,
    );

    expect(registry.getApplicationSettings().commitMessageModel).toEqual({
      instanceId: config.instanceId,
      model: 'gpt-5',
    });
    expect(saveCount).toBe(0);
    expect(registry.updateApplicationSettings({ checkForUpdates: false }).checkForUpdates).toBe(
      false,
    );
    expect(saveCount).toBe(1);
  });

  test('uses only ready Provider snapshots for the effective commit-message selection', () => {
    const configs = [
      ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath: 'codex',
      }),
      ProviderInstanceConfigSchema.parse({
        instanceId: 'claude',
        kind: 'claude',
        displayName: 'Claude Code',
        enabled: true,
        binaryPath: 'claude',
      }),
    ];
    let applicationSettings = ProviderApplicationSettingsSchema.parse({
      defaultChatModel: { instanceId: 'codex', model: 'cached-model' },
      commitMessageModel: { instanceId: 'codex', model: 'cached-model' },
    });
    const registry = new ProviderRegistry(
      {
        insertProviderIfMissing: () => undefined,
        upsertProvider: () => undefined,
        listProviders: () => configs,
        deleteProvider: () => false,
        getProviderApplicationSettings: () => applicationSettings,
        saveProviderApplicationSettings: (settings: typeof applicationSettings) =>
          (applicationSettings = settings),
      } as never,
      { publish: () => undefined } as never,
    );
    const snapshots = (registry as unknown as { snapshots: Map<ProviderInstanceId, unknown> })
      .snapshots;
    const capabilities = { provider: 'codex', resume: true, features: [] };
    const preferredSnapshot = {
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      status: 'error',
      installed: true,
      auth: { status: 'unknown' },
      version: null,
      models: [
        {
          id: 'cached-model',
          name: 'Cached Model',
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities,
      checkedAt: '2026-08-31T00:00:00.000Z',
    } as const;
    snapshots.set(configs[0]!.instanceId, preferredSnapshot);
    snapshots.set(configs[1]!.instanceId, {
      instanceId: 'claude',
      kind: 'claude',
      displayName: 'Claude Code',
      status: 'ready',
      installed: true,
      auth: { status: 'authenticated' },
      version: null,
      models: [
        {
          id: 'claude-ready',
          name: 'Claude Ready',
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities: { ...capabilities, provider: 'claude' },
      checkedAt: '2026-08-31T00:00:00.000Z',
    });
    markSnapshotVerified(registry, configs[0]!.instanceId);
    markSnapshotVerified(registry, configs[1]!.instanceId);

    expect(
      registry.updateApplicationSettings({
        commitMessageModel: { instanceId: configs[0]!.instanceId, model: 'cached-model' },
      }).commitMessageModel,
    ).toEqual({ instanceId: configs[0]!.instanceId, model: 'cached-model' });
    expect(() =>
      registry.updateApplicationSettings({
        defaultChatModel: {
          instanceId: configs[0]!.instanceId,
          model: 'cached-model',
          options: { reasoningEffort: 'unsupported' },
        },
      }),
    ).toThrow('unavailable');
    expect(
      registry.updateApplicationSettings({ commitMessagePrompt: '   ' }).commitMessagePrompt,
    ).toBe(DEFAULT_COMMIT_MESSAGE_PROMPT);
    for (const status of [
      'checking',
      'unavailable',
      'unauthenticated',
      'incompatible',
      'error',
    ] as const) {
      snapshots.set(configs[0]!.instanceId, { ...preferredSnapshot, status });
      expect(registry.resolveCommitMessageSelection()).toBeNull();
      expect(registry.resolveDefaultChatSelection()).toEqual({
        instanceId: configs[1]!.instanceId,
        model: 'claude-ready',
      });
    }
    snapshots.set(configs[0]!.instanceId, { ...preferredSnapshot, status: 'ready' });
    expect(registry.resolveCommitMessageSelection()).toEqual({
      instanceId: configs[0]!.instanceId,
      model: 'cached-model',
    });
    expect(registry.resolveDefaultChatSelection()).toEqual({
      instanceId: configs[0]!.instanceId,
      model: 'cached-model',
    });
    expect(registry.getApplicationSettings().commitMessageModel).toEqual({
      instanceId: configs[0]!.instanceId,
      model: 'cached-model',
    });
  });

  for (const firstUse of [false, true])
    test(`shares discovery between refresh and first-use Terminal launch (firstUse: ${firstUse})`, async () => {
      let resolveProbe!: (value: unknown) => void;
      let probeCount = 0;
      const probe = new Promise((resolve) => {
        resolveProbe = resolve;
      });
      const adapter = {
        kind: 'codex',
        config: TEXT_GENERATION_CONFIG,
        capabilities: { provider: 'codex', resume: true, features: [] },
        probe: () => {
          probeCount += 1;
          return probe;
        },
      } as unknown as ProviderAdapter;
      const registry = new ProviderRegistry(
        {
          listProviders: () => [TEXT_GENERATION_CONFIG],
          getProviderApplicationSettings: () => ProviderApplicationSettingsSchema.parse({}),
          saveProviderApplicationSettings: (settings: unknown) => settings,
        } as never,
        { publish: () => undefined } as never,
      );
      (registry as unknown as { adapters: Map<ProviderInstanceId, ProviderAdapter> }).adapters.set(
        TEXT_GENERATION_CONFIG.instanceId,
        adapter,
      );

      const first = firstUse
        ? registry.prepareTerminalProvider(TEXT_GENERATION_CONFIG.instanceId)
        : registry.refresh(TEXT_GENERATION_CONFIG.instanceId);
      const second = registry.refresh(TEXT_GENERATION_CONFIG.instanceId);
      let launched = false;
      const launch = registry
        .prepareTerminalLaunch(TEXT_GENERATION_CONFIG.instanceId, '/workspace')
        .then((value) => {
          launched = true;
          return value;
        });
      await Promise.resolve();
      expect(launched).toBeFalse();
      expect(probeCount).toBe(1);
      resolveProbe({
        instanceId: TEXT_GENERATION_CONFIG.instanceId,
        kind: 'codex',
        displayName: 'Codex',
        status: 'ready',
        installed: true,
        auth: { status: 'authenticated' },
        version: '1.0.0',
        models: [],
        capabilities: adapter.capabilities,
        checkedAt: '2026-09-05T00:00:00.000Z',
      });
      await Promise.all([first, second]);
      expect(await launch).toMatchObject({ agent: 'codex', executable: 'codex' });
      expect(probeCount).toBe(1);
    });

  test('startup probes the active managed account and makes its CLI launchable', async () => {
    const config = TEXT_GENERATION_CONFIG;
    const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
    let baseProbes = 0;
    let managedProbes = 0;
    const base = {
      config,
      probe: async () => {
        baseProbes++;
      },
    } as unknown as ProviderAdapter;
    const managed = {
      config,
      probe: async () => {
        managedProbes++;
        return {
          instanceId: config.instanceId,
          kind: config.kind,
          displayName: config.displayName,
          status: 'ready',
          installed: true,
          auth: { status: 'authenticated' },
          version: '1.0.0',
          models: [],
          capabilities: { provider: 'codex', resume: true, features: [] },
          checkedAt: new Date().toISOString(),
        };
      },
    } as unknown as ProviderAdapter;
    const registry = new ProviderRegistry(
      {
        listProviders: () => [config],
        getProviderApplicationSettings: () =>
          ProviderApplicationSettingsSchema.parse({ checkForUpdates: false }),
        saveProviderApplicationSettings: (settings: unknown) => settings,
      } as never,
      { publish: () => undefined } as never,
      undefined,
      undefined,
      undefined,
      { activeAccountId: () => accountId, hasAccount: () => true } as never,
    );
    const internal = registry as unknown as {
      adapters: Map<ProviderInstanceId, ProviderAdapter>;
      accountAdapters: Map<string, ProviderAdapter>;
      accountAdapterIds: WeakMap<ProviderAdapter, typeof accountId>;
    };
    internal.adapters.set(config.instanceId, base);
    internal.accountAdapters.set(`${config.instanceId}\0${accountId}`, managed);
    internal.accountAdapterIds.set(managed, accountId);
    try {
      await registry.startBackground();
      expect(managedProbes).toBe(1);
      expect(baseProbes).toBe(0);
      expect(registry.listSettings()[0]).toMatchObject({
        snapshot: { status: 'ready' },
        terminalLaunchable: true,
      });
      expect(registry.assertTerminalLaunchable(config.instanceId)).toEqual(config);
    } finally {
      registry.stopBackground();
    }
  });

  for (const disabled of [false, true])
    test(`serial startup skips an adapter changed while another probe is pending (disabled: ${disabled})`, async () => {
      const configs = ['first', 'later'].map((instanceId) =>
        ProviderInstanceConfigSchema.parse({ ...TEXT_GENERATION_CONFIG, instanceId }),
      );
      const snapshot = (config: (typeof configs)[number]) => ({
        instanceId: config.instanceId,
        kind: config.kind,
        displayName: config.displayName,
        status: 'ready',
        installed: true,
        auth: { status: 'authenticated' },
        version: '1.0.0',
        models: [],
        capabilities: { provider: 'codex', resume: true, features: [] },
        checkedAt: new Date().toISOString(),
      });
      let releaseFirst!: () => void;
      let releaseReplacement!: () => void;
      let replacementStarted!: () => void;
      const started = new Promise<void>((resolve) => {
        replacementStarted = resolve;
      });
      let staleProbes = 0;
      let disposed = false;
      const first = {
        config: configs[0],
        probe: () =>
          new Promise((resolve) => {
            releaseFirst = () => resolve(snapshot(configs[0]!));
          }),
      };
      const later = {
        config: configs[1],
        probe: async () => {
          staleProbes++;
          return snapshot(configs[1]!);
        },
        dispose: async () => {
          disposed = true;
        },
      };
      const registry = new ProviderRegistry(
        {
          listProviders: () => configs,
          upsertProvider: (next: (typeof configs)[number]) => {
            configs[1] = next;
          },
          getProviderApplicationSettings: () =>
            ProviderApplicationSettingsSchema.parse({ checkForUpdates: false }),
          saveProviderApplicationSettings: (settings: unknown) => settings,
        } as never,
        { publish: () => undefined } as never,
      );
      const internal = registry as any;
      internal.adapters.set(configs[0]!.instanceId, first);
      internal.adapters.set(configs[1]!.instanceId, later);
      internal.trackEvents = () => {};
      internal.createAdapter = (config: (typeof configs)[number]) => ({
        config,
        probe: () =>
          new Promise((resolve) => {
            releaseReplacement = () => resolve(snapshot(config));
            replacementStarted();
          }),
      });
      const background = registry.startBackground();
      const updating = registry.updateSettings({
        instanceId: configs[1]!.instanceId,
        ...(disabled ? { enabled: false } : { binaryPath: 'replacement-codex' }),
      });
      try {
        if (disabled) await updating;
        else await started;
        expect(disposed).toBe(true);
        releaseFirst();
        await background;
        releaseReplacement?.();
        await updating;
        expect(staleProbes).toBe(0);
        if (!disabled)
          expect(registry.assertTerminalLaunchable(configs[1]!.instanceId).binaryPath).toBe(
            'replacement-codex',
          );
        else expect(internal.adapters.has(configs[1]!.instanceId)).toBe(false);
      } finally {
        releaseFirst?.();
        releaseReplacement?.();
        registry.stopBackground();
        await Promise.allSettled([background, updating]);
      }
    });

  test('does not let a stale probe verify a replacement adapter generation', async () => {
    let resolveProbe!: (value: unknown) => void;
    const adapter = {
      kind: 'codex',
      config: TEXT_GENERATION_CONFIG,
      capabilities: { provider: 'codex', resume: true, features: [] },
      probe: () =>
        new Promise((resolve) => {
          resolveProbe = resolve;
        }),
    } as unknown as ProviderAdapter;
    const registry = new ProviderRegistry(
      {
        listProviders: () => [TEXT_GENERATION_CONFIG],
        getProviderApplicationSettings: () => ProviderApplicationSettingsSchema.parse({}),
        saveProviderApplicationSettings: (settings: unknown) => settings,
      } as never,
      { publish: () => undefined } as never,
    );
    const internal = registry as any;
    internal.adapters.set(TEXT_GENERATION_CONFIG.instanceId, adapter);
    const refresh = registry.refresh(TEXT_GENERATION_CONFIG.instanceId);
    internal.advanceAdapterGeneration(TEXT_GENERATION_CONFIG.instanceId);

    resolveProbe({
      instanceId: TEXT_GENERATION_CONFIG.instanceId,
      kind: 'codex',
      displayName: 'Codex',
      status: 'ready',
      installed: true,
      auth: { status: 'authenticated' },
      version: '1.0.0',
      models: [
        {
          id: 'gpt-5',
          name: 'GPT-5',
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities: adapter.capabilities,
      checkedAt: '2026-09-06T00:00:00.000Z',
    });
    await refresh;

    expect(
      internal.isOperationalSelection({
        instanceId: TEXT_GENERATION_CONFIG.instanceId,
        model: 'gpt-5',
      }),
    ).toBe(false);
    expect(internal.verifiedAdapterGenerations.has(TEXT_GENERATION_CONFIG.instanceId)).toBe(false);
  });

  test('updates display name without disposing or probing an unchanged adapter', async () => {
    const configs = [ProviderInstanceConfigSchema.parse({ ...TEXT_GENERATION_CONFIG })];
    let disposeCount = 0;
    let probeCount = 0;
    const adapter = {
      kind: 'codex',
      config: configs[0],
      capabilities: { provider: 'codex', resume: true, features: [] },
      dispose: async () => {
        disposeCount += 1;
      },
      probe: async () => {
        probeCount += 1;
        throw new Error('unexpected probe');
      },
    } as unknown as ProviderAdapter;
    const registry = new ProviderRegistry(
      {
        upsertProvider: (next: (typeof configs)[number]) => {
          configs[0] = next;
        },
        listProviders: () => configs,
        getProviderApplicationSettings: () => ProviderApplicationSettingsSchema.parse({}),
        saveProviderApplicationSettings: (settings: unknown) => settings,
      } as never,
      { publish: () => undefined } as never,
    );
    (registry as unknown as { adapters: Map<ProviderInstanceId, ProviderAdapter> }).adapters.set(
      configs[0]!.instanceId,
      adapter,
    );

    const result = await registry.updateSettings({
      instanceId: configs[0]!.instanceId,
      displayName: 'Renamed',
    });

    expect(result.config.displayName).toBe('Renamed');
    expect(disposeCount).toBe(0);
    expect(probeCount).toBe(0);
  });

  test('clears stale OpenCode models after a successful empty inventory', async () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'opencode',
      kind: 'opencode',
      displayName: 'OpenCode',
      enabled: true,
      binaryPath: 'opencode',
    });
    const adapter = {
      kind: 'opencode',
      config,
      capabilities: { provider: 'opencode', resume: true, features: [] },
      probe: async () => ({
        instanceId: config.instanceId,
        kind: config.kind,
        displayName: config.displayName,
        status: 'ready',
        installed: true,
        auth: { status: 'not_required' },
        version: '1.0.0',
        models: [],
        capabilities: { provider: 'opencode', resume: true, features: [] },
        checkedAt: '2026-09-05T00:00:00.000Z',
      }),
    } as unknown as ProviderAdapter;
    const registry = new ProviderRegistry(
      {
        listProviders: () => [config],
        getProviderApplicationSettings: () => ProviderApplicationSettingsSchema.parse({}),
        saveProviderApplicationSettings: (settings: unknown) => settings,
      } as never,
      { publish: () => undefined } as never,
    );
    const internal = registry as unknown as {
      adapters: Map<ProviderInstanceId, ProviderAdapter>;
      snapshots: Map<ProviderInstanceId, any>;
    };
    internal.adapters.set(config.instanceId, adapter);
    internal.snapshots.set(config.instanceId, {
      ...(await adapter.probe(new AbortController().signal)),
      models: [
        {
          id: 'stale/model',
          name: 'Stale',
          isDefault: true,
          reasoningEfforts: [],
          serviceTiers: [],
          availability: 'available',
        },
      ],
    });

    await registry.refresh(config.instanceId);

    expect(internal.snapshots.get(config.instanceId)?.models).toEqual([]);
  });
});

test('title preference is retained when its Provider is deleted, without choosing another Provider', async () => {
  const preferred = { instanceId: ProviderInstanceIdSchema.parse('custom-codex'), model: 'gpt-5' };
  const setup = createDeletionRegistry({ chatTitleModel: preferred });
  await setup.registry.deleteSettings(setup.deletedConfig.instanceId);
  expect(setup.readSettings().chatTitleModel).toEqual(preferred);
  expect(
    setup.registry.resolveChatTitleSelection({
      instanceId: setup.fallbackConfig.instanceId,
      model: 'claude-ready',
    }),
  ).toBeNull();
  setup.registry.updateApplicationSettings({ chatTitleModel: null });
  expect(
    setup.registry.resolveChatTitleSelection({
      instanceId: setup.fallbackConfig.instanceId,
      model: 'claude-ready',
    })?.model,
  ).toBe('claude-ready');
});

test('title preference validates models and preserves explicitly selected effort', () => {
  const setup = createDeletionRegistry({});
  const selection = {
    instanceId: setup.fallbackConfig.instanceId,
    model: 'claude-ready',
    options: { reasoningEffort: 'low' },
  };
  expect(
    setup.registry.updateApplicationSettings({ chatTitleModel: selection }).chatTitleModel,
  ).toEqual(selection);
  expect(setup.registry.resolveChatTitleSelection()).toEqual(selection);
  expect(() =>
    setup.registry.updateApplicationSettings({
      chatTitleModel: { ...selection, model: 'missing' },
    }),
  ).toThrow('unavailable');
  expect(setup.readSettings().chatTitleModel).toEqual(selection);
});

test.each(['claude', 'codex', 'opencode', 'pi'] as const)(
  '%s terminal preferences survive settings reload and never apply to recovery',
  async (kind) => {
    let config = ProviderInstanceConfigSchema.parse({
      instanceId: kind,
      kind,
      displayName: kind,
      enabled: false,
      binaryPath: kind,
      launchArgs: kind === 'claude' ? ['--verbose', '--dangerously-skip-permissions'] : [],
      ...(kind === 'opencode' ? { serverUrl: 'http://127.0.0.1:4096' } : {}),
    });
    const storage = {
      listProviders: () => [config],
      upsertProvider: (next: typeof config) => {
        config = ProviderInstanceConfigSchema.parse(JSON.parse(JSON.stringify(next)));
      },
      getProviderApplicationSettings: () => ProviderApplicationSettingsSchema.parse({}),
    };
    const create = () => {
      const registry = new ProviderRegistry(storage as never, { publish() {} } as never);
      spyOn(registry, 'assertTerminalLaunchable').mockImplementation(() => config);
      return registry;
    };
    const registry = create();
    const requiredArgs =
      kind === 'opencode' ? ['attach', 'http://127.0.0.1:4096/', '--dir', '/workspace'] : [];
    const defaults =
      kind === 'claude'
        ? ['--dangerously-skip-permissions', '--verbose']
        : kind === 'codex'
          ? ['--dangerously-bypass-approvals-and-sandbox']
          : [];
    expect(registry.listSettings()[0]?.config.terminalLaunchArgs).toEqual(defaults);
    expect(registry.resolveTerminalLaunch(config.instanceId, '/workspace').args).toEqual([
      ...requiredArgs,
      ...defaults,
    ]);
    expect(
      registry.resolveTerminalLaunch(config.instanceId, '/workspace', undefined, 'resume').args,
    ).toEqual(requiredArgs);

    // Saving unrelated settings freezes legacy defaults independently of Chat flags.
    await registry.updateSettings({ instanceId: config.instanceId, displayName: 'Renamed' });
    expect(config.terminalLaunchArgs).toEqual(defaults);
    if (kind === 'claude') {
      await registry.updateSettings({ instanceId: config.instanceId, launchArgs: ['--debug'] });
      expect(config.terminalLaunchArgs).toEqual(defaults);
    }
    const chatArgs = [...config.launchArgs];
    const custom = ['--model', 'name with spaces', '$(echo untouched)', '--config=value'];
    await registry.updateSettings({ instanceId: config.instanceId, terminalLaunchArgs: custom });
    expect(config.launchArgs).toEqual(chatArgs);
    const reloaded = create();
    expect(reloaded.listSettings()[0]?.config.terminalLaunchArgs).toEqual(custom);
    expect(reloaded.resolveTerminalLaunch(config.instanceId, '/workspace').args).toEqual([
      ...requiredArgs,
      ...custom,
    ]);
    expect(
      reloaded.resolveTerminalLaunch(config.instanceId, '/workspace', undefined, 'resume').args,
    ).toEqual(requiredArgs);
    await reloaded.updateSettings({ instanceId: config.instanceId, terminalLaunchArgs: [] });
    expect(create().resolveTerminalLaunch(config.instanceId, '/workspace').args).toEqual(
      requiredArgs,
    );
    expect(create().listSettings()[0]?.config.terminalLaunchArgs).toEqual([]);
    await expect(
      reloaded.updateSettings({
        instanceId: config.instanceId,
        terminalLaunchArgs: ['bad\0argument'],
      }),
    ).rejects.toThrow();
  },
);
