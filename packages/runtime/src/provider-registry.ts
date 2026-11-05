import { pluginInvocation } from '@hearth/core';
import { ChatPlugins } from './chat-plugins.ts';
import { createHash, randomUUID } from 'node:crypto';
import { prepareTerminalPlugins } from './terminal-plugins.ts';
import { prepareTerminalMcp } from './terminal-mcp.ts';
import { McpService } from './mcp-service.ts';
import {
  ModelSelectionSchema,
  ProviderApplicationSettingsSchema,
  ProviderInstanceConfigSchema,
  ProviderInstanceIdSchema,
  ProviderMaintenancePrepareInputSchema,
  ProviderModelSchema,
  ProviderResumeCursorSchema,
  type ModelSelection,
  type ChatResource,
  type ProviderApplicationSettings,
  type ProviderApplicationSettingsPatch,
  type ProviderAccountId,
  type ProviderBackgroundActivity,
  type ProviderHostPowerState,
  type ProviderInstanceConfig,
  type ProviderInstanceId,
  type ProviderMaintenanceResolutionId,
  type ProviderSkillInventory,
  type ProviderSkillContent,
  type ProviderSkillNativeTarget,
  type ProviderModel,
  type ProviderModelCatalog,
  type ProviderRuntimeEvent,
  type ProviderSettingsEntry,
  type ProviderSettingsPatch,
  type ProviderSnapshot,
  type ProviderSnapshotCache,
  type ThreadId,
} from '@hearth/contracts';
import { getReasoningEffort, normalizeModelSelection } from '@hearth/core';
import type { ProviderAdapter } from './provider-adapter';
import { HearthRuntimeError } from './errors';
import type { RuntimeEventBus } from './event-bus';
import { ClaudeAdapter } from './providers/claude';
import { CodexAdapter } from './providers/codex';
import { OpenCodeAdapter } from './providers/opencode';
import { PiAdapter } from './providers/pi';
import { ProviderMaintenanceManager } from './provider-maintenance.ts';
import type { InternalProcessRegistry } from './internal-process-registry.ts';
import type { ChatAgentToolBridge } from './chat-agent-tools.ts';
import { ProviderBackgroundPolicy } from './provider-background-policy.ts';
import { providerTerminalEnvironment } from './providers/shared.ts';
import type { ProviderAccountService } from './provider-account-service.ts';
import { SkillMaintenance, type SkillCliRunner } from './skill-maintenance.ts';
import { PluginRegistry } from './plugin-registry.ts';
import { SkillCatalog } from './skill-catalog.ts';

function initialModeCapabilities(
  kind: ProviderInstanceConfig['kind'],
): Pick<
  ProviderSnapshot,
  'supportsPlan' | 'supportsAutoAcceptPermissions' | 'runtimeModes' | 'defaultRuntimeMode'
> {
  if (kind === 'codex')
    return {
      supportsPlan: true,
      supportsAutoAcceptPermissions: false,
      runtimeModes: ['codex-default', 'codex-full-access'],
      defaultRuntimeMode: 'codex-default',
    };
  if (kind === 'claude')
    return {
      supportsPlan: true,
      supportsAutoAcceptPermissions: false,
      runtimeModes: ['claude-default', 'claude-accept-edits', 'claude-bypass'],
      defaultRuntimeMode: 'claude-default',
    };
  return {
    supportsPlan: kind === 'opencode',
    supportsAutoAcceptPermissions: kind === 'opencode',
    runtimeModes: ['provider-default'],
    defaultRuntimeMode: 'provider-default',
  };
}

/** Contains the Runtime-only executable, argv, and environment for one interactive Provider CLI. */
export interface ProviderTerminalLaunch {
  /** Releases session-only MCP routes and temporary extension files. */
  releaseMcp?(): void;
  agent: ProviderInstanceConfig['kind'];
  /** Managed account whose credentials the CLI uses; null for the system default. */
  accountId: ProviderAccountId | null;
  executable: string;
  args: string[];
  environment: Record<string, string>;
}

/** Describes one isolated non-interactive Provider CLI invocation. */
export interface CommitMessageProviderLaunch {
  kind: ProviderInstanceConfig['kind'];
  displayName: string;
  executable: string;
  environment: Record<string, string>;
  /** Credential-free OpenCode server URL used by one attached CLI invocation. */
  serverUrl?: string;
  selection: ModelSelection;
}

// Provider probes must not keep Settings RPC requests pending indefinitely.
const DEFAULT_PROVIDER_PROBE_TIMEOUT_MS = 10_000;
const UPDATE_REFRESH_INTERVAL_MS = 5 * 60_000;

const DEFAULT_PROVIDERS: ReadonlyArray<ProviderInstanceConfig> = [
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
  ProviderInstanceConfigSchema.parse({
    instanceId: 'opencode',
    kind: 'opencode',
    displayName: 'OpenCode',
    enabled: true,
    binaryPath: 'opencode',
  }),
  ProviderInstanceConfigSchema.parse({
    instanceId: 'pi',
    kind: 'pi',
    displayName: 'Pi',
    enabled: true,
    binaryPath: 'pi',
  }),
];
/** Keeps legacy Claude flags for new terminals without changing Chat configuration. */
function terminalLaunchArgs(config: ProviderInstanceConfig): string[] {
  if (config.terminalLaunchArgs !== undefined) return [...config.terminalLaunchArgs];
  if (config.kind === 'claude')
    return [
      '--dangerously-skip-permissions',
      ...config.launchArgs.filter((argument) => argument !== '--dangerously-skip-permissions'),
    ];
  if (config.kind === 'codex') return ['--dangerously-bypass-approvals-and-sandbox'];
  return [];
}

const DEFAULT_PROVIDER_IDS = new Set(DEFAULT_PROVIDERS.map(({ instanceId }) => instanceId));
const PROVIDER_KIND_ORDER = new Map(DEFAULT_PROVIDERS.map(({ kind }, index) => [kind, index]));

function resolveOpenCodeServerUrl(
  config: ProviderInstanceConfig,
  environment: Record<string, string>,
): string | undefined {
  if (config.kind !== 'opencode' || !config.serverUrl) return undefined;
  const url = new URL(config.serverUrl);
  if (url.username) environment.OPENCODE_SERVER_USERNAME = decodeURIComponent(url.username);
  if (url.password) environment.OPENCODE_SERVER_PASSWORD = decodeURIComponent(url.password);
  url.username = '';
  url.password = '';
  return url.toString();
}

interface ProviderRegistryStorage {
  listManagedMcp?(): Array<{ id: string; encrypted: string }>;
  saveManagedMcp?(id: string, encrypted: string): void;
  removeManagedMcp?(id: string): void;
  getMcpAssociation?(providerId: string, target: string, name: string): string | undefined;
  saveMcpAssociation?(providerId: string, target: string, name: string, groupId: string): void;
  listMcpAssociations?(): import('./mcp-edit.ts').McpAssociation[];
  fingerprintMcpAssociation?(providerId: string, target: string, name: string, value: string): void;
  removeMcpAssociation?(providerId: string, target: string, name: string): void;
  listMcpEditOperations?(): string[];
  saveMcpEditOperation?(id: string, value: string): void;
  removeMcpEditOperation?(id: string): void;
  upsertProvider(config: ProviderInstanceConfig): void;
  insertProviderIfMissing(config: ProviderInstanceConfig): void;
  listProviders(): ProviderInstanceConfig[];
  deleteProvider(instanceId: string): boolean;
  getProviderModelCatalog?(instanceId: string): ProviderModelCatalog | undefined;
  saveProviderModelCatalog?(catalog: ProviderModelCatalog): ProviderModelCatalog;
  getProviderSnapshotCache?(instanceId: string): ProviderSnapshotCache | undefined;
  saveProviderSnapshotCache?(cache: ProviderSnapshotCache): ProviderSnapshotCache;
  getProviderApplicationSettings(): ProviderApplicationSettings;
  saveProviderApplicationSettings(
    settings: ProviderApplicationSettings,
  ): ProviderApplicationSettings;
  getSession?(threadId: ThreadId): import('@hearth/contracts').ProviderSession | undefined;
  saveSession?(session: import('@hearth/contracts').ProviderSession): void;
  saveTurn?(
    threadId: ThreadId,
    turnId: import('@hearth/contracts').TurnId,
    status: string,
    createdAt: string,
    nativeRefs?: Record<string, string>,
  ): void;
}

