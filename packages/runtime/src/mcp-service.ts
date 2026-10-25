import { ManagedMcp, type ManagedMcpStore, type McpSecretVault } from './managed-mcp.ts';
import { parse as parseJsonc, modify, applyEdits } from 'jsonc-parser';
import {
  McpAddInputSchema,
  McpSetEnabledInputSchema,
  unsupportedMcpFields,
  nativeMcpHeaders,
  DEFAULT_MCP_WORKING_DIRECTORY,
  type McpSetEnabledInput,
  type McpAddInput,
  type McpInventory,
  type ProviderInstanceConfig,
  type ProviderInstanceId,
  McpEditReadInputSchema,
  McpEditReleaseInputSchema,
  McpEditUpdateInputSchema,
  McpRemoveInputSchema,
  type McpEditReadInput,
  type McpEditUpdateInput,
  type McpEditResult,
} from '@hearth/contracts';
import {
  McpEditor,
  mcpFingerprint,
  portableMcp,
  mergeMcpEntry,
  type McpAssociationStore,
  type NativeMcpEntry,
} from './mcp-edit.ts';
export type { McpAssociationStore } from './mcp-edit.ts';
import { readFile, mkdir, writeFile, rename, realpath, unlink, lstat } from 'node:fs/promises';
import { homedir } from 'node:os';
import { basename, dirname, join, resolve, isAbsolute } from 'node:path';
import { randomUUID } from 'node:crypto';
import { execFile } from 'node:child_process';
import { KeyedOperationQueue } from './keyed-operation-queue.ts';
import { HearthRuntimeError } from './errors.ts';
import { CodexAppServerClient } from './providers/codex/client.ts';
import { OpenCodeServerOwner } from './providers/opencode-server-owner.ts';
import { loadOpenCodeSdk } from './providers/sdk-loader.ts';
import { providerEnvironment, expandHome } from './providers/shared.ts';
import type { InternalProcessRegistry } from './internal-process-registry.ts';

/** Durable provenance for successful Hearth additions, independent of native configuration. */

type ObjectRecord = Record<string, unknown>;
function record(value: unknown): ObjectRecord {
  if (!value || typeof value !== 'object' || Array.isArray(value))
    throw failure('MCP_CONFIG_INVALID');
  return value as ObjectRecord;
}
function failure(code: string): HearthRuntimeError {
  // Provider output can contain the submitted credentials. Never forward it to Renderer.
  return new HearthRuntimeError(code, code, true);
}
async function readJson(path: string): Promise<ObjectRecord> {
  try {
    return record(JSON.parse(await readFile(path, 'utf8')));
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === 'ENOENT') return {};
    if (
      error instanceof SyntaxError ||
      (error instanceof HearthRuntimeError && error.code === 'MCP_CONFIG_INVALID')
    )
      throw failure('MCP_CONFIG_INVALID');
    throw failure('MCP_OPERATION_FAILED');
  }
}

/** Resolves user configuration, independently of the currently selected account or Chat. */
export function mcpConfigTarget(config: ProviderInstanceConfig): string {
  const env = providerEnvironment(config);
  const home = env.HOME || env.USERPROFILE || homedir();
  switch (config.kind) {
    case 'codex':
      return join(
        expandHome(config.homePath || env.CODEX_HOME || join(home, '.codex')),
        'config.toml',
      );
    case 'claude':
      return join(
        env.CLAUDE_CONFIG_DIR && isAbsolute(env.CLAUDE_CONFIG_DIR) ? env.CLAUDE_CONFIG_DIR : home,
        '.claude.json',
      );
    case 'pi':
      return join(expandHome(config.agentDir || '~/.pi/agent'), 'mcp.json');
    case 'opencode':
      return config.serverUrl || join(env.XDG_CONFIG_HOME || join(home, '.config'), 'opencode');
  }
}
function publicUrl(value: string): string {
  try {
    const url = new URL(value);
    url.username = '';
    url.password = '';
    url.search = '';
    url.hash = '';
    return url.toString();
  } catch {
    return '';
  }
}
/** Lists metadata only; arguments, environment values and headers may contain secrets. */
export function mcpInventory(config: ProviderInstanceConfig, entries: ObjectRecord): McpInventory {
  return {
    providerInstanceId: config.instanceId,
    canToggle: config.kind !== 'claude',
    target:
      config.kind === 'opencode' && config.serverUrl
        ? publicUrl(config.serverUrl)
        : mcpConfigTarget(config),
    servers: Object.entries(entries)
      .map(([name, value]): McpInventory['servers'][number] => {
        const entry = record(value);
        const remote = typeof entry.url === 'string';
        const command = Array.isArray(entry.command) ? entry.command[0] : entry.command;
        return {
          name,
          transport:
            entry.type === 'sse'
              ? 'sse'
              : remote
                ? 'http'
                : typeof command === 'string'
                  ? 'stdio'
                  : 'unknown',
          endpoint: remote
            ? publicUrl(entry.url as string)
            : typeof command === 'string'
              ? command
              : '',
          enabled: entry.enabled !== false,
        };
      })
      .sort((a, b) => a.name.localeCompare(b.name)),
  };
}

