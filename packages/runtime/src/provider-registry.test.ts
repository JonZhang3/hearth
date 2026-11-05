import {
  type ProviderInstanceId,
  type ProviderModel,
  type ProviderRuntimeEvent,
} from '@hearth/contracts';
import { describe, expect, spyOn, test } from 'bun:test';

import {
  ProviderAccountIdSchema,
  ProviderApplicationSettingsSchema,
  ProviderInstanceConfigSchema,
  ProviderInstanceIdSchema,
} from '@hearth/contracts';

import type { ProviderAdapter } from './provider-adapter';
import { ProviderRegistry } from './provider-registry';

const TEXT_GENERATION_CONFIG = ProviderInstanceConfigSchema.parse({
  instanceId: 'codex',
  kind: 'codex',
  displayName: 'Codex',
  enabled: true,
  binaryPath: 'codex',
});

test('installation rejects a confirmed missing CLI without treating an inconclusive readiness probe as installation failure', async () => {
  const registry = createTextGenerationRegistry({
    config: TEXT_GENERATION_CONFIG,
  } as ProviderAdapter);
  const result = {
    instanceId: TEXT_GENERATION_CONFIG.instanceId,
    action: 'install' as const,
    stdout: '',
    stderr: '',
  };
  const execute = spyOn((registry as any).maintenance, 'execute').mockImplementation(
    async (_resolutionId: string, onStart: (instanceId: ProviderInstanceId) => void) => {
      onStart(result.instanceId);
      return result;
    },
  );
  const refresh = spyOn(registry, 'refresh').mockResolvedValue([
    {
      instanceId: result.instanceId,
      kind: 'codex',
      installed: false,
      status: 'unavailable',
    } as any,
  ]);
  const settings = spyOn(registry, 'getApplicationSettings').mockReturnValue(
    ProviderApplicationSettingsSchema.parse({ checkForUpdates: false }),
  );
  try {
    await expect(registry.executeMaintenance('test-resolution' as never)).rejects.toThrow(
      'configured Provider executable is still unavailable',
    );
    refresh.mockResolvedValue([
      {
        instanceId: result.instanceId,
        kind: 'codex',
        installed: false,
        status: 'error',
        message: 'Provider probe timed out.',
      } as any,
    ]);
    await expect(registry.executeMaintenance('test-resolution' as never)).resolves.toEqual(result);
    refresh.mockResolvedValue([
      {
        instanceId: result.instanceId,
        kind: 'codex',
        installed: true,
        status: 'unauthenticated',
      } as any,
    ]);
    await expect(registry.executeMaintenance('test-resolution' as never)).resolves.toEqual(result);
  } finally {
    execute.mockRestore();
    refresh.mockRestore();
    settings.mockRestore();
  }
});

test('maintenance preserves the last installed state during file replacement and reconciles success or failure', async () => {
  for (const fail of [false, true]) {
    let finishProbe!: (value: any) => void;
    const oldProbe = new Promise<any>((resolve) => {
      finishProbe = resolve;
    });
    let finishUpdate!: () => void;
    const updating = new Promise<void>((resolve) => {
      finishUpdate = resolve;
    });
    let firstProbe = true;
    let finalSnapshot: any;
    const adapter = {
      config: TEXT_GENERATION_CONFIG,
      kind: 'codex',
      capabilities: { provider: 'codex', resume: true, features: [] },
      probe: async () => {
        if (firstProbe) {
          firstProbe = false;
          return oldProbe;
        }
        return finalSnapshot;
      },
    } as unknown as ProviderAdapter;
    const registry = createTextGenerationRegistry(adapter);
    const internal = registry as any;
    const original = internal.snapshots.get(TEXT_GENERATION_CONFIG.instanceId);
    finalSnapshot = { ...original, version: fail ? '1.0.0' : '2.0.0' };
    const published: any[] = [];
    internal.eventBus = { publish: (event: any) => published.push(event) };
    internal.storage.getProviderApplicationSettings = () =>
      ProviderApplicationSettingsSchema.parse({
        checkForUpdates: false,
        defaultChatModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
      });
    const execute = spyOn(internal.maintenance, 'execute').mockImplementation(
      async (_id: string, onStart: (instanceId: ProviderInstanceId) => void) => {
        onStart(TEXT_GENERATION_CONFIG.instanceId);
        await updating;
        if (fail) throw new Error('update failed');
        return {
          instanceId: TEXT_GENERATION_CONFIG.instanceId,
          action: 'update',
          stdout: '',
          stderr: '',
        };
      },
    );
    try {
      const stale = registry.refresh(TEXT_GENERATION_CONFIG.instanceId);
      const maintenance = registry.executeMaintenance('test-resolution' as never);
      const outcome = maintenance.then(
        () => 'success',
        (error: Error) => error.message,
      );
      expect((await registry.refresh(TEXT_GENERATION_CONFIG.instanceId))[0]).toEqual(original);
      finishProbe({ ...original, installed: false, status: 'unavailable', models: [] });
      await stale;
      expect(internal.snapshots.get(TEXT_GENERATION_CONFIG.instanceId)).toEqual(original);
      expect(published).toEqual([]);
      finishUpdate();
      expect(await outcome).toBe(fail ? 'update failed' : 'success');
      expect(internal.snapshots.get(TEXT_GENERATION_CONFIG.instanceId).version).toBe(
        finalSnapshot.version,
      );
      expect(published.some((event) => event.payload.snapshot.installed === false)).toBe(false);
    } finally {
      finishProbe(original);
      finishUpdate();
      execute.mockRestore();
    }
  }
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

function markSnapshotVerified(registry: ProviderRegistry, instanceId: ProviderInstanceId): void {
  const internal = registry as any;
  const generation =
    internal.adapterGenerations.get(instanceId) ?? internal.advanceAdapterGeneration(instanceId);
  internal.settledAdapterGenerations.set(instanceId, generation);
  internal.verifiedAdapterGenerations.set(instanceId, generation);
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