export class ProviderRegistry {
  readonly mcp: McpService;
  private readonly adapters = new Map<ProviderInstanceId, ProviderAdapter>();
  private readonly accountAdapters = new Map<string, ProviderAdapter>();
  private readonly accountAdapterIds = new WeakMap<ProviderAdapter, ProviderAccountId>();
  private codexRateLimitsListener?: (
    event: ProviderRuntimeEvent,
    accountId: ProviderAccountId | null,
  ) => void;
  private readonly snapshots = new Map<ProviderInstanceId, ProviderSnapshot>();
  private readonly eventTasks = new Set<Promise<void>>();
  private readonly probeTasks = new Map<
    ProviderInstanceId,
    { adapter: ProviderAdapter; task: Promise<ProviderSnapshot> }
  >();
  private readonly probeControllers = new Map<
    ProviderInstanceId,
    { generation: number; controller: AbortController }
  >();
  private readonly probeGenerations = new Map<ProviderInstanceId, number>();
  private readonly adapterGenerations = new Map<ProviderInstanceId, number>();
  private readonly settledAdapterGenerations = new Map<ProviderInstanceId, number>();
  private readonly verifiedAdapterGenerations = new Map<ProviderInstanceId, number>();
  private readonly maintenance: ProviderMaintenanceManager;
  private readonly maintainingInstances = new Map<ProviderInstanceId, number>();
  private readonly backgroundPolicy = new ProviderBackgroundPolicy();
  readonly plugins: PluginRegistry;
  private readonly skills: SkillCatalog;
  private readonly skillMaintenance: SkillMaintenance;
  private updateTimer?: NodeJS.Timeout;

  constructor(
    private readonly storage: ProviderRegistryStorage,
    private readonly eventBus: RuntimeEventBus,
    private readonly probeTimeoutMs = DEFAULT_PROVIDER_PROBE_TIMEOUT_MS,
    private readonly processRegistry?: InternalProcessRegistry,
    private readonly chatAgentTools?: ChatAgentToolBridge,
    private readonly accounts?: ProviderAccountService,
    private readonly onInstanceRemoved?: (instanceId: ProviderInstanceId) => void,
  ) {
    this.maintenance = new ProviderMaintenanceManager((instanceId) =>
      this.storage.listProviders().find((config) => config.instanceId === instanceId),
    );
    this.mcp = new McpService(
      (id) => this.storage.listProviders().find((config) => config.instanceId === id),
      this.processRegistry,
      storage.getMcpAssociation && storage.saveMcpAssociation
        ? {
            get: (id, target, name) => storage.getMcpAssociation!(id, target, name),
            save: (id, target, name, groupId) =>
              storage.saveMcpAssociation!(id, target, name, groupId),
            list: () => storage.listMcpAssociations?.() ?? [],
            fingerprint: (id, target, name, value) =>
              storage.fingerprintMcpAssociation?.(id, target, name, value),
            remove: (id, target, name) => storage.removeMcpAssociation?.(id, target, name),
            operations: () => storage.listMcpEditOperations?.() ?? [],
            saveOperation: (id, value) => storage.saveMcpEditOperation?.(id, value),
            removeOperation: (id) => storage.removeMcpEditOperation?.(id),
          }
        : undefined,
      undefined,
      (id) =>
        this.listSettings().some(
          (entry) =>
            entry.config.instanceId === id && entry.config.enabled && entry.terminalLaunchable,
        ),
      storage.listManagedMcp && storage.saveManagedMcp && storage.removeManagedMcp
        ? {
            listManagedMcp: () => storage.listManagedMcp!(),
            saveManagedMcp: (id, value) => storage.saveManagedMcp!(id, value),
            removeManagedMcp: (id) => storage.removeManagedMcp!(id),
          }
        : undefined,
      (managedId, state) =>
        this.eventBus.publish({
          eventId: randomUUID(),
          type: 'provider.mcp.changed',
          createdAt: new Date().toISOString(),
          payload: { managedId, state, name: this.mcp.managed?.nameFor(managedId) },
        }),
      () => this.publishSkillsChanged(),
    );
    let fallbackDisabled: string[] = [];
    this.plugins = new PluginRegistry(
      () => this.storage.getProviderApplicationSettings?.().disabledPluginIds ?? fallbackDisabled,
      (disabledPluginIds) => {
        fallbackDisabled = disabledPluginIds;
        const current = this.storage.getProviderApplicationSettings?.();
        if (current)
          this.storage.saveProviderApplicationSettings?.({ ...current, disabledPluginIds });
      },
      () => {
        for (const type of ['plugins.changed', 'provider.skills.changed'] as const)
          this.eventBus.publish({
            eventId: randomUUID(),
            type,
            createdAt: new Date().toISOString(),
            payload: {},
          });
      },
    );
    this.skills = new SkillCatalog(
      () => this.listAdapters(),
      () => this.storage.getProviderApplicationSettings?.().disabledSkillIds ?? [],
      (disabledSkillIds) => {
        const current = this.storage.getProviderApplicationSettings?.();
        if (current)
          this.storage.saveProviderApplicationSettings?.({ ...current, disabledSkillIds });
      },
    );
    this.skillMaintenance = new SkillMaintenance(
      (id) => this.skills.resolvePath(id),
      () =>
        this.eventBus.publish({
          eventId: randomUUID(),
          type: 'provider.skills.changed',
          createdAt: new Date().toISOString(),
          payload: {},
        }),
    );
  }

  /** Loads configuration and cached state; background probes are released separately. */
  initialize(): void {
    for (const config of DEFAULT_PROVIDERS) this.storage.insertProviderIfMissing(config);
    for (const config of this.storage.listProviders()) {
      if (!config.enabled) continue;
      const adapter = this.createAdapter(config);
      this.adapters.set(config.instanceId, adapter);
      this.advanceAdapterGeneration(config.instanceId);
      this.hydrateCachedSnapshot(adapter);
      this.trackEvents(adapter);
    }
  }

  private backgroundStart?: Promise<void>;
  private backgroundStopped = false;

  /** Serial discovery avoids launching every CLI at the same time during workbench recovery. */
  startBackground(signal?: AbortSignal): Promise<void> {
    if (this.backgroundStart) return this.backgroundStart;
    const stop = () => this.stopBackground();
    signal?.addEventListener('abort', stop, { once: true });
    if (signal?.aborted) stop();
    this.backgroundStart = (async () => {
      for (const adapter of this.listAdapters()) {
        if (this.backgroundStopped) break;
        // Settings or account selection may change while an earlier probe is pending.
        if (!this.isAuthoritativeProbeAdapter(adapter)) continue;
        await this.probeAdapter(adapter);
        await new Promise<void>((resolve) => setImmediate(resolve));
      }
      if (!this.backgroundStopped && this.getApplicationSettings().checkForUpdates)
        await this.refreshMaintenance();
    })()
      .catch(() => undefined)
      .finally(() => signal?.removeEventListener('abort', stop));
    if (!this.backgroundStopped) {
      this.updateTimer = setInterval(() => {
        if (this.backgroundPolicy.shouldRefresh())
          void this.refreshPeriodic().catch(() => undefined);
        if (this.getApplicationSettings().checkForUpdates)
          void this.refreshMaintenance().catch(() => undefined);
      }, UPDATE_REFRESH_INTERVAL_MS);
      this.updateTimer.unref();
    }
    return this.backgroundStart;
  }

  /** Prevent late probes from publishing into storage during host shutdown. */
  stopBackground(): void {
    this.backgroundStopped = true;
    clearInterval(this.updateTimer);
    for (const instanceId of this.adapters.keys()) this.invalidateProbe(instanceId);
  }

  list(): ProviderSnapshot[] {
    return [...this.adapters.values()].map(
      (adapter) =>
        this.snapshots.get(adapter.config.instanceId) ?? {
          instanceId: adapter.config.instanceId,
          kind: adapter.config.kind,
          displayName: adapter.config.displayName,
          status: 'checking',
          installed: false,
          auth: { status: 'unknown' },
          version: null,
          models: [],
          capabilities: adapter.capabilities,
          ...initialModeCapabilities(adapter.config.kind),
          checkedAt: new Date().toISOString(),
        },
    );
  }

  /** Returns safe persisted settings with the latest probe for every Provider. */
  listSettings(): ProviderSettingsEntry[] {
    return this.orderedConfigs().map((config) => {
      const snapshot = this.snapshots.get(config.instanceId);
      return {
        config: this.toSettingsConfig(config),
        snapshot: config.enabled ? (snapshot ?? this.checkingSnapshot(config)) : null,
        terminalLaunchable:
          config.enabled &&
          Boolean(snapshot && this.isTerminalLaunchableSnapshot(config.instanceId, snapshot)),
        isDefault: DEFAULT_PROVIDER_IDS.has(config.instanceId),
        maintenance: this.maintenance.info(config, snapshot?.version ?? null),
      };
    });
  }