/** Owns persistent MCP configuration operations; never creates a Chat or checks connections. */
export class McpService {
  private readonly editor: McpEditor;
  readonly managed?: ManagedMcp;
  private readonly operations = new KeyedOperationQueue<string>();
  private readonly controllers = new Set<AbortController>();
  private readonly clients = new Set<CodexAppServerClient>();
  private readonly owners = new Set<OpenCodeServerOwner>();
  private readonly tasks = new Set<Promise<unknown>>();
  private closed = false;
  private readonly nativeErrors = new Map<ProviderInstanceId, string>();
  private readonly nativeInventories = new Map<ProviderInstanceId, McpInventory>();
  private readonly unrecorded = new Map<string, string>();
  constructor(
    private readonly resolveConfig: (id: ProviderInstanceId) => ProviderInstanceConfig | undefined,
    private readonly processRegistry?: InternalProcessRegistry,
    private readonly associations?: McpAssociationStore,
    private readonly defaultWorkingDirectory = DEFAULT_MCP_WORKING_DIRECTORY,
    private readonly available: (id: string) => boolean = (id) =>
      !!resolveConfig(id as ProviderInstanceId)?.enabled,
    managedStore?: ManagedMcpStore,
    changed: (id: string, state: import('@hearth/contracts').McpAuthState) => void = () =>
      undefined,
    private readonly resourcesChanged: () => void = () => undefined,
  ) {
    if (managedStore) this.managed = new ManagedMcp(managedStore, resolveConfig, changed);
    this.editor = new McpEditor(associations, {
      resolve: (id) => this.resolveConfig(id as ProviderInstanceId),
      target: (config) => this.associationTarget(config),
      available,
      raw: async (config, name) => {
        if (this.closed) throw failure('MCP_CLOSED');
        return (await this.readEntries(config))[name] as NativeMcpEntry | undefined;
      },
      remove: (id, target, name, expected) =>
        this.removeNative(id as ProviderInstanceId, target, name, expected),
      write: (id, target, name, expected, config, planned) =>
        this.writeEdited(id as ProviderInstanceId, target, name, expected, config, planned),
      defaultDirectory: defaultWorkingDirectory,
    });
  }
  async editRead(input: McpEditReadInput) {
    const parsed = McpEditReadInputSchema.parse(input);
    const managed = await this.managed?.find(parsed.providerInstanceId, parsed.name);
    return managed ? this.managed!.read(managed) : this.editor.read(parsed);
  }
  editRelease(input: { editId: string }): { released: true } {
    const { editId } = McpEditReleaseInputSchema.parse(input);
    this.editor.release(editId);
    this.managed?.releaseEdit(editId);
    return { released: true };
  }
  async editUpdate(input: McpEditUpdateInput) {
    const parsed = McpEditUpdateInputSchema.parse(input);
    if (!this.managed?.ownsEdit(parsed.editId)) {
      if (parsed.oauthClient) throw failure('MCP_FIELDS_UNSUPPORTED');
      return this.editor.update(parsed);
    }
    const members = await this.managed.update(parsed.editId, parsed.config, parsed.oauthClient);
    return this.managedEditResult(members);
  }
  async remove(raw: import('@hearth/contracts').McpRemoveInput) {
    const { editId } = McpRemoveInputSchema.parse(raw);
    if (!this.managed?.ownsEdit(editId)) return this.editor.remove(editId);
    return this.managedEditResult(await this.managed.remove(editId));
  }
  private async managedEditResult(members: McpEditResult['members']): Promise<McpEditResult> {
    this.resourcesChanged();
    return {
      operationId: randomUUID(),
      complete: true,
      members,
      inventories: await Promise.all(
        members.map((member) => this.managedProjection(member.providerInstanceId)),
      ),
    };
  }
  editRetry(operationId: string) {
    return this.editor.retry(operationId);
  }

