import { McpEditSnapshots } from './mcp-edit-snapshots.ts';
import { createHash, randomUUID } from 'node:crypto';
import type {
  McpEditReadInput,
  McpEditSnapshot,
  McpEditUpdateInput,
  McpEditResult,
  McpInventory,
  McpServerConfig,
  ProviderInstanceConfig,
} from '@hearth/contracts';
import {
  McpServerConfigSchema,
  unsupportedMcpFields,
  nativeMcpHeaders,
  portableMcpHeaders,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import { expandHome } from './providers/shared.ts';

export type NativeMcpEntry = Record<string, unknown>;
export interface McpAssociation {
  providerId: string;
  target: string;
  name: string;
  groupId: string;
  fingerprint?: string;
}
export interface McpAssociationStore {
  get(providerId: string, target: string, name: string): string | undefined;
  save(providerId: string, target: string, name: string, groupId: string): void;
  list?(): McpAssociation[];
  fingerprint?(providerId: string, target: string, name: string, value: string): void;
  remove?(providerId: string, target: string, name: string): void;
  operations?(): string[];
  saveOperation?(id: string, value: string): void;
  removeOperation?(id: string): void;
}
function fail(code: string): never {
  throw new HearthRuntimeError(code, code, true);
}
function stable(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(stable);
  if (value && typeof value === 'object')
    return Object.fromEntries(
      Object.entries(value)
        .filter(([, v]) => v !== undefined)
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([k, v]) => [k, stable(v)]),
    );
  return value;
}
function readOnlyMcp(entry: NativeMcpEntry): string {
  const mask = (value: unknown): unknown =>
    typeof value === 'string'
      ? '••••••'
      : Array.isArray(value)
        ? value.map(mask)
        : value && typeof value === 'object'
          ? Object.fromEntries(Object.entries(value).map(([key, item]) => [key, mask(item)]))
          : value;
  const details = Object.fromEntries(
    Object.entries(entry).map(([key, value]) => {
      if (['type', 'command', 'cwd'].includes(key) && typeof value === 'string')
        return [key, value];
      if (key === 'url' && typeof value === 'string') {
        try {
          const url = new URL(value);
          url.username = '';
          url.password = '';
          url.search = '';
          url.hash = '';
          return [key, url.href];
        } catch {
          return [key, '••••••'];
        }
      }
      return [key, mask(value)];
    }),
  );
  return JSON.stringify(details, null, 2);
}
/** Enablement is intentionally independent of connection identity. */
export function mcpFingerprint(entry: NativeMcpEntry): string {
  const { enabled: _enabled, ...connection } = structuredClone(entry);
  // Native aliases and omitted empty defaults must not turn a formatting change into a split.
  if (['stdio', 'local', 'http', 'remote', 'streamable-http'].includes(String(connection.type)))
    delete connection.type;
  if (Array.isArray(connection.command)) {
    connection.args = connection.command.slice(1);
    connection.command = connection.command[0];
  }
  for (const [native, common] of Object.entries({
    environment: 'env',
    env_vars: 'envVars',
    http_headers: 'headers',
    env_http_headers: 'envHeaders',
    bearer_token_env_var: 'bearerTokenEnvVar',
  })) {
    if (Object.hasOwn(connection, native)) {
      connection[common] = connection[native];
      delete connection[native];
    }
  }
  if (
    connection.headers &&
    typeof connection.headers === 'object' &&
    !Array.isArray(connection.headers)
  ) {
    const normalized = portableMcpHeaders(
      connection.headers as Record<string, string>,
      Object.hasOwn(entry, 'http_headers') ? 'codex' : undefined,
    );
    delete connection.headers;
    Object.assign(
      connection,
      normalized,
      connection.envHeaders
        ? {
            envHeaders: {
              ...normalized.envHeaders,
              ...(connection.envHeaders as Record<string, string>),
            },
          }
        : {},
    );
  }
  for (const key of ['env', 'headers', 'envHeaders', 'args', 'envVars']) {
    const value = connection[key];
    if (value && typeof value === 'object' && Object.keys(value).length === 0)
      delete connection[key];
  }
  for (const key of ['headers', 'envHeaders']) {
    const value = connection[key];
    if (value && typeof value === 'object' && !Array.isArray(value))
      connection[key] = Object.fromEntries(
        Object.entries(value).map(([name, item]) => [name.toLowerCase(), item]),
      );
  }
  if (typeof connection.cwd === 'string') connection.cwd = expandHome(connection.cwd);
  return createHash('sha256')
    .update(JSON.stringify(stable(connection)))
    .digest('hex');
}
const owned = [
  'type',
  'command',
  'args',
  'env',
  'environment',
  'env_vars',
  'envVars',
  'cwd',
  'url',
  'headers',
  'http_headers',
  'env_http_headers',
  'envHeaders',
  'bearer_token_env_var',
  'bearerTokenEnvVar',
];
export function portableMcp(
  entry: NativeMcpEntry,
  kind: ProviderInstanceConfig['kind'],
): McpServerConfig | undefined {
  const type = entry.type;
  if (type && !['stdio', 'local', 'http', 'remote', 'streamable-http'].includes(String(type)))
    return undefined;
  const command = Array.isArray(entry.command) ? entry.command[0] : entry.command;
  const config =
    typeof entry.url === 'string'
      ? {
          type: 'http',
          url: entry.url,
          ...portableMcpHeaders(
            (entry.headers ?? entry.http_headers ?? {}) as Record<string, string>,
            kind,
          ),
          ...(entry.bearer_token_env_var || entry.bearerTokenEnvVar
            ? { bearerTokenEnvVar: entry.bearer_token_env_var ?? entry.bearerTokenEnvVar }
            : {}),
          ...(entry.env_http_headers || entry.envHeaders
            ? { envHeaders: entry.env_http_headers ?? entry.envHeaders }
            : {}),
        }
      : {
          type: 'stdio',
          command,
          args: Array.isArray(entry.command) ? entry.command.slice(1) : (entry.args ?? []),
          ...(entry.env || entry.environment ? { env: entry.env ?? entry.environment } : {}),
          ...(entry.env_vars || entry.envVars ? { envVars: entry.env_vars ?? entry.envVars } : {}),
          ...(entry.cwd ? { cwd: entry.cwd } : {}),
        };
  const result = McpServerConfigSchema.safeParse(config);
  return result.success && !unsupportedMcpFields(result.data, kind).length
    ? result.data
    : undefined;
}
export function mergeMcpEntry(
  previous: NativeMcpEntry,
  portable: McpServerConfig,
  kind: ProviderInstanceConfig['kind'],
): NativeMcpEntry {
  if (unsupportedMcpFields(portable, kind).length) fail('MCP_FIELDS_UNSUPPORTED');
  const before = portableMcp(previous, kind);
  if (!before) fail('MCP_INTERFACE_UNAVAILABLE');
  const extras = Object.fromEntries(
    Object.entries(previous).filter(([key]) => !owned.includes(key)),
  );
  if (before.type !== portable.type && Object.keys(extras).some((key) => key !== 'enabled'))
    fail('MCP_FIELDS_UNSUPPORTED');
  if (kind === 'codex')
    return {
      ...extras,
      ...(portable.type === 'stdio'
        ? {
            command: portable.command,
            args: portable.args,
            ...(portable.env ? { env: portable.env } : {}),
            ...(portable.envVars ? { env_vars: portable.envVars } : {}),
            ...(portable.cwd ? { cwd: expandHome(portable.cwd) } : {}),
          }
        : {
            url: portable.url,
            ...(portable.headers ? { http_headers: portable.headers } : {}),
            ...(portable.bearerTokenEnvVar
              ? { bearer_token_env_var: portable.bearerTokenEnvVar }
              : {}),
            ...(portable.envHeaders ? { env_http_headers: portable.envHeaders } : {}),
          }),
    };
  if (kind === 'opencode')
    return {
      ...extras,
      ...(portable.type === 'stdio'
        ? {
            type: 'local',
            command: [portable.command, ...portable.args],
            ...(portable.env ? { environment: portable.env } : {}),
          }
        : {
            type: 'remote',
            url: portable.url,
            headers: nativeMcpHeaders(portable, kind),
          }),
    };
  return {
    ...extras,
    ...(portable.type === 'http'
      ? { type: 'http', url: portable.url, headers: nativeMcpHeaders(portable, kind) }
      : portable),
    ...(portable.type === 'stdio' && portable.cwd ? { cwd: expandHome(portable.cwd) } : {}),
  };
}
type Member = McpEditSnapshot['members'][number];
type OperationMember = Member & { after?: string; detached?: boolean };
interface EditOperation {
  id: string;
  groupId?: string;
  name: string;
  members: OperationMember[];
  preserveDefaultCwd?: boolean;
  baseline?: string;
  source?: { providerId: string; target: string; fingerprint: string };
}
interface Hooks {
  resolve(id: string): ProviderInstanceConfig | undefined;
  target(config: ProviderInstanceConfig): string;
  available(id: string): boolean;
  raw(config: ProviderInstanceConfig, name: string): Promise<NativeMcpEntry | undefined>;
  write(
    id: string,
    target: string,
    name: string,
    expected: string,
    config: McpServerConfig,
    planned: (entry: NativeMcpEntry) => void,
  ): Promise<McpInventory>;
  remove(id: string, target: string, name: string, expected?: string): Promise<McpInventory>;
  defaultDirectory: string;
}