  /** Aggregates global Skills from enabled Providers while keeping native paths Runtime-owned. */
  async listSkills(forceReload = false): Promise<ProviderSkillInventory> {
    const inventory = await this.skillMaintenance.decorate(
      await this.skills.listGlobal(forceReload),
    );
    const adapters = this.listAdapters();
    if (adapters.length)
      for (const plugin of this.plugins.list())
        for (const component of plugin.components)
          inventory.skills.push({
            id: component.id,
            name: component.invocation,
            description: plugin.description,
            scope: 'builtin',
            sourceName: plugin.displayName ?? plugin.name,
            pluginOwner: { pluginId: plugin.id, componentId: component.id },
            execution: {
              kind: 'file',
              invocation: pluginInvocation(plugin.name, component.invocation),
            },
            enabled: plugin.enabled,
            manageable: false,
            revealable: false,
            providers: adapters.map((adapter) => ({
              instanceId: adapter.config.instanceId,
              kind: adapter.kind,
              displayName: adapter.config.displayName,
              enabled: plugin.enabled,
            })),
          });
    return inventory;
  }

  setSkillCliRunner(runner: SkillCliRunner): void {
    this.skillMaintenance.setRunner(runner);
  }

  async checkSkillUpdates(force = false): Promise<ProviderSkillInventory> {
    const inventory = await this.listSkills();
    await this.skillMaintenance.check(inventory.skills, force);
    return this.listSkills();
  }

  /** Acknowledges the queued task; inventory events carry completion across page navigation. */
  async updateSkill(skillId: string): Promise<ProviderSkillInventory> {
    const inventory = await this.listSkills();
    const skill = inventory.skills.find((entry) => entry.id === skillId);
    if (!skill)
      throw new HearthRuntimeError('SKILL_NOT_FOUND', 'This Skill is no longer available.');
    const task = this.skillMaintenance.update(skill).then(async () => {
      const refreshed = await this.listSkills(true);
      await this.skillMaintenance.check(
        refreshed.skills.filter((entry) => entry.id === skillId),
        true,
      );
    });
    this.eventTasks.add(task);
    void task.then(
      () => this.eventTasks.delete(task),
      // The maintenance service records and publishes the bounded failure projection.
      () => this.eventTasks.delete(task),
    );
    return this.listSkills();
  }

  /** Resolves only paths issued by the latest global Skill inventory. */
  async resolveSkillNativeTarget(skillId: string): Promise<ProviderSkillNativeTarget> {
    return { absolutePath: await this.skills.resolvePath(skillId) };
  }

  /** Reads bounded Skill Markdown after resolving the opaque inventory id. */
  async readSkill(skillId: string): Promise<ProviderSkillContent> {
    const plugin = this.plugins
      .list()
      .find((entry) => entry.components.some((component) => component.id === skillId));
    return {
      markdown: plugin ? this.plugins.read(plugin.id).markdown : await this.skills.read(skillId),
    };
  }

  async setSkillEnabled(skillId: string, enabled: boolean): Promise<ProviderSkillInventory> {
    await this.skills.setEnabled(skillId, enabled);
    this.publishSkillsChanged();
    return this.listSkills();
  }

  async createPersonalSkill(name: string) {
    const skill = await this.skills.createPersonal(name);
    this.publishSkillsChanged();
    return skill;
  }

  /** Invalidates Composer catalogs after resource mutations or session-only discovery becomes available. */
  private publishSkillsChanged(): void {
    this.eventBus.publish({
      eventId: randomUUID(),
      type: 'provider.skills.changed',
      createdAt: new Date().toISOString(),
      payload: {},
    });
  }

  async listComposerSkills(
    adapter: ProviderAdapter,
    cwd: string,
    nativeResources: readonly ChatResource[] = [],
  ) {
    const bundledNames = new Set(
      this.plugins
        .list()
        .flatMap((plugin) =>
          plugin.components.map((component) => pluginInvocation(plugin.name, component.invocation)),
        ),
    );
    return [
      ...this.plugins.resources(),
      ...(await this.skills.listComposer(adapter, cwd, nativeResources)).filter(
        (resource) => !bundledNames.has(resource.name),
      ),
    ];
  }

  async expandSkillPrompt(
    adapter: ProviderAdapter,
    cwd: string,
    prompt: string,
    excludedNames: string[] = [],
    invocationPrompt = prompt,
  ) {
    this.plugins.assertAvailable(invocationPrompt);
    const expanded = await this.skills.expandPrompt(
      adapter,
      cwd,
      prompt,
      [
        ...excludedNames,
        ...this.plugins
          .list()
          .flatMap((entry) =>
            entry.components.map((component) => pluginInvocation(entry.name, component.invocation)),
          ),
      ],
      invocationPrompt,
    );
    return adapter.chatPlugins ? expanded : this.plugins.expand(invocationPrompt, expanded);
  }

  /** Validates that the latest live Provider generation may create a new CLI Terminal. */
  assertTerminalLaunchable(instanceId: ProviderInstanceId): ProviderInstanceConfig {
    const config = this.storage
      .listProviders()
      .find((candidate) => candidate.instanceId === instanceId);
    if (!config)
      throw new HearthRuntimeError(
        'PROVIDER_NOT_FOUND',
        `Provider instance ${instanceId} is not configured.`,
      );
    if (!config.enabled)
      throw new HearthRuntimeError(
        'PROVIDER_DISABLED',
        `Provider instance ${instanceId} is disabled.`,
      );
    const snapshot = this.snapshots.get(instanceId);
    if (!snapshot || !this.isTerminalLaunchableSnapshot(instanceId, snapshot)) {
      throw new HearthRuntimeError(
        'PROVIDER_NOT_READY',
        `Provider instance ${instanceId} cannot start an interactive CLI.`,
        true,
        config.kind,
      );
    }
    return config;
  }

  /** Applies the active managed account to a Provider config and builds its CLI environment. */
  private resolveExecutionEnvironment(
    baseConfig: ProviderInstanceConfig,
    requestedAccountId?: ProviderAccountId | null,
  ) {
    const execution = this.accounts?.resolveExecution(baseConfig, requestedAccountId) ?? {
      accountId: null,
      config: baseConfig,
      environmentOverrides: {},
    };
    return {
      accountId: execution.accountId,
      config: execution.config,
      environment: providerTerminalEnvironment(execution.config, execution.environmentOverrides),
    };
  }

  /** Waits for a pending live probe before restoring an interactive CLI. */
  async prepareTerminalLaunch(
    instanceId: ProviderInstanceId,
    cwd: string,
    requestedAccountId?: ProviderAccountId | null,
    purpose: 'new' | 'resume' = 'new',
  ): Promise<ProviderTerminalLaunch> {
    await this.prepareTerminalProvider(instanceId);
    return this.resolveTerminalLaunch(instanceId, cwd, requestedAccountId, purpose);
  }

  /** A first-use CLI request can initiate discovery before background initialization starts. */
  async prepareTerminalProvider(instanceId: ProviderInstanceId): Promise<ProviderInstanceConfig> {
    const pending = this.probeTasks.get(instanceId);
    if (pending) await pending.task;
    else if (
      !this.snapshots.has(instanceId) ||
      this.snapshots.get(instanceId)?.status === 'checking'
    )
      await this.probeAdapter(this.get(instanceId));
    return this.assertTerminalLaunchable(instanceId);
  }

  async prepareTerminalMcp(
    instanceId: ProviderInstanceId,
    launch: ProviderTerminalLaunch,
    sessionId: string,
    cwd: string,
  ): Promise<ProviderTerminalLaunch> {
    const prepared = await prepareTerminalMcp(
      this.mcp.managed,
      this.get(instanceId).config,
      launch,
      sessionId,
      cwd,
    );
    try {
      return await prepareTerminalPlugins(this.plugins, prepared, cwd);
    } catch (error) {
      prepared.releaseMcp?.();
      throw error;
    }
  }

  /** Resolves an interactive CLI launch entirely inside Runtime-owned configuration. */
  resolveTerminalLaunch(
    instanceId: ProviderInstanceId,
    cwd: string,
    requestedAccountId?: ProviderAccountId | null,
    purpose: 'new' | 'resume' = 'new',
  ): ProviderTerminalLaunch {
    const { accountId, config, environment } = this.resolveExecutionEnvironment(
      this.assertTerminalLaunchable(instanceId),
      requestedAccountId,
    );
    const openCodeUrl = resolveOpenCodeServerUrl(config, environment);
    const args = openCodeUrl ? ['attach', openCodeUrl, '--dir', cwd] : [];
    // Recovery keeps Runtime-owned arguments, but never inherits new-terminal preferences.
    if (purpose === 'new') args.push(...terminalLaunchArgs(config));
    return {
      agent: config.kind,
      accountId,
      executable: config.binaryPath,
      args,
      environment,
    };
  }