  async detachProvider(id: ProviderInstanceId) {
    await this.managed?.detachProvider(id);
    this.nativeInventories.delete(id);
    this.nativeErrors.delete(id);
  }
  setStartupGate(gate: Promise<void>) {
    this.managed?.setStartupGate(gate);
  }
  setSecretVault(vault: McpSecretVault) {
    this.managed?.setVault(vault);
  }
  async authorize(input: { managedId: string; action: 'start' | 'cancel' | 'revoke' }) {
    if (!this.managed) throw failure('MCP_INTERFACE_UNAVAILABLE');
    return this.managed.authorize(input.managedId, input.action);
  }
  async adopt(input: McpEditReadInput) {
    if (!this.managed) throw failure('MCP_INTERFACE_UNAVAILABLE');
    const snapshot = await this.editRead(input);
    try {
      if (!snapshot.config || snapshot.config.type !== 'http' || snapshot.managedId)
        throw failure('MCP_FIELDS_UNSUPPORTED');
      const groupId = snapshot.groupId ?? randomUUID();
      const providerStates: Record<string, boolean> = {};
      // Validate all members before changing application ownership; native files stay untouched.
      for (const member of snapshot.members) {
        const provider = this.resolveConfig(member.providerInstanceId);
        if (
          !provider?.enabled ||
          !this.available(member.providerInstanceId) ||
          (provider.kind === 'opencode' && provider.serverUrl)
        )
          throw failure('MCP_INTERFACE_UNAVAILABLE');
        const entry = (await this.readEntries(provider))[snapshot.name] as
          NativeMcpEntry | undefined;
        if (!entry || mcpFingerprint(entry) !== member.revision) throw failure('MCP_EDIT_CONFLICT');
        providerStates[member.providerInstanceId] = entry.enabled !== false;
      }
      await this.managed.add({
        providerInstanceId: input.providerInstanceId,
        providerStates,
        name: snapshot.name,
        config: snapshot.config,
        groupId,
      });
      this.resourcesChanged();
      return await this.editRead(input);
    } finally {
      this.editRelease({ editId: snapshot.editId });
    }
  }
  private mergeManaged(native: McpInventory, managed?: McpInventory): McpInventory {
    return managed
      ? {
          ...native,
          servers: [
            ...native.servers.filter((s) => !managed.servers.some((m) => m.name === s.name)),
            ...managed.servers,
          ],
        }
      : native;
  }
  private async managedProjection(id: ProviderInstanceId): Promise<McpInventory> {
    const config = this.resolveConfig(id);
    if (!config) throw failure('MCP_PROVIDER_MISSING');
    const native = this.nativeInventories.get(id) ?? {
      providerInstanceId: id,
      target: this.associationTarget(config),
      canToggle: config.kind !== 'claude',
      servers: [],
    };
    return {
      ...this.mergeManaged(native, await this.managed?.inventory(id)),
      ...(this.nativeErrors.has(id) ? { nativeError: this.nativeErrors.get(id) } : {}),
    };
  }
  async list(id: ProviderInstanceId): Promise<McpInventory> {
    const managed = await this.managed?.inventory(id);
    try {
      const native = await this.run(id, async (config) =>
        this.annotate(config, await this.read(config)),
      );
      this.nativeInventories.set(id, native);
      this.nativeErrors.delete(id);
      return this.mergeManaged(native, await this.managed?.inventory(id));
    } catch (error) {
      this.nativeErrors.set(
        id,
        error instanceof HearthRuntimeError ? error.code : 'MCP_OPERATION_FAILED',
      );
      if (!managed?.servers.length) throw error;
      return {
        ...(await this.managedProjection(id)),
        nativeError: error instanceof HearthRuntimeError ? error.code : 'MCP_OPERATION_FAILED',
      };
    }
  }
  async add(raw: McpAddInput): Promise<McpInventory> {
    const parsed = McpAddInputSchema.parse(raw);
    if (parsed.management !== 'hearth' && parsed.oauthClient)
      throw failure('MCP_FIELDS_UNSUPPORTED');
    if (parsed.management === 'hearth') {
      if (!this.managed) throw failure('MCP_INTERFACE_UNAVAILABLE');
      await this.managed.add(parsed);
      this.resourcesChanged();
      return this.managedProjection(parsed.providerInstanceId);
    }
    return this.run(parsed.providerInstanceId, async (config) => {
      const input = {
        ...parsed,
        config:
          parsed.config.type === 'stdio' && (config.kind === 'codex' || config.kind === 'pi')
            ? { ...parsed.config, cwd: parsed.config.cwd ?? this.defaultWorkingDirectory }
            : parsed.config,
      };
      if (unsupportedMcpFields(input.config, config.kind).length)
        throw failure('MCP_FIELDS_UNSUPPORTED');
      if (input.allowExisting) {
        const entries = await this.readEntries(config);
        if (Object.hasOwn(entries, input.name)) {
          const existing = portableMcp(record(entries[input.name]), config.kind);
          if (!existing || mcpFingerprint(existing) !== mcpFingerprint(input.config))
            throw failure('MCP_NAME_EXISTS');
          return this.publishNative(config, mcpInventory(config, entries));
        }
      }
      if (input.groupId && !this.associations) throw failure('MCP_ASSOCIATION_FAILED');
      const target = this.associationTarget(config);
      const key = JSON.stringify([config.instanceId, target, input.name]);
      if (input.associationOnly) {
        if (
          !input.groupId ||
          (this.unrecorded.get(key) !== input.groupId &&
            this.associations?.get(config.instanceId, target, input.name) !== input.groupId)
        )
          throw failure('MCP_ASSOCIATION_FAILED');
        const inventory = await this.read(config);
        if (!inventory.servers.some((server) => server.name === input.name))
          throw failure('MCP_CONFIG_INVALID');
        return this.saveAssociation(config, input, inventory);
      }
      if (
        input.groupId &&
        this.associations?.get(config.instanceId, target, input.name) === input.groupId
      ) {
        const inventory = await this.read(config);
        if (inventory.servers.some((server) => server.name === input.name))
          return this.publishNative(config, inventory);
      }
      if (
        (config.kind === 'claude' && input.name === 'hearth_agents') ||
        (config.kind === 'opencode' && input.name.startsWith('hearth-agents-'))
      )
        throw failure('MCP_NAME_RESERVED');
      let updated: McpInventory;
      let writtenEntry: NativeMcpEntry | undefined;
      if (input.config.type === 'stdio' && input.config.cwd)
        await mkdir(expandHome(input.config.cwd), { recursive: true });
      if (config.kind === 'codex') {
        updated = await this.codex(config, async (client) => {
          const layer = await this.codexLayer(client);
          this.assertNew(record(layer.config.mcp_servers ?? {}), input.name);
          const value =
            input.config.type === 'stdio'
              ? {
                  command: input.config.command,
                  args: input.config.args,
                  ...(input.config.env ? { env: input.config.env } : {}),
                  ...(input.config.envVars?.length ? { env_vars: input.config.envVars } : {}),
                  ...(input.config.cwd ? { cwd: expandHome(input.config.cwd) } : {}),
                }
              : {
                  url: input.config.url,
                  ...(input.config.headers ? { http_headers: input.config.headers } : {}),
                  ...(input.config.bearerTokenEnvVar
                    ? { bearer_token_env_var: input.config.bearerTokenEnvVar }
                    : {}),
                  ...(input.config.envHeaders ? { env_http_headers: input.config.envHeaders } : {}),
                };
          await client.request('config/batchWrite', {
            edits: [{ keyPath: `mcp_servers.${input.name}`, value, mergeStrategy: 'replace' }],
            ...(layer.version ? { expectedVersion: layer.version } : {}),
            reloadUserConfig: false,
          });
          writtenEntry = value;
          return mcpInventory(config, {
            ...record(layer.config.mcp_servers ?? {}),
            [input.name]: value,
          });
        });
      } else if (config.kind === 'opencode') {
        updated = await this.openCode(config, async (client) => {
          const current = record((await client.global.config.get({ throwOnError: true })).data);
          const entries = await this.openCodeEntries(config, record(current.mcp ?? {}));
          this.assertNew(entries, input.name);
          const value =
            input.config.type === 'stdio'
              ? {
                  type: 'local',
                  command: [input.config.command, ...input.config.args],
                  ...(input.config.env ? { environment: input.config.env } : {}),
                }
              : {
                  type: 'remote',
                  url: input.config.url,
                  headers: nativeMcpHeaders(input.config, config.kind),
                };
          await client.global.config.update(
            { config: { mcp: { [input.name]: value } } },
            { throwOnError: true },
          );
          writtenEntry = value;
          return mcpInventory(config, { ...entries, [input.name]: value });
        });
      } else {
        const path = mcpConfigTarget(config);
        const current = await readJson(path);
        const entries = record(current.mcpServers ?? {});
        this.assertNew(entries, input.name);
        if (
          config.kind === 'pi' &&
          Object.keys(entries).some(
            (name) => name.replaceAll('-', '_') === input.name.replaceAll('-', '_'),
          )
        )
          throw failure('MCP_NAME_EXISTS');
        const native =
          input.config.type === 'http'
            ? {
                type: 'http' as const,
                url: input.config.url,
                headers: nativeMcpHeaders(input.config, config.kind),
              }
            : {
                ...input.config,
                ...(input.config.cwd ? { cwd: expandHome(input.config.cwd) } : {}),
              };
        if (config.kind === 'claude') await this.claudeAdd(config, { ...input, config: native });
        else await this.writePi(path, current, input.name, native);
        updated = mcpInventory(config, { ...entries, [input.name]: native });
        writtenEntry = native;
      }
      if (this.closed) throw failure('MCP_CLOSED');
      // A successful write must not become an apparent failure if a second process cannot start.
      return this.saveAssociation(config, input, updated, writtenEntry);
    });
  }
  private associationTarget(config: ProviderInstanceConfig): string {
    // Remote targets omit embedded credentials; local targets retain the configured directory binding.
    return config.kind === 'opencode' && config.serverUrl
      ? publicUrl(config.serverUrl)
      : mcpConfigTarget(config);
  }
  private async publishNative(
    config: ProviderInstanceConfig,
    inventory: McpInventory,
  ): Promise<McpInventory> {
    // Only mutation paths publish here; ordinary inventory reads must retain Composer caches.
    this.resourcesChanged();
    const native = this.annotate(config, inventory);
    this.nativeInventories.set(config.instanceId, native);
    this.nativeErrors.delete(config.instanceId);
    return this.mergeManaged(native, await this.managed?.inventory(config.instanceId));
  }
  private annotate(config: ProviderInstanceConfig, inventory: McpInventory): McpInventory {
    const target = this.associationTarget(config);
    return {
      ...inventory,
      servers: inventory.servers.map((server) => {
        const groupId = this.associations?.get(config.instanceId, target, server.name);
        return {
          ...server,
          ...(groupId ? { groupId } : {}),
          ...(this.editor.pendingFor(config.instanceId, target, server.name)
            ? { syncPending: true }
            : {}),
        };
      }),
    };
  }
  private async saveAssociation(
    config: ProviderInstanceConfig,
    input: McpAddInput,
    inventory: McpInventory,
    nativeEntry?: NativeMcpEntry,
  ): Promise<McpInventory> {
    if (!input.groupId) return this.publishNative(config, inventory);
    const target = this.associationTarget(config);
    const key = JSON.stringify([config.instanceId, target, input.name]);
    try {
      this.associations!.save(config.instanceId, target, input.name, input.groupId);
      if (nativeEntry) this.editor.record(config.instanceId, target, input.name, nativeEntry);
      this.unrecorded.delete(key);
      return this.publishNative(config, inventory);
    } catch {
      // The native write already succeeded. Retrying this record must never repeat that write.
      this.unrecorded.set(key, input.groupId);
      return this.publishNative(config, { ...inventory, associationError: true });
    }
  }
  /** Persists a user-level preference without changing the server's transport or credentials. */
  async setEnabled(raw: McpSetEnabledInput): Promise<McpInventory> {
    const input = McpSetEnabledInputSchema.parse(raw);
    if (await this.managed?.find(input.providerInstanceId, input.name)) {
      await this.managed!.toggle(input.providerInstanceId, input.name, input.enabled);
      this.resourcesChanged();
      return this.managedProjection(input.providerInstanceId);
    }
    const result = await this.run(input.providerInstanceId, async (config) => {
      // Claude's official disable preference is project-scoped, not user-scoped.
      if (config.kind === 'claude') throw failure('MCP_INTERFACE_UNAVAILABLE');
      const patch = (entries: ObjectRecord): ObjectRecord => {
        if (!Object.hasOwn(entries, input.name)) throw failure('MCP_CONFIG_INVALID');
        return { ...record(entries[input.name]), enabled: input.enabled };
      };
      if (config.kind === 'codex')
        return this.codex(config, async (client) => {
          const layer = await this.codexLayer(client);
          const entries = record(layer.config.mcp_servers ?? {});
          const value = patch(entries);
          await client.request('config/batchWrite', {
            edits: [
              {
                keyPath: 'mcp_servers',
                value: { [input.name]: { enabled: input.enabled } },
                mergeStrategy: 'upsert',
              },
            ],
            ...(layer.version ? { expectedVersion: layer.version } : {}),
            reloadUserConfig: false,
          });
          return mcpInventory(config, { ...entries, [input.name]: value });
        });
      if (config.kind === 'opencode')
        return this.openCode(config, async (client) => {
          const current = record((await client.global.config.get({ throwOnError: true })).data);
          const entries = await this.openCodeEntries(config, record(current.mcp ?? {}));
          const value = patch(entries);
          await client.global.config.update(
            { config: { mcp: { [input.name]: { enabled: input.enabled } } } },
            { throwOnError: true },
          );
          return mcpInventory(config, { ...entries, [input.name]: value });
        });
      const path = mcpConfigTarget(config);
      const current = await readJson(path);
      const entries = record(current.mcpServers ?? {});
      const value = patch(entries);
      await this.writePi(path, current, input.name, value);
      return mcpInventory(config, { ...entries, [input.name]: value });
    });
    const config = this.resolveConfig(input.providerInstanceId);
    return config ? this.publishNative(config, result) : result;
  }
  private assertNew(entries: ObjectRecord, name: string): void {
    for (const entry of Object.values(entries)) record(entry);
    if (Object.hasOwn(entries, name)) throw failure('MCP_NAME_EXISTS');
  }
  private async run<T>(
    id: ProviderInstanceId,
    operation: (config: ProviderInstanceConfig) => Promise<T>,
  ): Promise<T> {
    const config = this.resolveConfig(id);
    if (!config) throw failure('MCP_PROVIDER_MISSING');
    const target = mcpConfigTarget(config);
    const key =
      config.kind === 'opencode' && config.serverUrl
        ? new URL(config.serverUrl).href.replace(/\/$/, '')
        : await realpath(target).catch(async () =>
            join(
              await realpath(dirname(target)).catch(() => resolve(dirname(target))),
              basename(target),
            ),
          );
    const task = this.operations.enqueue(key, async () => {
      if (this.closed) throw failure('MCP_CLOSED');
      const latest = this.resolveConfig(id);
      if (!latest) throw failure('MCP_PROVIDER_MISSING');
      if (mcpConfigTarget(latest) !== target) throw failure('MCP_OPERATION_FAILED');
      try {
        return await operation(latest);
      } catch (error) {
        if (error instanceof HearthRuntimeError && error.code.startsWith('MCP_')) throw error;
        // Keep missing executables actionable without exposing Provider output or credentials.
        if ((error as NodeJS.ErrnoException)?.code === 'ENOENT')
          throw failure('MCP_EXECUTABLE_NOT_FOUND');
        throw failure('MCP_OPERATION_FAILED');
      }
    });
    this.tasks.add(task);
    try {
      return await task;
    } finally {
      this.tasks.delete(task);
    }
  }
  private async read(config: ProviderInstanceConfig): Promise<McpInventory> {
    const entries = await this.readEntries(config);
    await this.editor.validate(config, entries);
    return mcpInventory(config, entries);
  }
  private async readEntries(config: ProviderInstanceConfig): Promise<ObjectRecord> {
    if (config.kind === 'codex')
      return this.codex(config, async (client) => {
        const layer = await this.codexLayer(client);
        return record(layer.config.mcp_servers ?? {});
      });
    if (config.kind === 'opencode')
      return this.openCode(config, async (client) => {
        const data = record((await client.global.config.get({ throwOnError: true })).data);
        return this.openCodeEntries(config, record(data.mcp ?? {}));
      });
    const data = await readJson(mcpConfigTarget(config));
    return record(data.mcpServers ?? {});
  }
  private writeEdited(
    id: ProviderInstanceId,
    target: string,
    name: string,
    expected: string,
    portable: import('@hearth/contracts').McpServerConfig,
    planned: (entry: NativeMcpEntry) => void,
  ): Promise<McpInventory> {
    return this.run(id, async (config) => {
      if (!this.available(id) || this.associationTarget(config) !== target)
        throw failure('MCP_PROVIDER_MISSING');
      const prepare = async (entries: ObjectRecord) => {
        const entry = record(entries[name]);
        if (mcpFingerprint(entry) !== expected) throw failure('MCP_EDIT_CONFLICT');
        const next = mergeMcpEntry(entry, portable, config.kind);
        if (typeof next.cwd === 'string') await mkdir(expandHome(next.cwd), { recursive: true });
        planned(next);
        return next;
      };
      let entries: ObjectRecord;
      if (config.kind === 'codex')
        entries = await this.codex(config, async (client) => {
          const layer = await this.codexLayer(client);
          const current = record(layer.config.mcp_servers ?? {});
          const next = { ...current, [name]: await prepare(current) };
          await client.request('config/batchWrite', {
            edits: [{ keyPath: 'mcp_servers', value: next, mergeStrategy: 'replace' }],
            ...(layer.version ? { expectedVersion: layer.version } : {}),
            reloadUserConfig: false,
          });
          return next;
        });
      else if (config.kind === 'opencode') {
        if (config.serverUrl) throw failure('MCP_INTERFACE_UNAVAILABLE');
        const current = await this.readEntries(config);
        const next = await prepare(current);
        const documents = await this.openCodeDocuments(config);
        const owners = documents.filter((document) =>
          Object.hasOwn(record(document.data.mcp ?? {}), name),
        );
        // Multiple layers may merge fields for the same name; a single-document replacement would retain stale credentials.
        if (owners.length !== 1) throw failure('MCP_INTERFACE_UNAVAILABLE');
        const owner = owners[0]!;
        if (mcpFingerprint(record(record(owner.data.mcp)[name])) !== expected)
          throw failure('MCP_EDIT_CONFLICT');
        await this.writeConditionalText(
          owner.path,
          owner.text,
          applyEdits(
            owner.text,
            modify(owner.text, ['mcp', name], next, {
              formattingOptions: { insertSpaces: true, tabSize: 2 },
            }),
          ),
        );
        entries = { ...current, [name]: next };
      } else {
        const path = mcpConfigTarget(config);
        const current = await readJson(path);
        const mcp = record(current.mcpServers ?? {});
        const next = await prepare(mcp);
        await this.writePi(path, current, name, next, true);
        entries = { ...mcp, [name]: next };
      }
      return this.publishNative(config, mcpInventory(config, entries));
    });
  }
  private removeNative(
    id: ProviderInstanceId,
    target: string,
    name: string,
    expected?: string,
  ): Promise<McpInventory> {
    return this.run(id, async (config) => {
      if (!this.available(id) || this.associationTarget(config) !== target)
        throw failure('MCP_PROVIDER_MISSING');
      const remove = (entries: ObjectRecord) => {
        if (
          Object.hasOwn(entries, name) &&
          (!expected || mcpFingerprint(record(entries[name])) !== expected)
        )
          throw failure('MCP_EDIT_CONFLICT');
        const next = { ...entries };
        delete next[name];
        return next;
      };
      let entries: ObjectRecord;
      if (config.kind === 'codex')
        entries = await this.codex(config, async (client) => {
          const layer = await this.codexLayer(client);
          const current = record(layer.config.mcp_servers ?? {});
          const next = remove(current);
          if (Object.hasOwn(current, name))
            await client.request('config/batchWrite', {
              edits: [{ keyPath: 'mcp_servers', value: next, mergeStrategy: 'replace' }],
              ...(layer.version ? { expectedVersion: layer.version } : {}),
              reloadUserConfig: false,
            });
          return next;
        });
      else if (config.kind === 'opencode') {
        if (config.serverUrl) throw failure('MCP_INTERFACE_UNAVAILABLE');
        // The official update endpoint merges objects and cannot remove an entry.
        // Patch each user config document instead, preserving JSONC comments and unrelated fields.
        const directory = mcpConfigTarget(config);
        const files = ['config.json', 'opencode.json', 'opencode.jsonc'].map((file) =>
          join(directory, file),
        );
        const documents: Array<{ path: string; text: string; next: string }> = [];
        for (const file of files) {
          const text = await readFile(file, 'utf8').catch((error: NodeJS.ErrnoException) => {
            if (error.code === 'ENOENT') return undefined;
            throw error;
          });
          if (text === undefined) continue;
          const errors: import('jsonc-parser').ParseError[] = [];
          const data = record(parseJsonc(text, errors, { allowTrailingComma: true }));
          if (errors.length) throw failure('MCP_CONFIG_INVALID');
          const mcp = record(data.mcp ?? {});
          if (!Object.hasOwn(mcp, name)) continue;
          documents.push({
            path: file,
            text,
            next: applyEdits(text, modify(text, ['mcp', name], undefined, {})),
          });
        }
        const current = await this.readEntries(config);
        entries = remove(current);
        if (Object.hasOwn(current, name) && !documents.length)
          throw failure('MCP_INTERFACE_UNAVAILABLE');
        for (const document of documents)
          await this.writeConditionalText(document.path, document.text, document.next);
        entries = await this.readEntries(config);
        if (Object.hasOwn(entries, name)) throw failure('MCP_OPERATION_FAILED');
      } else {
        const path = mcpConfigTarget(config);
        const current = await readJson(path);
        const mcp = record(current.mcpServers ?? {});
        entries = remove(mcp);
        if (Object.hasOwn(mcp, name)) {
          if (config.kind === 'claude') await this.claudeRemove(config, name);
          else await this.writePi(path, current, name, undefined, true);
        }
      }
      return this.publishNative(config, mcpInventory(config, entries));
    });
  }
  private async writeConditionalText(path: string, before: string, after: string) {
    const destination = await realpath(path);
    const temporary = `${destination}.${randomUUID()}.tmp`;
    try {
      await writeFile(temporary, after, { mode: 0o600, flag: 'wx' });
      if ((await readFile(destination, 'utf8')) !== before) throw failure('MCP_EDIT_CONFLICT');
      await rename(temporary, destination);
    } finally {
      await unlink(temporary).catch(() => undefined);
    }
  }
  private async claudeRemove(config: ProviderInstanceConfig, name: string) {
    const controller = new AbortController();
    this.controllers.add(controller);
    try {
      await new Promise<void>((resolve, reject) => {
        const child = execFile(
          config.binaryPath,
          ['mcp', 'remove', '--scope', 'user', name],
          {
            env: providerEnvironment(config),
            cwd: providerEnvironment(config).HOME || homedir(),
            timeout: 30_000,
            maxBuffer: 64 * 1024,
            signal: controller.signal,
          },
          (error) => (error ? reject(failure('MCP_OPERATION_FAILED')) : resolve()),
        );
        this.processRegistry?.track(child, { label: config.displayName });
      });
    } finally {
      this.controllers.delete(controller);
    }
  }
  private async openCodeDocuments(config: ProviderInstanceConfig) {
    const documents: Array<{ path: string; text: string; data: ObjectRecord }> = [];
    for (const file of ['config.json', 'opencode.json', 'opencode.jsonc']) {
      const path = join(mcpConfigTarget(config), file);
      const text = await readFile(path, 'utf8').catch((error: NodeJS.ErrnoException) => {
        if (error.code === 'ENOENT') return undefined;
        throw error;
      });
      if (text === undefined) continue;
      const errors: import('jsonc-parser').ParseError[] = [];
      const data = record(parseJsonc(text, errors, { allowTrailingComma: true }));
      if (errors.length) throw failure('MCP_CONFIG_INVALID');
      documents.push({ path, text, data });
    }
    return documents;
  }
  private async openCodeEntries(
    config: ProviderInstanceConfig,
    resolved: ObjectRecord,
  ): Promise<ObjectRecord> {
    if (config.serverUrl) return resolved;
    // The API expands environment references. Raw user documents are the editor's source of truth.
    const merge = (before: ObjectRecord, after: ObjectRecord): ObjectRecord => {
      const result = { ...before };
      for (const [key, value] of Object.entries(after)) {
        const old = result[key];
        result[key] =
          value &&
          old &&
          typeof value === 'object' &&
          typeof old === 'object' &&
          !Array.isArray(value) &&
          !Array.isArray(old)
            ? merge(record(old), record(value))
            : value;
      }
      return result;
    };
    let raw: ObjectRecord = {};
    for (const document of await this.openCodeDocuments(config))
      raw = merge(raw, record(document.data.mcp ?? {}));
    return { ...resolved, ...raw };
  }
  private async codexLayer(
    client: CodexAppServerClient,
  ): Promise<{ config: ObjectRecord; version?: string }> {
    const result = record(await client.request('config/read', { includeLayers: true }));
    if (!Array.isArray(result.layers)) throw failure('MCP_INTERFACE_UNAVAILABLE');
    const layer = result.layers.map(record).find((layer) => {
      const source = record(layer.name);
      return source.type === 'user' && !source.profile;
    });
    if (!layer) throw failure('MCP_INTERFACE_UNAVAILABLE');
    return {
      config: record(layer.config),
      ...(typeof layer.version === 'string' ? { version: layer.version } : {}),
    };
  }
  private async codex<T>(
    config: ProviderInstanceConfig,
    operation: (client: CodexAppServerClient) => Promise<T>,
  ): Promise<T> {
    const env = providerEnvironment(config);
    const client = new CodexAppServerClient(
      config.binaryPath,
      env.HOME || homedir(),
      { ...env, CODEX_HOME: dirname(mcpConfigTarget(config)) },
      this.processRegistry,
      { label: config.displayName },
    );
    this.clients.add(client);
    try {
      await client.request('initialize', {
        clientInfo: { name: 'hearth', version: '1.0.0' },
        capabilities: { experimentalApi: true },
      });
      client.notify('initialized', {});
      return await operation(client);
    } finally {
      await client.close();
      this.clients.delete(client);
    }
  }
  private async openCode<T>(
    config: ProviderInstanceConfig,
    operation: (client: any) => Promise<T>,
  ): Promise<T> {
    const owner = new OpenCodeServerOwner(config, this.processRegistry, 0);
    this.owners.add(owner);
    const controller = new AbortController();
    this.controllers.add(controller);
    const timeout = setTimeout(() => controller.abort(), 30_000);
    try {
      return await owner.withServer(controller.signal, async (server) => {
        const { createOpencodeClient } = await loadOpenCodeSdk();
        const password = providerEnvironment(config).OPENCODE_SERVER_PASSWORD;
        const requestFetch = ((request: RequestInfo | URL, init?: RequestInit) =>
          fetch(request, { ...init, signal: controller.signal })) as typeof fetch;
        const client = createOpencodeClient({
          baseUrl: server.url,
          ...(password
            ? {
                headers: {
                  Authorization: `Basic ${Buffer.from(`opencode:${password}`).toString('base64')}`,
                },
              }
            : {}),
          fetch: requestFetch,
        });
        return operation(client);
      });
    } finally {
      clearTimeout(timeout);
      this.controllers.delete(controller);
      await owner.dispose();
      this.owners.delete(owner);
    }
  }
  private async claudeAdd(config: ProviderInstanceConfig, input: McpAddInput): Promise<void> {
    const controller = new AbortController();
    this.controllers.add(controller);
    try {
      await new Promise<void>((resolveResult, reject) => {
        const child = execFile(
          config.binaryPath,
          ['mcp', 'add-json', '--scope', 'user', input.name, JSON.stringify(input.config)],
          {
            env: providerEnvironment(config),
            cwd: providerEnvironment(config).HOME || homedir(),
            timeout: 30_000,
            maxBuffer: 64 * 1024,
            signal: controller.signal,
          },
          (error) => (error ? reject(failure('MCP_OPERATION_FAILED')) : resolveResult()),
        );
        this.processRegistry?.track(child, { label: config.displayName });
      });
    } finally {
      this.controllers.delete(controller);
    }
  }
  private async writePi(
    path: string,
    current: ObjectRecord,
    name: string,
    value: ObjectRecord | undefined,
    conditional = false,
  ): Promise<void> {
    // Follow existing symlinks so shared Provider configuration keeps its original binding.
    const destination = await realpath(path).catch(async () => {
      const state = await lstat(path).catch((error: NodeJS.ErrnoException) => {
        if (error.code === 'ENOENT') return undefined;
        throw error;
      });
      // A missing symlink target needs repair; replacing the link would lose its binding.
      if (state?.isSymbolicLink()) throw failure('MCP_CONFIG_INVALID');
      return path;
    });
    await mkdir(dirname(destination), { recursive: true });
    const temporary = `${destination}.${randomUUID()}.tmp`;
    try {
      await writeFile(
        temporary,
        JSON.stringify(
          {
            ...current,
            mcpServers: Object.fromEntries(
              Object.entries({ ...record(current.mcpServers ?? {}), [name]: value }).filter(
                ([, entry]) => entry !== undefined,
              ),
            ),
          },
          null,
          2,
        ) + '\n',
        { mode: 0o600, flag: 'wx' },
      );
      if (conditional && JSON.stringify(await readJson(destination)) !== JSON.stringify(current))
        throw failure('MCP_EDIT_CONFLICT');
      await rename(temporary, destination);
    } finally {
      await unlink(temporary).catch(() => undefined);
    }
  }
  async close(): Promise<void> {
    const managedClosing = this.managed?.close();
    const editing = this.editor.close();
    this.closed = true;
    for (const controller of this.controllers) controller.abort();
    await Promise.all([...this.clients].map((client) => client.close()));
    await Promise.all([...this.owners].map((owner) => owner.dispose()));
    await Promise.allSettled(this.tasks);
    await editing;
    await managedClosing;
    this.unrecorded.clear();
    this.nativeInventories.clear();
    this.nativeErrors.clear();
  }
}