/** Owns editor snapshots and resumable fan-out; durable records contain hashes, never payloads. */
export class McpEditor {
  private closed = false;
  private snapshots = new McpEditSnapshots<McpEditSnapshot>();
  private pending = new Map<string, EditOperation>();
  private legacyChecks = new Map<string, Promise<void>>();
  private running = new Map<string, Promise<McpEditResult>>();
  constructor(
    private store: McpAssociationStore | undefined,
    private hooks: Hooks,
  ) {
    for (const value of store?.operations?.() ?? []) {
      const operation = JSON.parse(value) as EditOperation;
      this.pending.set(operation.id, operation);
    }
  }
  private persist(operation: EditOperation) {
    this.store?.saveOperation?.(operation.id, JSON.stringify(operation));
    this.pending.set(operation.id, operation);
  }
  private removeAssociation(a: McpAssociation) {
    this.store?.remove?.(a.providerId, a.target, a.name);
    for (const operation of this.pending.values()) {
      const member = operation.members.find(
        (m) => m.providerInstanceId === a.providerId && m.target === a.target && m.name === a.name,
      );
      if (member && !member.detached) {
        member.detached = true;
        member.status = 'failed';
        member.error = 'MCP_EDIT_CONFLICT';
        this.persist(operation);
      }
    }
  }
  private associations() {
    return this.store?.list?.() ?? [];
  }
  private operationFor(id: string, target: string, name: string) {
    return [...this.pending.values()].find((operation) =>
      operation.members.some(
        (m) => !m.detached && m.providerInstanceId === id && m.target === target && m.name === name,
      ),
    );
  }
  pendingFor(id: string, target: string, name: string) {
    return !!this.operationFor(id, target, name);
  }
  private baseline(entry: NativeMcpEntry, kind: ProviderInstanceConfig['kind']) {
    const config = portableMcp(entry, kind);
    if (!config) return undefined;
    if (
      config.type === 'stdio' &&
      config.cwd &&
      expandHome(config.cwd) === expandHome(this.hooks.defaultDirectory)
    )
      delete config.cwd;
    if (config.type === 'stdio') {
      if (!Object.keys(config.env ?? {}).length) delete config.env;
      if (!config.envVars?.length) delete config.envVars;
    } else {
      if (!Object.keys(config.headers ?? {}).length) delete config.headers;
      if (!Object.keys(config.envHeaders ?? {}).length) delete config.envHeaders;
    }
    return config;
  }
  async validate(
    provider: ProviderInstanceConfig,
    entries: Record<string, unknown>,
    partial = false,
  ): Promise<void> {
    const target = this.hooks.target(provider);
    const associations = this.associations().filter(
      (a) => a.providerId === provider.instanceId && a.target === target,
    );
    for (const a of associations) {
      if (partial && !Object.hasOwn(entries, a.name)) continue;
      const entry = entries[a.name] as NativeMcpEntry | undefined;
      if (!entry) {
        this.removeAssociation(a);
        continue;
      }
      if (!a.fingerprint) {
        let check = this.legacyChecks.get(a.groupId);
        if (!check) {
          check = this.initializeLegacy(a.groupId);
          this.legacyChecks.set(a.groupId, check);
        }
        try {
          await check;
        } finally {
          this.legacyChecks.delete(a.groupId);
        }
        continue;
      }
      const hash = mcpFingerprint(entry);
      const operation = this.operationFor(a.providerId, target, a.name);
      const member = operation?.members.find(
        (m) => m.providerInstanceId === a.providerId && m.target === target && m.name === a.name,
      );
      if (hash !== a.fingerprint && hash !== member?.after) this.removeAssociation(a);
    }
  }
  private async initializeLegacy(groupId: string) {
    if ([...this.pending.values()].some((operation) => operation.groupId === groupId)) return;
    const members = this.associations().filter((a) => a.groupId === groupId);
    const loaded = await Promise.all(
      members.map(async (a) => {
        const provider = this.hooks.resolve(a.providerId);
        if (
          !provider ||
          this.hooks.target(provider) !== a.target ||
          !this.hooks.available(a.providerId)
        )
          return undefined;
        try {
          const entry = await this.hooks.raw(provider, a.name);
          return entry ? { a, entry, baseline: this.baseline(entry, provider.kind) } : undefined;
        } catch {
          return undefined;
        }
      }),
    );
    const available = loaded.filter((item) => item !== undefined);
    if (
      new Set(
        available.map((item) =>
          JSON.stringify(
            stable({
              config: item.baseline,
              extensions: Object.fromEntries(
                Object.entries(item.entry).filter(
                  ([key]) => key !== 'enabled' && !owned.includes(key),
                ),
              ),
            }),
          ),
        ),
      ).size > 1 ||
      available.some((item) => !item.baseline)
    ) {
      for (const item of available) this.removeAssociation(item.a);
    } else if (available.length === members.length) {
      for (const item of available)
        this.store?.fingerprint?.(
          item.a.providerId,
          item.a.target,
          item.a.name,
          mcpFingerprint(item.entry),
        );
    }
  }
  record(id: string, target: string, name: string, entry: NativeMcpEntry) {
    this.store?.fingerprint?.(id, target, name, mcpFingerprint(entry));
  }
  async read(input: McpEditReadInput): Promise<McpEditSnapshot> {
    if (this.closed) fail('MCP_CLOSED');
    const provider = this.hooks.resolve(input.providerInstanceId);
    if (!provider) fail('MCP_PROVIDER_MISSING');
    const target = this.hooks.target(provider);
    if (!this.hooks.available(provider.instanceId)) fail('MCP_PROVIDER_MISSING');
    const seed = await this.hooks.raw(provider, input.name);
    if (!seed) fail('MCP_CONFIG_INVALID');
    await this.validate(provider, { [input.name]: seed }, true);
    const groupId = this.store?.get(provider.instanceId, target, input.name);
    const targets: Array<{
      providerId: string;
      target: string;
      name: string;
      fingerprint?: string;
      groupId?: string;
    }> = groupId
      ? this.associations().filter((a) => a.groupId === groupId)
      : [{ providerId: provider.instanceId, target, name: input.name }];
    const operation = this.operationFor(provider.instanceId, target, input.name);
    const members: Member[] = [];
    let portable: McpServerConfig | undefined;
    for (const a of targets) {
      const p = this.hooks.resolve(a.providerId);
      const member: Member = {
        providerInstanceId: a.providerId as Member['providerInstanceId'],
        name: a.name,
        target: a.target,
        displayName: p?.displayName ?? a.providerId,
        kind: p?.kind ?? provider.kind,
        status: 'pending',
        ...('fingerprint' in a && a.fingerprint ? { revision: a.fingerprint } : {}),
      };
      try {
        if (!p || !this.hooks.available(a.providerId) || this.hooks.target(p) !== a.target)
          fail('MCP_PROVIDER_MISSING');
        const entry = await this.hooks.raw(p, a.name);
        if (!entry) fail('MCP_CONFIG_INVALID');
        const revision = mcpFingerprint(entry);
        const saved = operation?.members.find(
          (m) => m.providerInstanceId === a.providerId && m.target === a.target,
        );
        if (a.fingerprint && revision !== a.fingerprint && revision !== saved?.after) {
          this.removeAssociation({ ...a, groupId: groupId! });
          continue;
        }
        member.revision = revision;
        member.status = saved?.status ?? 'pending';
        portable ??= portableMcp(entry, p.kind);
      } catch (e) {
        member.error = e instanceof HearthRuntimeError ? e.code : 'MCP_OPERATION_FAILED';
        member.status = 'failed';
      }
      members.push(member);
    }
    if (
      portable?.type === 'stdio' &&
      portable.cwd &&
      expandHome(portable.cwd) === expandHome(this.hooks.defaultDirectory) &&
      members.some((m) => m.kind !== 'codex' && m.kind !== 'pi')
    )
      delete portable.cwd;
    if (operation?.source) portable = await this.loadSource(operation);
    const snapshot: McpEditSnapshot = {
      editId: randomUUID(),
      name: input.name,
      ...(groupId ? { groupId } : {}),
      ...(portable
        ? { config: portable }
        : {
            readOnlyDetails: readOnlyMcp(seed),
          }),
      members,
      ...(operation ? { operationId: operation.id } : {}),
    };
    if (this.closed) fail('MCP_CLOSED');
    this.snapshots.set(snapshot.editId, snapshot);
    return snapshot;
  }
  /** Releases a dialog's payload without canceling durable partial-write recovery. */
  release(editId: string): void {
    this.snapshots.delete(editId);
  }
  private async loadSource(operation: EditOperation): Promise<McpServerConfig> {
    let unavailable = false;
    for (const member of operation.members.filter((m) => m.after && !m.detached)) {
      const provider = this.hooks.resolve(member.providerInstanceId);
      if (
        !provider ||
        !this.hooks.available(member.providerInstanceId) ||
        this.hooks.target(provider) !== member.target
      ) {
        unavailable = true;
        continue;
      }
      let entry: NativeMcpEntry | undefined;
      try {
        entry = await this.hooks.raw(provider, member.name);
      } catch {
        unavailable = true;
        continue;
      }
      if (!entry || mcpFingerprint(entry) !== member.after) continue;
      const config = portableMcp(entry, provider.kind);
      if (!config) fail('MCP_INTERFACE_UNAVAILABLE');
      operation.source = {
        providerId: member.providerInstanceId,
        target: member.target,
        fingerprint: member.after!,
      };
      this.persist(operation);
      if (
        operation.preserveDefaultCwd &&
        config.type === 'stdio' &&
        config.cwd &&
        expandHome(config.cwd) === expandHome(this.hooks.defaultDirectory)
      )
        delete config.cwd;
      return config;
    }
    if (unavailable) fail('MCP_PROVIDER_MISSING');
    this.store?.removeOperation?.(operation.id);
    this.pending.delete(operation.id);
    fail('MCP_EDIT_CONFLICT');
  }
  async update(input: McpEditUpdateInput): Promise<McpEditResult> {
    if (this.closed) fail('MCP_CLOSED');
    const snapshot = this.snapshots.get(input.editId);
    if (!snapshot || !snapshot.config) fail('MCP_EDIT_EXPIRED');
    if (input.config.type !== snapshot.config.type) fail('MCP_TRANSPORT_IMMUTABLE');
    if (snapshot.operationId) return this.retry(snapshot.operationId);
    for (const member of snapshot.members) {
      if (unsupportedMcpFields(input.config, member.kind).length) fail('MCP_FIELDS_UNSUPPORTED');
      if (this.operationFor(member.providerInstanceId, member.target, member.name))
        fail('MCP_EDIT_CONFLICT');
    }
    const operation: EditOperation = {
      id: randomUUID(),
      name: snapshot.name,
      groupId: snapshot.groupId,
      preserveDefaultCwd:
        !!snapshot.groupId && snapshot.members.some((m) => m.kind !== 'codex' && m.kind !== 'pi'),
      members: snapshot.members.map((m) => ({ ...m, status: 'pending' })),
      baseline: this.commonFingerprint(snapshot.config),
    };
    this.persist(operation);
    const result = await this.execute(operation, input.config);
    if (this.pending.has(operation.id)) snapshot.operationId = operation.id;
    else if (result.complete) this.snapshots.delete(input.editId);
    return result;
  }
  async remove(editId: string): Promise<McpEditResult> {
    if (this.closed) fail('MCP_CLOSED');
    const snapshot = this.snapshots.get(editId);
    if (!snapshot) fail('MCP_EDIT_EXPIRED');
    const active = this.running.get(editId);
    if (active) return active;
    const task = this.removeMembers(snapshot).finally(() => this.running.delete(editId));
    this.running.set(editId, task);
    return task;
  }
  private async removeMembers(snapshot: McpEditSnapshot): Promise<McpEditResult> {
    const inventories: McpInventory[] = [];
    const members = snapshot.members.map((member) => ({
      ...member,
      status: 'pending' as Member['status'],
    }));
    for (const member of members) {
      try {
        const inventory = await this.hooks.remove(
          member.providerInstanceId,
          member.target,
          member.name,
          member.revision,
        );
        inventories.push(inventory);
        this.removeAssociation({
          providerId: member.providerInstanceId,
          target: member.target,
          name: member.name,
          groupId: snapshot.groupId ?? '',
        });
        member.status = 'saved';
        delete member.error;
      } catch (error) {
        member.status = 'failed';
        member.error = error instanceof HearthRuntimeError ? error.code : 'MCP_OPERATION_FAILED';
      }
    }
    for (const operation of this.pending.values()) {
      if (operation.members.every((member) => member.detached)) {
        this.store?.removeOperation?.(operation.id);
        this.pending.delete(operation.id);
      }
    }
    const complete = members.every((member) => member.status === 'saved');
    // Keep only failed targets in the snapshot so a retry cannot delete a recreated server.
    snapshot.members = members.filter((member) => member.status !== 'saved');
    if (complete) this.snapshots.delete(snapshot.editId);
    return { operationId: snapshot.editId, complete, members, inventories };
  }
  private commonFingerprint(config: McpServerConfig): string {
    // mcpFingerprint owns deep cloning and empty-field normalization.
    const copy = { ...config };
    if (
      copy.type === 'stdio' &&
      copy.cwd &&
      expandHome(copy.cwd) === expandHome(this.hooks.defaultDirectory)
    )
      delete copy.cwd;
    return mcpFingerprint(copy);
  }
  async retry(id: string) {
    if (this.closed) fail('MCP_CLOSED');
    const active = this.running.get(id);
    if (active) return active;
    const operation = this.pending.get(id);
    if (!operation) fail('MCP_EDIT_EXPIRED');
    const result = await this.execute(operation, await this.loadSource(operation));
    if (result.complete)
      for (const [editId, snapshot] of this.snapshots.entries())
        if (snapshot.operationId === id) this.snapshots.delete(editId);
    return result;
  }
  private execute(operation: EditOperation, config: McpServerConfig): Promise<McpEditResult> {
    const active = this.running.get(operation.id);
    if (active) return active;
    const task = this.perform(operation, config).finally(() => this.running.delete(operation.id));
    this.running.set(operation.id, task);
    return task;
  }
  private async perform(
    operation: EditOperation,
    portable: McpServerConfig,
  ): Promise<McpEditResult> {
    const inventories: McpInventory[] = [];
    // Ordered writes let the first successful native configuration be the durable retry source.
    for (const member of operation.members) {
      if (member.status === 'saved' || member.detached) continue;
      try {
        const provider = this.hooks.resolve(member.providerInstanceId);
        if (
          !provider ||
          !this.hooks.available(member.providerInstanceId) ||
          this.hooks.target(provider) !== member.target
        )
          fail('MCP_PROVIDER_MISSING');
        if (
          operation.groupId &&
          this.store?.get(member.providerInstanceId, member.target, member.name) !==
            operation.groupId
        )
          fail('MCP_EDIT_CONFLICT');
        const entry = await this.hooks.raw(provider, member.name);
        if (!entry) fail('MCP_CONFIG_INVALID');
        const current = mcpFingerprint(entry);
        if (!member.revision && !member.after && operation.baseline) {
          const recovered = portableMcp(entry, provider.kind);
          if (recovered && this.commonFingerprint(recovered) === operation.baseline)
            member.revision = current;
        }
        if (current !== member.revision && current !== member.after) {
          if (operation.groupId)
            this.removeAssociation({
              providerId: member.providerInstanceId,
              target: member.target,
              name: member.name,
              groupId: operation.groupId,
            });
          fail('MCP_EDIT_CONFLICT');
        }
        if (current !== member.after) {
          const effective =
            operation.preserveDefaultCwd &&
            portable.type === 'stdio' &&
            !portable.cwd &&
            typeof entry.cwd === 'string' &&
            expandHome(entry.cwd) === expandHome(this.hooks.defaultDirectory)
              ? { ...portable, cwd: entry.cwd }
              : portable;
          const inventory = await this.hooks.write(
            member.providerInstanceId,
            member.target,
            member.name,
            current,
            effective,
            (next) => {
              member.after = mcpFingerprint(next);
              this.persist(operation);
            },
          );
          inventories.push(inventory);
        }
        member.status = 'saved';
        delete member.error;
        if (!operation.source)
          operation.source = {
            providerId: member.providerInstanceId,
            target: member.target,
            fingerprint: member.after!,
          };
        this.store?.fingerprint?.(
          member.providerInstanceId,
          member.target,
          member.name,
          member.after!,
        );
      } catch (e) {
        member.status = 'failed';
        member.error = e instanceof HearthRuntimeError ? e.code : 'MCP_OPERATION_FAILED';
        if (member.error === 'MCP_EDIT_CONFLICT') member.detached = true;
      }
      this.persist(operation);
    }
    let uncertainWrite = false;
    if (!operation.source)
      for (const member of operation.members.filter((m) => m.after)) {
        const provider = this.hooks.resolve(member.providerInstanceId);
        if (!provider || !this.hooks.available(member.providerInstanceId)) {
          uncertainWrite = true;
          continue;
        }
        try {
          const entry = await this.hooks.raw(provider, member.name);
          if (entry && mcpFingerprint(entry) === member.after) {
            operation.source = {
              providerId: member.providerInstanceId,
              target: member.target,
              fingerprint: member.after!,
            };
            this.persist(operation);
            break;
          }
        } catch {
          uncertainWrite = true;
        }
      }
    const complete = operation.members.every((m) => m.status === 'saved');
    if (
      complete ||
      operation.members.every((m) => m.status === 'saved' || m.detached) ||
      (!operation.source && !uncertainWrite)
    ) {
      this.store?.removeOperation?.(operation.id);
      this.pending.delete(operation.id);
    }
    return {
      operationId: operation.id,
      complete,
      pending: this.pending.has(operation.id),
      members: operation.members,
      inventories,
    };
  }
  async close() {
    this.closed = true;
    this.snapshots.clear();
    await Promise.allSettled(this.running.values());
  }
}