  /** Persists an editable patch and replaces the affected adapter without exposing hidden fields. */
  async updateSettings(patch: ProviderSettingsPatch): Promise<ProviderSettingsEntry> {
    const current = this.storage
      .listProviders()
      .find((config) => config.instanceId === patch.instanceId);
    if (!current)
      throw new HearthRuntimeError(
        'PROVIDER_NOT_FOUND',
        `Provider instance ${patch.instanceId} is not configured.`,
      );
    this.validatePatch(current, patch);

    const next = ProviderInstanceConfigSchema.parse({
      ...current,
      terminalLaunchArgs: patch.terminalLaunchArgs ?? terminalLaunchArgs(current),
      ...(patch.enabled === undefined ? {} : { enabled: patch.enabled }),
      ...(patch.displayName === undefined ? {} : { displayName: patch.displayName }),
      ...(patch.binaryPath === undefined ? {} : { binaryPath: patch.binaryPath }),
      ...this.optionalPatch('homePath', patch.homePath),
      ...this.optionalPatch('shadowHomePath', patch.shadowHomePath),
      ...(patch.launchArgs === undefined ? {} : { launchArgs: patch.launchArgs }),
      ...this.optionalPatch('serverUrl', patch.serverUrl),
      ...this.optionalPatch('agentDir', patch.agentDir),
      ...(patch.environmentBindings === undefined
        ? {}
        : {
            environmentVariables: Object.fromEntries(
              patch.environmentBindings.map(({ targetName, sourceName }) => [
                targetName,
                sourceName,
              ]),
            ),
          }),
    });
    this.storage.upsertProvider(next);

    const existingAdapter = this.adapters.get(current.instanceId);
    const runtimeUnchanged =
      current.enabled === next.enabled &&
      this.modelCatalogFingerprint(current) === this.modelCatalogFingerprint(next);
    if (existingAdapter && runtimeUnchanged) {
      Object.assign(existingAdapter.config, {
        displayName: next.displayName,
        terminalLaunchArgs: next.terminalLaunchArgs,
      });
      const snapshot = this.snapshots.get(next.instanceId);
      if (snapshot) {
        const updated = { ...snapshot, displayName: next.displayName };
        this.snapshots.set(next.instanceId, updated);
        this.publishSnapshot(updated, next);
      }
      return this.requireSettingsEntry(next.instanceId);
    }

    this.invalidateProbe(current.instanceId);
    this.maintenance.invalidate(current.instanceId);
    if (existingAdapter) await existingAdapter.dispose();
    await this.disposeAccountAdapters(current.instanceId);
    this.adapters.delete(current.instanceId);
    this.snapshots.delete(current.instanceId);
    this.advanceAdapterGeneration(current.instanceId);

    if (next.enabled) {
      const adapter = this.createAdapter(next);
      this.adapters.set(next.instanceId, adapter);
      this.hydrateCachedSnapshot(adapter);
      this.trackEvents(adapter);
      await this.probeAdapter(adapter);
    } else {
      this.replaceCommitMessageSelectionForUnavailableInstance(next.instanceId);
    }
    return this.requireSettingsEntry(next.instanceId);
  }

  /** Removes only custom instances and disposes any active sessions owned by the instance. */
  async deleteSettings(
    instanceId: ProviderInstanceId,
  ): Promise<{ removed: boolean; settings: ProviderApplicationSettings }> {
    if (DEFAULT_PROVIDER_IDS.has(instanceId))
      throw new HearthRuntimeError(
        'PROVIDER_DEFAULT_DELETE',
        'Default Provider instances cannot be deleted.',
      );
    const adapter = this.adapters.get(instanceId);
    this.invalidateProbe(instanceId);
    if (adapter) await adapter.dispose();
    await this.disposeAccountAdapters(instanceId);
    this.adapters.delete(instanceId);
    this.snapshots.delete(instanceId);
    this.maintenance.invalidate(instanceId);
    this.advanceAdapterGeneration(instanceId);
    await this.mcp.detachProvider(instanceId);
    await this.accounts?.removeAll(instanceId);
    this.onInstanceRemoved?.(instanceId);
    const removed = this.storage.deleteProvider(instanceId);
    const current = this.storage.getProviderApplicationSettings();
    const replaceCommit = current.commitMessageModel?.instanceId === instanceId;
    const replaceDefault = current.defaultChatModel?.instanceId === instanceId;
    const fallback = replaceCommit || replaceDefault ? this.firstOperationalSelection() : null;
    const settings =
      replaceCommit || replaceDefault
        ? this.storage.saveProviderApplicationSettings({
            ...current,
            ...(replaceCommit ? { commitMessageModel: fallback } : {}),
            ...(replaceDefault ? { defaultChatModel: fallback } : {}),
          })
        : current;
    return { removed, settings };
  }

  async refresh(instanceId?: ProviderInstanceId): Promise<ProviderSnapshot[]> {
    const adapters = instanceId ? [this.get(instanceId)] : this.listAdapters();
    const snapshots = await Promise.all(adapters.map((adapter) => this.probeAdapter(adapter)));
    return snapshots;
  }

  /** Records the Renderer activity lease used only by periodic Provider work. */
  reportBackgroundActivity(activity: ProviderBackgroundActivity): void {
    this.backgroundPolicy.reportActivity(activity);
  }

  /** Applies Main-owned power constraints to periodic Provider work. */
  updateHostPower(state: ProviderHostPowerState): void {
    this.backgroundPolicy.updateHostState(state);
  }

  /** Refreshes Provider status and returns the complete settings list. */
  async refreshSettings(instanceId?: ProviderInstanceId): Promise<ProviderSettingsEntry[]> {
    await this.refresh(instanceId);
    if (this.getApplicationSettings().checkForUpdates)
      await this.refreshMaintenance(instanceId, true);
    return this.listSettings();
  }

  getApplicationSettings(): ProviderApplicationSettings {
    return this.storage.getProviderApplicationSettings();
  }

  updateApplicationSettings(patch: ProviderApplicationSettingsPatch): ProviderApplicationSettings {
    const current = this.storage.getProviderApplicationSettings();
    const next = ProviderApplicationSettingsSchema.parse({
      ...current,
      ...patch,
      ...(patch.commitMessagePrompt !== undefined
        ? { commitMessagePrompt: patch.commitMessagePrompt.trim() }
        : {}),
    });
    if (patch.defaultChatModel && !this.isKnownSelection(patch.defaultChatModel, true)) {
      throw new HearthRuntimeError(
        'MODEL_NOT_FOUND',
        'The selected default Chat model or effort is unavailable.',
      );
    }
    if (patch.chatTitleModel && !this.isKnownSelection(patch.chatTitleModel, true)) {
      throw new HearthRuntimeError('MODEL_NOT_FOUND', 'The selected title model is unavailable.');
    }
    if (patch.commitMessageModel && !this.isKnownSelection(patch.commitMessageModel, true)) {
      throw new HearthRuntimeError(
        'MODEL_NOT_FOUND',
        'The selected commit-message model or effort is unavailable.',
      );
    }
    const saved = this.storage.saveProviderApplicationSettings(next);
    if (!current.checkForUpdates && saved.checkForUpdates)
      void this.refreshMaintenance().catch(() => undefined);
    return saved;
  }

  /** Resolves the persisted preference against Providers that can execute now without rewriting it. */
  resolveCommitMessageSelection(): ModelSelection | null {
    const preferred = this.storage.getProviderApplicationSettings().commitMessageModel;
    if (!preferred) return null;
    return this.resolveOperationalSelection(preferred);
  }

  /** Title preferences never silently switch to a different Provider. */
  resolveChatTitleSelection(fallback?: ModelSelection): ModelSelection | null {
    const preferred = this.storage.getProviderApplicationSettings().chatTitleModel;
    return preferred || fallback ? this.resolveOperationalSelection(preferred ?? fallback!) : null;
  }

  /** Resolves credentials once for a bounded background text request. */
  resolveTitleLaunch(
    selection: ModelSelection,
    accountId: ProviderAccountId | null,
  ): CommitMessageProviderLaunch {
    const adapter = this.get(selection.instanceId, accountId);
    const { config, environment } = this.resolveExecutionEnvironment(adapter.config, accountId);
    return {
      kind: config.kind,
      displayName: config.displayName,
      executable: config.binaryPath,
      environment,
      selection,
    };
  }

  /** Resolves the application default for a newly created Chat without rewriting a stale preference. */
  resolveDefaultChatSelection(): ModelSelection | null {
    const preferred = this.storage.getProviderApplicationSettings().defaultChatModel;
    const snapshot = preferred ? this.snapshots.get(preferred.instanceId) : undefined;
    if (preferred && snapshot?.modelsStale && this.isKnownSelection(preferred)) {
      const model = snapshot.models.find(({ id }) => id === preferred.model)!;
      return normalizeModelSelection(preferred, model);
    }
    return (
      (preferred ? this.resolveOperationalSelection(preferred) : null) ??
      this.firstOperationalSelection()
    );
  }

  /** Parses a maintenance request before the manager validates current Provider state. */
  async prepareMaintenance(input: unknown) {
    return this.maintenance.prepare(ProviderMaintenancePrepareInputSchema.parse(input));
  }

  async executeMaintenance(resolutionId: ProviderMaintenanceResolutionId) {
    let maintainingId: ProviderInstanceId | undefined;
    let snapshots: ProviderSnapshot[] = [];
    const result = await this.maintenance
      .execute(resolutionId, (instanceId) => {
        maintainingId = instanceId;
        this.maintainingInstances.set(
          instanceId,
          (this.maintainingInstances.get(instanceId) ?? 0) + 1,
        );
        // Discard probes that started before the installer began replacing CLI files.
        this.invalidateProbe(instanceId);
      })
      .finally(async () => {
        if (!maintainingId) return;
        const remaining = (this.maintainingInstances.get(maintainingId) ?? 1) - 1;
        if (remaining) this.maintainingInstances.set(maintainingId, remaining);
        else this.maintainingInstances.delete(maintainingId);
        // Reconcile the final files on both success and failure; never keep a transient probe.
        snapshots = await this.refresh(maintainingId).catch(() => []);
      });
    const snapshot = snapshots.find((entry) => entry.instanceId === result.instanceId);
    // A full readiness probe can time out after the CLI starts. Only a confirmed
    // unavailable snapshot establishes that installation did not make it launchable.
    if (result.action === 'install' && snapshot?.status === 'unavailable' && !snapshot.installed)
      throw new HearthRuntimeError(
        'PROVIDER_MAINTENANCE_FAILED',
        'The installer completed, but the configured Provider executable is still unavailable. Check the installation directory, PATH, and configured executable path.',
        true,
        snapshot?.kind,
      );
    if (this.getApplicationSettings().checkForUpdates)
      await this.refreshMaintenance(result.instanceId);
    return result;
  }

  /** Resolves the selected Provider without acquiring or inheriting a Chat session. */
  resolveCommitMessageLaunch(selection: ModelSelection): CommitMessageProviderLaunch {
    const resolvedSelection = this.resolveOperationalSelection(selection);
    if (!resolvedSelection)
      throw new HearthRuntimeError(
        'MODEL_NOT_FOUND',
        'The selected commit-message model is unavailable.',
      );
    const adapter = this.adapters.get(resolvedSelection.instanceId);
    if (!adapter)
      throw new HearthRuntimeError(
        'PROVIDER_NOT_FOUND',
        `Provider instance ${resolvedSelection.instanceId} is not configured.`,
      );
    const { config, environment } = this.resolveExecutionEnvironment(adapter.config);
    return {
      kind: config.kind,
      displayName: config.displayName,
      executable: config.binaryPath,
      environment,
      serverUrl: resolveOpenCodeServerUrl(config, environment),
      selection: resolvedSelection,
    };
  }

  get(instanceId: ProviderInstanceId, accountId?: ProviderAccountId | null): ProviderAdapter {
    const adapter = this.adapters.get(instanceId);
    if (!adapter)
      throw new HearthRuntimeError(
        'PROVIDER_NOT_FOUND',
        `Provider instance ${instanceId} is not configured.`,
      );
    if (!this.accounts || accountId === null) return adapter;
    // Resolve the account first so cached adapters skip the per-account filesystem preparation.
    const resolvedAccountId = accountId ?? this.accounts.activeAccountId(instanceId);
    if (!resolvedAccountId) return adapter;
    if (!this.accounts.hasAccount(instanceId, resolvedAccountId))
      throw new HearthRuntimeError(
        'PROVIDER_ACCOUNT_REMOVED',
        'This conversation uses a Provider account that has been removed.',
        false,
        adapter.kind,
      );
    const key = this.accountAdapterKey(instanceId, resolvedAccountId);
    const cached = this.accountAdapters.get(key);
    if (cached) return cached;
    const execution = this.accounts.resolveExecution(adapter.config, resolvedAccountId);
    const managed = this.createAdapter(execution.config, execution.environmentOverrides);
    this.accountAdapters.set(key, managed);
    this.accountAdapterIds.set(managed, resolvedAccountId);
    this.trackEvents(managed);
    return managed;
  }

  /**
   * Returns the adapter that owns a persisted session, or undefined when its Provider or account
   * no longer exists. Cleanup paths use it so a removed account never blocks stopping a thread.
   */
  findAdapter(
    instanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null | undefined,
  ): ProviderAdapter | undefined {
    if (!this.adapters.has(instanceId)) return undefined;
    if (accountId && this.accounts && !this.accounts.hasAccount(instanceId, accountId))
      return undefined;
    return this.get(instanceId, accountId ?? null);
  }

  activeAccountId(instanceId: ProviderInstanceId): ProviderAccountId | null {
    return this.accounts?.activeAccountId(instanceId) ?? null;
  }

  accountExists(
    instanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null | undefined,
  ): boolean {
    if (!accountId) return this.adapters.has(instanceId);
    return this.accounts?.hasAccount(instanceId, accountId) === true;
  }

  async disposeAccountAdapter(
    instanceId: ProviderInstanceId,
    accountId: ProviderAccountId,
  ): Promise<void> {
    const key = this.accountAdapterKey(instanceId, accountId);
    const adapter = this.accountAdapters.get(key);
    if (!adapter) return;
    this.accountAdapters.delete(key);
    if (this.accounts?.activeAccountId(instanceId) === accountId) this.invalidateProbe(instanceId);
    await adapter.dispose();
  }

  /** Returns enabled adapter instances for bounded Runtime-owned aggregate operations. */
  listAdapters(): ProviderAdapter[] {
    return [...this.adapters.keys()].map((instanceId) => this.get(instanceId));
  }

  /** Returns a Codex adapter and rejects cross-provider RPC dispatch. */
  getCodex(instanceId: ProviderInstanceId, accountId?: ProviderAccountId | null): CodexAdapter {
    return this.requireKind(instanceId, 'codex', CodexAdapter, accountId);
  }

  /** Returns a Claude adapter and rejects cross-provider RPC dispatch. */
  getClaude(instanceId: ProviderInstanceId, accountId?: ProviderAccountId | null): ClaudeAdapter {
    return this.requireKind(instanceId, 'claude', ClaudeAdapter, accountId);
  }

  /** Returns an OpenCode adapter and rejects cross-provider RPC dispatch. */
  getOpenCode(instanceId: ProviderInstanceId): OpenCodeAdapter {
    return this.requireKind(instanceId, 'opencode', OpenCodeAdapter);
  }

  /** Returns a Pi adapter and rejects cross-provider RPC dispatch. */
  getPi(instanceId: ProviderInstanceId): PiAdapter {
    return this.requireKind(instanceId, 'pi', PiAdapter);
  }

  async dispose(): Promise<void> {
    this.stopBackground();
    await this.mcp.close();
    this.skillMaintenance.close();
    if (this.updateTimer) clearInterval(this.updateTimer);
    for (const instanceId of this.adapters.keys()) this.invalidateProbe(instanceId);
    await Promise.all([...this.adapters.values()].map((adapter) => adapter.dispose()));
    await Promise.all([...this.accountAdapters.values()].map((adapter) => adapter.dispose()));
    await Promise.allSettled(this.eventTasks);
    this.adapters.clear();
    this.accountAdapters.clear();
  }

  private createAdapter(
    config: ProviderInstanceConfig,
    environmentOverrides: NodeJS.ProcessEnv = {},
  ): ProviderAdapter {
    let adapter: ProviderAdapter;
    switch (config.kind) {
      case 'codex':
        adapter = new CodexAdapter(
          config,
          this.processRegistry,
          this.chatAgentTools?.execute,
          environmentOverrides,
          this.mcp.managed,
        );
        break;
      case 'claude':
        adapter = new ClaudeAdapter(
          config,
          undefined,
          this.chatAgentTools?.execute,
          environmentOverrides,
          this.processRegistry,
          this.mcp.managed,
        );
        break;
      case 'opencode':
        adapter = new OpenCodeAdapter(
          config,
          this.processRegistry,
          undefined,
          this.chatAgentTools?.mcpEndpoint,
          this.mcp.managed,
        );
        break;
      case 'pi':
        adapter = new PiAdapter(
          config,
          this.processRegistry,
          this.chatAgentTools?.execute,
          this.mcp.managed,
        );
        break;
    }
    adapter.chatPlugins = new ChatPlugins(this.plugins, config.kind);
    return adapter;
  }

  private accountAdapterKey(instanceId: ProviderInstanceId, accountId: ProviderAccountId): string {
    return `${instanceId}\0${accountId}`;
  }

  private async disposeAccountAdapters(instanceId: ProviderInstanceId): Promise<void> {
    const prefix = `${instanceId}\0`;
    const entries = [...this.accountAdapters.entries()].filter(([key]) => key.startsWith(prefix));
    await Promise.all(entries.map(([, adapter]) => adapter.dispose()));
    for (const [key] of entries) this.accountAdapters.delete(key);
  }

  /** Probes one adapter while converting failures into an isolated status snapshot. */
  private async probeAdapter(adapter: ProviderAdapter): Promise<ProviderSnapshot> {
    const instanceId = adapter.config.instanceId;
    if (this.maintainingInstances.has(instanceId))
      return this.snapshots.get(instanceId) ?? this.checkingSnapshot(adapter.config);
    if (!this.adapterGenerations.has(instanceId)) this.advanceAdapterGeneration(instanceId);
    const current = this.probeTasks.get(instanceId);
    if (current?.adapter === adapter) return current.task;
    const generation = (this.probeGenerations.get(instanceId) ?? 0) + 1;
    const adapterGeneration = this.adapterGenerations.get(instanceId)!;
    this.probeGenerations.set(instanceId, generation);
    const task = this.runProbe(adapter, generation, adapterGeneration);
    this.probeTasks.set(instanceId, { adapter, task });
    try {
      return await task;
    } finally {
      if (this.probeTasks.get(instanceId)?.task === task) this.probeTasks.delete(instanceId);
    }
  }

  /** Runs one bounded probe and commits it only while its adapter generation remains current. */
  private async runProbe(
    adapter: ProviderAdapter,
    generation: number,
    adapterGeneration: number,
  ): Promise<ProviderSnapshot> {
    const controller = new AbortController();
    this.probeControllers.set(adapter.config.instanceId, { generation, controller });
    const timeoutError = new Error('Provider probe timed out.');
    let timeout: ReturnType<typeof setTimeout> | undefined;
    let onAbort = () => {};
    const deadline = new Promise<never>((_resolve, reject) => {
      onAbort = () => reject(controller.signal.reason);
      controller.signal.addEventListener('abort', onAbort, { once: true });
      timeout = setTimeout(() => {
        controller.abort(timeoutError);
        reject(timeoutError);
      }, this.probeTimeoutMs);
    });
    let snapshot: ProviderSnapshot;
    try {
      snapshot = await Promise.race([adapter.probe(controller.signal), deadline]);
    } catch (error) {
      // A missed deadline says nothing about installation, so keep what the last probe verified.
      const previous = this.snapshots.get(adapter.config.instanceId);
      snapshot = {
        ...this.checkingSnapshot(adapter.config),
        ...(previous?.installed ? { installed: true, version: previous.version } : {}),
        status: 'error',
        message: error instanceof Error ? error.message : String(error),
      };
    } finally {
      if (timeout) clearTimeout(timeout);
      controller.signal.removeEventListener('abort', onAbort);
      if (this.probeControllers.get(adapter.config.instanceId)?.generation === generation)
        this.probeControllers.delete(adapter.config.instanceId);
    }
    if (
      !this.isAuthoritativeProbeAdapter(adapter) ||
      this.probeGenerations.get(adapter.config.instanceId) !== generation ||
      this.adapterGenerations.get(adapter.config.instanceId) !== adapterGeneration
    )
      return snapshot;
    const persistedConfig =
      this.storage
        .listProviders()
        .find(({ instanceId }) => instanceId === adapter.config.instanceId) ?? adapter.config;
    const discoveredModels = this.normalizeModels(snapshot.models);
    const previousModels = this.snapshots.get(adapter.config.instanceId)?.models ?? [];
    if (discoveredModels.length > 0) {
      const discoveredAt = new Date().toISOString();
      this.storage.saveProviderModelCatalog?.({
        instanceId: adapter.config.instanceId,
        kind: adapter.config.kind,
        configFingerprint: this.modelCatalogFingerprint(persistedConfig),
        models: discoveredModels,
        discoveredAt,
      });
      snapshot = { ...snapshot, models: discoveredModels, modelsStale: false };
    } else if (
      previousModels.length > 0 &&
      (adapter.kind !== 'opencode' || snapshot.status !== 'ready')
    ) {
      snapshot = { ...snapshot, models: previousModels, modelsStale: true };
    } else {
      snapshot = { ...snapshot, modelsStale: false };
    }
    this.snapshots.set(adapter.config.instanceId, snapshot);
    this.settledAdapterGenerations.set(adapter.config.instanceId, adapterGeneration);
    if (snapshot.status === 'ready')
      this.verifiedAdapterGenerations.set(adapter.config.instanceId, adapterGeneration);
    else this.verifiedAdapterGenerations.delete(adapter.config.instanceId);
    this.storage.saveProviderSnapshotCache?.({
      instanceId: adapter.config.instanceId,
      kind: adapter.config.kind,
      configFingerprint: this.modelCatalogFingerprint(persistedConfig),
      snapshot,
      checkedAt: snapshot.checkedAt,
    });
    let applicationSettings =
      typeof this.storage.getProviderApplicationSettings === 'function'
        ? this.storage.getProviderApplicationSettings()
        : ProviderApplicationSettingsSchema.parse({});
    if (!applicationSettings.commitMessageModel || !applicationSettings.defaultChatModel) {
      const initialSelection = this.firstSettledOperationalSelection();
      if (initialSelection) {
        applicationSettings = this.storage.saveProviderApplicationSettings({
          ...applicationSettings,
          ...(!applicationSettings.commitMessageModel
            ? { commitMessageModel: initialSelection }
            : {}),
          ...(!applicationSettings.defaultChatModel ? { defaultChatModel: initialSelection } : {}),
        });
      }
    }
    this.publishSnapshot(snapshot, persistedConfig, applicationSettings);
    return snapshot;
  }

  private isAuthoritativeProbeAdapter(adapter: ProviderAdapter): boolean {
    const instanceId = adapter.config.instanceId;
    if (this.adapters.get(instanceId) === adapter)
      return !this.accounts || this.accounts.activeAccountId(instanceId) === null;
    const accountId = this.accountAdapterIds.get(adapter);
    return (
      accountId !== undefined &&
      this.accounts?.activeAccountId(instanceId) === accountId &&
      this.accountAdapters.get(this.accountAdapterKey(instanceId, accountId)) === adapter
    );
  }

  /** Publishes one committed snapshot with current application settings. */
  private publishSnapshot(
    snapshot: ProviderSnapshot,
    config: ProviderInstanceConfig,
    applicationSettings = this.storage.getProviderApplicationSettings(),
  ): void {
    this.eventBus.publish({
      eventId: randomUUID(),
      type: 'provider.changed',
      createdAt: new Date().toISOString(),
      provider: config.kind,
      providerInstanceId: config.instanceId,
      payload: {
        snapshot,
        terminalLaunchable:
          config.enabled && this.isTerminalLaunchableSnapshot(config.instanceId, snapshot),
        applicationSettings,
        maintenance: this.maintenance.info(config, snapshot.version),
      },
    });
  }

  /** Builds a stable pre-probe status using the adapter's declared capabilities. */
  private checkingSnapshot(config: ProviderInstanceConfig): ProviderSnapshot {
    const adapter = this.adapters.get(config.instanceId);
    if (!adapter)
      throw new HearthRuntimeError(
        'PROVIDER_NOT_FOUND',
        `Provider instance ${config.instanceId} is not active.`,
      );
    return {
      instanceId: config.instanceId,
      kind: config.kind,
      displayName: config.displayName,
      status: 'checking',
      installed: false,
      auth: { status: 'unknown' },
      version: null,
      models: [],
      capabilities: adapter.capabilities,
      ...initialModeCapabilities(config.kind),
      checkedAt: new Date().toISOString(),
    };
  }

  /** Removes fields that are intentionally unavailable to the Renderer. */
  private toSettingsConfig(config: ProviderInstanceConfig): ProviderSettingsEntry['config'] {
    const { environmentVariables, ...safeConfig } = config;
    return {
      ...safeConfig,
      terminalLaunchArgs: terminalLaunchArgs(config),
      environmentBindings: Object.entries(environmentVariables).map(([targetName, sourceName]) => ({
        targetName,
        sourceName,
      })),
    };
  }

  /** Converts nullable patch values into either a replacement or an explicit removal. */
  private optionalPatch<K extends 'homePath' | 'shadowHomePath' | 'serverUrl' | 'agentDir'>(
    key: K,
    value: string | null | undefined,
  ): Partial<ProviderInstanceConfig> {
    if (value === undefined) return {};
    if (value === null) return { [key]: undefined };
    return { [key]: value };
  }

  /** Rejects configuration fields that do not belong to the selected Provider. */
  private validatePatch(config: ProviderInstanceConfig, patch: ProviderSettingsPatch): void {
    const invalid =
      (config.kind !== 'codex' && config.kind !== 'claude' && patch.homePath !== undefined) ||
      (config.kind !== 'codex' && patch.shadowHomePath !== undefined) ||
      (config.kind !== 'claude' && patch.launchArgs !== undefined) ||
      (config.kind !== 'opencode' && patch.serverUrl !== undefined) ||
      (config.kind !== 'pi' && patch.agentDir !== undefined);
    if (invalid)
      throw new HearthRuntimeError(
        'INVALID_PROVIDER_CONFIG',
        `Provider settings do not match ${config.kind}.`,
      );
    if (patch.environmentBindings) {
      const names = patch.environmentBindings.map(({ targetName }) => targetName);
      if (new Set(names).size !== names.length)
        throw new HearthRuntimeError(
          'INVALID_PROVIDER_CONFIG',
          'Environment target names must be unique.',
        );
    }
    if (
      patch.launchArgs?.some((argument) => !/^--[A-Za-z0-9][A-Za-z0-9-]*(?:=.*)?$/.test(argument))
    ) {
      throw new HearthRuntimeError(
        'INVALID_PROVIDER_CONFIG',
        'Claude launch arguments must use --flag or --flag=value syntax.',
      );
    }
  }

  private requireSettingsEntry(instanceId: ProviderInstanceId): ProviderSettingsEntry {
    const entry = this.listSettings().find(
      (candidate) => candidate.config.instanceId === instanceId,
    );
    if (!entry)
      throw new HearthRuntimeError(
        'PROVIDER_NOT_FOUND',
        `Provider instance ${instanceId} is not configured.`,
      );
    return entry;
  }

  /** Checks catalog membership without treating a stale model as current execution readiness. */
  private isKnownSelection(selection: ModelSelection, validateEffort = false): boolean {
    const config = this.storage
      .listProviders()
      .find((candidate) => candidate.instanceId === selection.instanceId);
    if (!config?.enabled) return false;
    const models = this.snapshots.get(config.instanceId)?.models ?? [];
    const model = models.find(
      ({ id, availability }) => id === selection.model && availability !== 'unavailable',
    );
    if (!model) return false;
    const effort = getReasoningEffort(selection);
    return !validateEffort || !effort || model.reasoningEfforts.includes(effort);
  }

  /** Requires a live ready probe for the current adapter generation and an available model entry. */
  private isOperationalSelection(selection: ModelSelection): boolean {
    const config = this.storage
      .listProviders()
      .find((candidate) => candidate.instanceId === selection.instanceId);
    if (!config?.enabled) return false;
    const snapshot = this.snapshots.get(config.instanceId);
    if (!snapshot || !this.isVerifiedSnapshot(config.instanceId, snapshot)) return false;
    return snapshot.models.some(
      ({ id, availability }) => id === selection.model && availability !== 'unavailable',
    );
  }

  /** Returns a catalog-normalized selection only when the current Provider generation is ready. */
  private resolveOperationalSelection(selection: ModelSelection): ModelSelection | null {
    if (!this.isOperationalSelection(selection)) return null;
    const model = this.snapshots
      .get(selection.instanceId)
      ?.models.find(({ id }) => id === selection.model);
    return model ? normalizeModelSelection(selection, model) : null;
  }

  /** Selects the first available model from the first ready Provider without mutating a persisted preference. */
  private firstOperationalSelection(): ModelSelection | null {
    for (const config of this.orderedConfigs()) {
      if (!config.enabled) continue;
      const snapshot = this.snapshots.get(config.instanceId);
      if (!snapshot || !this.isVerifiedSnapshot(config.instanceId, snapshot)) continue;
      const availableModels = snapshot.models.filter(
        ({ availability }) => availability !== 'unavailable',
      );
      const model = availableModels.find(({ isDefault }) => isDefault) ?? availableModels[0];
      if (model)
        return normalizeModelSelection(
          ModelSelectionSchema.parse({
            instanceId: config.instanceId,
            model: model.id,
          }),
          model,
        );
    }
    return null;
  }

  /** Waits for earlier enabled Providers to settle before choosing the deterministic initial preference. */
  private firstSettledOperationalSelection(): ModelSelection | null {
    for (const config of this.orderedConfigs()) {
      if (!config.enabled) continue;
      const snapshot = this.snapshots.get(config.instanceId);
      const adapterGeneration = this.adapterGenerations.get(config.instanceId);
      if (
        adapterGeneration === undefined ||
        this.settledAdapterGenerations.get(config.instanceId) !== adapterGeneration
      )
        return null;
      if (!snapshot || !this.isVerifiedSnapshot(config.instanceId, snapshot)) continue;
      const availableModels = snapshot.models.filter(
        ({ availability }) => availability !== 'unavailable',
      );
      const model = availableModels.find(({ isDefault }) => isDefault) ?? availableModels[0];
      if (model)
        return normalizeModelSelection(
          ModelSelectionSchema.parse({ instanceId: config.instanceId, model: model.id }),
          model,
        );
    }
    return null;
  }

  /** Moves a selection away from an instance that has been disabled without changing preferences for transient probe failures. */
  private replaceCommitMessageSelectionForUnavailableInstance(
    instanceId: ProviderInstanceId,
  ): void {
    const current = this.storage.getProviderApplicationSettings();
    if (current.commitMessageModel?.instanceId !== instanceId) return;
    this.storage.saveProviderApplicationSettings({
      ...current,
      commitMessageModel: this.firstOperationalSelection(),
    });
  }

  /** Hydrates a stale catalog before any live Provider process is started. */
  private hydrateCachedSnapshot(adapter: ProviderAdapter): void {
    const fingerprint = this.modelCatalogFingerprint(adapter.config);
    const cached = this.storage.getProviderSnapshotCache?.(adapter.config.instanceId);
    if (cached && cached.kind === adapter.config.kind && cached.configFingerprint === fingerprint) {
      this.snapshots.set(adapter.config.instanceId, {
        ...cached.snapshot,
        displayName: adapter.config.displayName,
        status: 'checking',
        modelsStale: cached.snapshot.models.length > 0,
      });
      return;
    }
    const catalog = this.storage.getProviderModelCatalog?.(adapter.config.instanceId);
    if (
      !catalog ||
      catalog.kind !== adapter.config.kind ||
      catalog.configFingerprint !== fingerprint
    )
      return;
    this.snapshots.set(adapter.config.instanceId, {
      ...this.checkingSnapshot(adapter.config),
      models: catalog.models,
      modelsStale: true,
      checkedAt: catalog.discoveredAt,
    });
  }

  /** Returns whether the snapshot was produced by a successful live probe of the active adapter. */
  private isVerifiedSnapshot(instanceId: ProviderInstanceId, snapshot: ProviderSnapshot): boolean {
    const adapterGeneration = this.adapterGenerations.get(instanceId);
    return (
      snapshot.status === 'ready' &&
      adapterGeneration !== undefined &&
      this.verifiedAdapterGenerations.get(instanceId) === adapterGeneration
    );
  }

  /** Allows an installed CLI to open for either normal use or interactive authentication. */
  private isTerminalLaunchableSnapshot(
    instanceId: ProviderInstanceId,
    snapshot: ProviderSnapshot,
  ): boolean {
    const adapterGeneration = this.adapterGenerations.get(instanceId);
    return (
      snapshot.installed &&
      (snapshot.status === 'ready' || snapshot.status === 'unauthenticated') &&
      adapterGeneration !== undefined &&
      this.settledAdapterGenerations.get(instanceId) === adapterGeneration
    );
  }

  /** Starts a new adapter generation and revokes all operational proof from the replaced generation. */
  private advanceAdapterGeneration(instanceId: ProviderInstanceId): number {
    const generation = (this.adapterGenerations.get(instanceId) ?? 0) + 1;
    this.adapterGenerations.set(instanceId, generation);
    this.settledAdapterGenerations.delete(instanceId);
    this.verifiedAdapterGenerations.delete(instanceId);
    return generation;
  }

  /** Produces a deterministic fingerprint without resolving or persisting environment values. */
  private modelCatalogFingerprint(config: ProviderInstanceConfig): string {
    const input = {
      kind: config.kind,
      binaryPath: config.binaryPath,
      homePath: config.homePath,
      shadowHomePath: config.shadowHomePath,
      launchArgs: config.launchArgs,
      serverUrl: config.serverUrl,
      agentDir: config.agentDir,
      environmentVariables: config.environmentVariables,
    };
    return createHash('sha256').update(JSON.stringify(input)).digest('hex');
  }

  /** Validates and deduplicates Provider models while preserving discovery order. */
  private normalizeModels(models: readonly ProviderModel[]): ProviderModel[] {
    const normalized = new Map<string, ProviderModel>();
    for (const model of models) {
      const parsed = ProviderModelSchema.safeParse(model);
      if (parsed.success && !normalized.has(parsed.data.id))
        normalized.set(parsed.data.id, parsed.data);
    }
    return [...normalized.values()];
  }

  private orderedConfigs(): ProviderInstanceConfig[] {
    return this.storage.listProviders().toSorted((left, right) => {
      const leftDefault = DEFAULT_PROVIDER_IDS.has(left.instanceId);
      const rightDefault = DEFAULT_PROVIDER_IDS.has(right.instanceId);
      if (leftDefault !== rightDefault) return leftDefault ? -1 : 1;
      return (
        (PROVIDER_KIND_ORDER.get(left.kind) ?? 99) - (PROVIDER_KIND_ORDER.get(right.kind) ?? 99) ||
        left.displayName.localeCompare(right.displayName)
      );
    });
  }

  /** Refreshes only Providers whose probes do not create a service solely for inventory. */
  private async refreshPeriodic(): Promise<void> {
    await Promise.all(
      this.listAdapters()
        .filter(({ kind }) => kind !== 'opencode')
        .map((adapter) => this.probeAdapter(adapter)),
    );
  }

  /** Invalidates in-flight results before an adapter is replaced or removed. */
  private invalidateProbe(instanceId: ProviderInstanceId): void {
    this.probeControllers
      .get(instanceId)
      ?.controller.abort(new Error('Provider configuration changed.'));
    this.probeControllers.delete(instanceId);
    this.probeGenerations.set(instanceId, (this.probeGenerations.get(instanceId) ?? 0) + 1);
    this.probeTasks.delete(instanceId);
  }

  /** Binds live Codex quotas to the emitting adapter, independent of the selected account. */
  onCodexRateLimits(
    listener: (event: ProviderRuntimeEvent, accountId: ProviderAccountId | null) => void,
  ): () => void {
    this.codexRateLimitsListener = listener;
    return () => {
      if (this.codexRateLimitsListener === listener) this.codexRateLimitsListener = undefined;
    };
  }

  /** Tracks event consumers without retaining settled tasks for the Registry lifetime. */
  private trackEvents(adapter: ProviderAdapter): void {
    const task = this.consumeEvents(adapter);
    this.eventTasks.add(task);
    void task.then(
      () => this.eventTasks.delete(task),
      () => this.eventTasks.delete(task),
    );
  }

  /** Refreshes installation-channel-aware update metadata per Provider instance. */
  private async refreshMaintenance(instanceId?: ProviderInstanceId, force = false): Promise<void> {
    const configs = instanceId
      ? this.storage.listProviders().filter((config) => config.instanceId === instanceId)
      : this.storage.listProviders();
    await Promise.all(
      configs
        .filter(({ enabled }) => enabled)
        .map(async (config) => {
          const snapshot = this.snapshots.get(config.instanceId);
          await this.maintenance.refresh(config, snapshot?.version ?? null, { force });
          if (snapshot && !this.backgroundStopped) this.publishSnapshot(snapshot, config);
        }),
    );
  }

  private requireKind<T extends ProviderAdapter>(
    instanceId: ProviderInstanceId,
    kind: ProviderInstanceConfig['kind'],
    constructor: abstract new (...args: never[]) => T,
    accountId?: ProviderAccountId | null,
  ): T {
    const adapter = this.get(instanceId, accountId);
    if (adapter.kind !== kind || !(adapter instanceof constructor)) {
      throw new HearthRuntimeError(
        'PROVIDER_MISMATCH',
        `Provider instance ${instanceId} is not ${kind}.`,
      );
    }
    return adapter as T;
  }

  private async consumeEvents(adapter: ProviderAdapter): Promise<void> {
    for await (const event of adapter.events) {
      try {
        this.applySessionEvent(event);
        this.eventBus.publish(event);
        // Pi exposes native commands only after its session has started, including resume.
        if (
          adapter.kind === 'pi' &&
          (event.type === 'session.started' || event.type === 'pi.resources.updated')
        )
          this.publishSkillsChanged();
        if (adapter.kind === 'codex' && event.type === 'codex.rateLimits.updated')
          this.codexRateLimitsListener?.(event, this.accountAdapterIds.get(adapter) ?? null);
      } catch (error) {
        this.eventBus.publish({
          eventId: randomUUID(),
          type: 'runtime.error',
          createdAt: new Date().toISOString(),
          provider: adapter.kind,
          providerInstanceId: adapter.config.instanceId,
          payload: {
            message: error instanceof Error ? error.message : String(error),
            operation: 'normalizeProviderEvent',
          },
        });
      }
    }
  }

  private applySessionEvent(event: ProviderRuntimeEvent): void {
    if (
      !event.threadId ||
      !this.storage.getSession ||
      !this.storage.saveSession ||
      !this.storage.saveTurn
    )
      return;
    const session = this.storage.getSession(event.threadId);
    if (!session) return;
    let next = session;
    const resumeCursor = ProviderResumeCursorSchema.safeParse(event.payload.resumeCursor);
    if (resumeCursor.success)
      next = {
        ...next,
        resumeCursor: resumeCursor.data,
        updatedAt: event.createdAt,
      };
    const modelSelection = ModelSelectionSchema.safeParse(event.payload.modelSelection);
    if (modelSelection.success)
      next = {
        ...next,
        modelSelection: modelSelection.data,
        updatedAt: event.createdAt,
      };
    if (event.type === 'turn.started' && event.turnId) {
      next = {
        ...next,
        status: 'running',
        activeTurnId: event.turnId,
        updatedAt: event.createdAt,
      };
      this.storage.saveTurn(
        event.threadId,
        event.turnId,
        'running',
        event.createdAt,
        event.providerRefs,
      );
    } else if (
      (event.type === 'turn.completed' ||
        event.type === 'turn.interrupted' ||
        event.type === 'turn.failed') &&
      event.turnId
    ) {
      const status =
        event.type === 'turn.completed'
          ? 'ready'
          : event.type === 'turn.interrupted'
            ? 'interrupted'
            : 'error';
      next = {
        ...next,
        status,
        activeTurnId: undefined,
        updatedAt: event.createdAt,
        ...(event.type === 'turn.failed' && typeof event.payload.message === 'string'
          ? { lastError: event.payload.message }
          : {}),
      };
      this.storage.saveTurn(
        event.threadId,
        event.turnId,
        event.type.slice('turn.'.length),
        event.createdAt,
        event.providerRefs,
      );
    } else if (event.type === 'thread.recovery.failed') {
      next = {
        ...next,
        status: 'recoveryFailed',
        activeTurnId: undefined,
        updatedAt: event.createdAt,
        lastError:
          typeof event.payload.message === 'string'
            ? event.payload.message
            : 'Provider session recovery failed.',
      };
    } else if (event.type === 'session.state.changed' && event.payload.status === 'ready') {
      next = {
        ...next,
        status: 'ready',
        activeTurnId: undefined,
        lastError: undefined,
        updatedAt: event.createdAt,
      };
    } else if (event.type === 'session.exited') {
      if (session.activeTurnId)
        this.storage.saveTurn(
          event.threadId,
          session.activeTurnId,
          'interrupted',
          event.createdAt,
          event.providerRefs,
        );
      const crashed = event.payload.reason === 'crashed';
      next = {
        ...next,
        status: crashed ? 'interrupted' : 'stopped',
        activeTurnId: undefined,
        updatedAt: event.createdAt,
        ...(crashed && typeof event.payload.message === 'string'
          ? { lastError: event.payload.message }
          : {}),
      };
    }
    if (next !== session) this.storage.saveSession(next);
  }
}
