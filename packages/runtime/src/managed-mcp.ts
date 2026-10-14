import { McpEditSnapshots } from './mcp-edit-snapshots.ts';
import { KeyedOperationQueue } from './keyed-operation-queue.ts';
import { randomUUID, createHash } from 'node:crypto';
import {
  McpServerConfigSchema,
  type McpServerConfig,
  type ProviderInstanceConfig,
  type ProviderInstanceId,
  type McpInventory,
  type McpEditSnapshot,
  type McpEditResult,
  type McpAuthState,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import type { ManagedMcpProxy } from './managed-mcp-proxy.ts';

export interface McpSecretVault {
  encrypt(value: string): Promise<string>;
  decrypt(value: string): Promise<string>;
  openAuthorization(url: string): Promise<void>;
}
export interface ManagedMcpStore {
  listManagedMcp(): Array<{ id: string; encrypted: string }>;
  saveManagedMcp(id: string, encrypted: string): void;
  removeManagedMcp(id: string): void;
}
export interface ManagedMcpRecord {
  id: string;
  name: string;
  config: Extract<McpServerConfig, { type: 'http' }>;
  providers: Record<string, boolean>;
  revision: string;
  connectionVerified?: boolean;
  authGeneration?: string;
  oauthClient?: import('@hearth/contracts').McpOAuthClient;
  oauth?: {
    client?: Record<string, unknown>;
    tokens?: Record<string, unknown>;
    expiresAt?: number;
    discovery?: unknown;
  };
}
/** Keeps provider-visible names readable without merging distinct case-sensitive MCP names. */
export function managedMcpAlias(name: string): string {
  const readable = name.replace(/[^A-Za-z0-9_-]/g, '_');
  if (readable === name && name.length <= 48 && name.length > 0) return `hearth_managed_${name}`;
  // Imported native names may contain unsupported characters or exceed provider limits.
  const suffix = createHash('sha256').update(name).digest('hex').slice(0, 8);
  return `hearth_managed_${readable.slice(0, 39) || 'server'}_${suffix}`;
}

/** Native names and injected aliases must occupy disjoint namespaces in one provider. */
function assertManagedMcpNames(names: string[]): void {
  const originals = new Set(names);
  const aliases = names.map(managedMcpAlias);
  if (new Set(aliases).size !== aliases.length || aliases.some((alias) => originals.has(alias)))
    throw managedMcpError('MCP_NAME_EXISTS');
}

export interface SessionMcpBinding {
  name: string;
  alias: string;
  enabled: boolean;
  url: string;
  headers: Record<string, string>;
}
/** Allocate process-local aliases without replacing native entries or another managed alias.
 * Keep this function self-contained: Terminal embeds it in Pi's temporary extension. */
export function allocateSessionMcpAliases(
  bindings: SessionMcpBinding[],
  nativeNames: ReadonlySet<string>,
): SessionMcpBinding[] {
  const occupied = new Set([...nativeNames, ...bindings.map((binding) => binding.name)]);
  const preferred = new Set(bindings.map((binding) => binding.alias));
  const allocated = new Map<string, string>();
  // Resolve collisions consistently even if the inventory order changes.
  for (const binding of [...bindings].sort((a, b) =>
    a.name < b.name ? -1 : a.name > b.name ? 1 : 0,
  )) {
    let alias = binding.alias;
    if (occupied.has(alias)) {
      let suffix = 2;
      do {
        const tail = `_${suffix++}`;
        alias = binding.alias.slice(0, 64 - tail.length) + tail;
      } while (occupied.has(alias) || preferred.has(alias));
    }
    occupied.add(alias);
    allocated.set(binding.name, alias);
  }
  return bindings.map((binding) => ({ ...binding, alias: allocated.get(binding.name)! }));
}

export interface SessionMcpAccess {
  prepare(provider: ProviderInstanceConfig, sessionId: string): Promise<SessionMcpBinding[]>;
  release(sessionId: string): void;
  snapshotKey?(provider: ProviderInstanceConfig): Promise<string>;
}
export function managedMcpError(code: string): HearthRuntimeError {
  return new HearthRuntimeError(code, code, true);
}

/** Application-only configuration. Native provider files are never written by this service. */
export class ManagedMcp implements SessionMcpAccess {
  private vault?: McpSecretVault;
  private records?: Map<string, ManagedMcpRecord>;
  private loading?: Promise<Map<string, ManagedMcpRecord>>;
  private proxy?: ManagedMcpProxy;
  private proxyStarting?: Promise<ManagedMcpProxy>;
  private readonly edits = new McpEditSnapshots<{ id: string; revision: string }>();
  private readonly states = new Map<string, McpAuthState>();
  private readonly authorizations = new KeyedOperationQueue<string>();
  private mutation: Promise<unknown> = Promise.resolve();
  private closed = false;
  private startupGate: Promise<void> = Promise.resolve();
  private releaseCloseGate!: () => void;
  private readonly closeGate = new Promise<void>((resolve) => {
    this.releaseCloseGate = resolve;
  });
  constructor(
    private readonly store: ManagedMcpStore,
    private readonly resolve: (id: ProviderInstanceId) => ProviderInstanceConfig | undefined,
    private readonly changed: (id: string, state: McpAuthState) => void,
  ) {}
  setStartupGate(gate: Promise<void>) {
    this.startupGate = gate;
  }
  setVault(vault: McpSecretVault) {
    this.vault = vault;
  }
  requireVault(): McpSecretVault {
    if (!this.vault) throw managedMcpError('MCP_SECURE_STORAGE_UNAVAILABLE');
    return this.vault;
  }
  private async load() {
    if (this.closed) throw managedMcpError('MCP_CLOSED');
    if (this.records) return this.records;
    if (!this.loading)
      this.loading = (async () => {
        const rows = this.store.listManagedMcp();
        if (rows.length) await this.afterPaint();
        if (rows.length > 128) throw managedMcpError('MCP_LIMIT_EXCEEDED');
        const entries = await Promise.all(
          rows.map(async ({ id, encrypted }) => {
            const value = JSON.parse(
              await this.requireVault().decrypt(encrypted),
            ) as ManagedMcpRecord;
            const config = McpServerConfigSchema.parse(value.config);
            if (value.id !== id || config.type !== 'http')
              throw managedMcpError('MCP_CONFIG_INVALID');
            return [id, { ...value, config }] as const;
          }),
        );
        if (this.closed) throw managedMcpError('MCP_CLOSED');
        return (this.records = new Map(entries));
      })().finally(() => {
        this.loading = undefined;
      });
    return this.loading;
  }
  private serialize<T>(work: () => Promise<T>): Promise<T> {
    const task = this.mutation.then(work);
    this.mutation = task.catch(() => undefined);
    return task;
  }
  async persist(record: ManagedMcpRecord, guard: () => boolean = () => true) {
    if (this.closed) throw managedMcpError('MCP_CLOSED');
    const json = JSON.stringify(record);
    if (
      Buffer.byteLength(json) > 256 * 1024 ||
      [...(await this.load()).values()]
        .filter((r) => r.id !== record.id)
        .reduce((size, r) => size + Buffer.byteLength(JSON.stringify(r)), Buffer.byteLength(json)) >
        8 * 1024 * 1024
    )
      throw managedMcpError('MCP_LIMIT_EXCEEDED');
    const encrypted = await this.requireVault().encrypt(json);
    if (this.closed) throw managedMcpError('MCP_CLOSED');
    if (!guard()) throw managedMcpError('MCP_AUTH_REQUIRED');
    this.store.saveManagedMcp(record.id, encrypted);
    (await this.load()).set(record.id, record);
  }
  async markConnectionVerified(original: ManagedMcpRecord, guard: () => boolean) {
    return this.serialize(async () => {
      const current = await this.get(original.id);
      if (
        current.revision !== original.revision ||
        current.authGeneration !== original.authGeneration
      )
        throw managedMcpError('MCP_EDIT_CONFLICT');
      await this.persist({ ...current, connectionVerified: true }, guard);
    });
  }
  async saveOAuth(
    original: ManagedMcpRecord,
    oauth: ManagedMcpRecord['oauth'],
    guard: () => boolean = () => true,
  ) {
    return this.serialize(async () => {
      const current = await this.get(original.id);
      if (
        current.revision !== original.revision ||
        current.authGeneration !== original.authGeneration
      )
        throw managedMcpError('MCP_EDIT_CONFLICT');
      await this.persist({ ...current, oauth }, guard);
    });
  }
  state(record: ManagedMcpRecord): McpAuthState {
    return (
      this.states.get(record.id) ??
      (record.oauth?.tokens
        ? 'authorized'
        : record.connectionVerified
          ? 'configured'
          : Object.keys(record.config.headers ?? {}).some(
                (k) => k.toLowerCase() === 'authorization',
              ) || record.config.bearerTokenEnvVar
            ? 'configured'
            : 'unauthorized')
    );
  }
  nameFor(id: string): string | undefined {
    return this.records?.get(id)?.name;
  }
  setState(id: string, state: McpAuthState) {
    if (this.closed || this.states.get(id) === state) return;
    this.states.set(id, state);
    this.changed(id, state);
  }
  async get(id: string) {
    const value = (await this.load()).get(id);
    if (!value) throw managedMcpError('MCP_CONFIG_INVALID');
    return value;
  }
  async inventory(providerInstanceId: ProviderInstanceId): Promise<McpInventory> {
    const records = [...(await this.load()).values()];
    return {
      providerInstanceId,
      target: 'Hearth',
      canToggle: true,
      servers: records
        .filter((r) => Object.hasOwn(r.providers, providerInstanceId))
        .map((r) => ({
          name: r.name,
          transport: 'http',
          endpoint: this.publicUrl(r.config.url),
          enabled: r.providers[providerInstanceId]!,
          groupId: r.id,
          managedId: r.id,
          authState: this.state(r),
        })),
    };
  }
  private publicUrl(value: string) {
    const url = new URL(value);
    url.username = '';
    url.password = '';
    url.search = '';
    url.hash = '';
    return url.href;
  }
  async add(input: {
    providerInstanceId: ProviderInstanceId;
    name: string;
    config: McpServerConfig;
    groupId?: string;
    oauthClient?: import('@hearth/contracts').McpOAuthClient;
    providerStates?: Record<string, boolean>;
  }) {
    return this.serialize(async () => {
      const providerStates = input.providerStates ?? { [input.providerInstanceId]: true };
      if (!/^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$/.test(input.name))
        throw managedMcpError('MCP_CONFIG_INVALID');
      for (const id of Object.keys(providerStates)) {
        const provider = this.resolve(id as ProviderInstanceId);
        if (!provider?.enabled || (provider.kind === 'opencode' && provider.serverUrl))
          throw managedMcpError('MCP_INTERFACE_UNAVAILABLE');
      }
      if (input.config.type !== 'http') throw managedMcpError('MCP_FIELDS_UNSUPPORTED');
      if (input.name === 'hearth_agents' || input.name.startsWith('hearth-agents-'))
        throw managedMcpError('MCP_NAME_RESERVED');
      const records = await this.load();
      const id = input.groupId ?? randomUUID();
      const existing = records.get(id);
      if (
        [...records.values()].some(
          (r) =>
            r.id !== id &&
            r.name === input.name &&
            Object.keys(providerStates).some((id) => Object.hasOwn(r.providers, id)),
        )
      )
        throw managedMcpError('MCP_NAME_EXISTS');
      for (const providerId of Object.keys(providerStates)) {
        assertManagedMcpNames([
          ...[...records.values()]
            .filter((r) => r.id !== id && Object.hasOwn(r.providers, providerId))
            .map((r) => r.name),
          input.name,
        ]);
      }
      if (!existing && records.size >= 128) throw managedMcpError('MCP_LIMIT_EXCEEDED');
      if (
        existing &&
        (existing.name !== input.name ||
          JSON.stringify(existing.config) !== JSON.stringify(input.config) ||
          JSON.stringify(existing.oauthClient) !== JSON.stringify(input.oauthClient))
      )
        throw managedMcpError('MCP_EDIT_CONFLICT');
      await this.persist({
        ...existing,
        id,
        name: input.name,
        config: input.config,
        oauthClient: input.oauthClient,
        providers: { ...existing?.providers, ...providerStates },
        revision: randomUUID(),
      });
      this.changed(id, this.state(await this.get(id)));
    });
  }
  async find(providerId: ProviderInstanceId, name: string) {
    return [...(await this.load()).values()].find(
      (r) => r.name === name && Object.hasOwn(r.providers, providerId),
    );
  }
  async read(record: ManagedMcpRecord): Promise<McpEditSnapshot> {
    const editId = randomUUID();
    this.edits.set(editId, {
      id: record.id,
      revision: record.revision,
    });
    return {
      editId,
      name: record.name,
      groupId: record.id,
      managedId: record.id,
      authState: this.state(record),
      config: record.config,
      oauthClient: record.oauthClient,
      members: this.members(record),
    };
  }
  private members(record: ManagedMcpRecord) {
    return Object.keys(record.providers).flatMap((id) => {
      const config = this.resolve(id as ProviderInstanceId);
      return config
        ? [
            {
              providerInstanceId: config.instanceId,
              name: record.name,
              target: 'Hearth',
              displayName: config.displayName,
              kind: config.kind,
              revision: record.revision,
              status: 'saved' as const,
            },
          ]
        : [];
    });
  }
  ownsEdit(editId: string) {
    return this.edits.get(editId) !== undefined;
  }
  releaseEdit(editId: string): void {
    this.edits.delete(editId);
  }
  private async fromEdit(editId: string) {
    const edit = this.edits.get(editId);
    if (!edit) throw managedMcpError('MCP_EDIT_EXPIRED');
    const record = await this.get(edit.id);
    if (record.revision !== edit.revision) throw managedMcpError('MCP_EDIT_CONFLICT');
    return record;
  }
  async update(
    editId: string,
    config: McpServerConfig,
    oauthClient?: import('@hearth/contracts').McpOAuthClient,
  ): Promise<McpEditResult['members']> {
    return this.serialize(async () => {
      const record = await this.fromEdit(editId);
      if (config.type !== 'http') throw managedMcpError('MCP_TRANSPORT_IMMUTABLE');
      // Credentials are bound to the exact resource and configuration, never reused after an edit.
      await this.proxy?.cancel(record.id, false);
      const updated = {
        ...record,
        config,
        oauthClient,
        connectionVerified: undefined,
        oauth: undefined,
        revision: randomUUID(),
      };
      await this.persist(updated);
      this.states.delete(record.id);
      this.edits.delete(editId);
      this.changed(record.id, this.state(updated));
      return this.members(updated);
    });
  }
  async remove(editId: string) {
    return this.serialize(async () => {
      const record = await this.fromEdit(editId);
      await this.proxy?.revoke(record.id);
      this.store.removeManagedMcp(record.id);
      (await this.load()).delete(record.id);
      this.edits.delete(editId);
      this.states.delete(record.id);
      this.changed(record.id, 'unauthorized');
      return this.members(record);
    });
  }
  async toggle(id: ProviderInstanceId, name: string, enabled: boolean) {
    return this.serialize(async () => {
      const record = await this.find(id, name);
      if (!record) throw managedMcpError('MCP_CONFIG_INVALID');
      await this.persist({
        ...record,
        providers: { ...record.providers, [id]: enabled },
        revision: randomUUID(),
      });
    });
  }
  private async afterPaint() {
    await Promise.race([this.startupGate, this.closeGate]);
    if (this.closed) throw managedMcpError('MCP_CLOSED');
  }
  private async ensureProxy() {
    if (this.closed) throw managedMcpError('MCP_CLOSED');
    if (this.proxy) return this.proxy;
    if (!this.proxyStarting)
      this.proxyStarting = (async () => {
        await this.afterPaint();
        const { ManagedMcpProxy } = await import('./managed-mcp-proxy.ts');
        const proxy = new ManagedMcpProxy(this);
        await proxy.start();
        if (this.closed) {
          await proxy.close();
          throw managedMcpError('MCP_CLOSED');
        }
        return (this.proxy = proxy);
      })().finally(() => {
        this.proxyStarting = undefined;
      });
    return this.proxyStarting;
  }
  authorize(id: string, action: 'start' | 'cancel' | 'revoke') {
    return this.authorizations.enqueue(id, () => this.runAuthorization(id, action));
  }
  private async runAuthorization(id: string, action: 'start' | 'cancel' | 'revoke') {
    await this.get(id);
    if (action === 'start') await (await this.ensureProxy()).authorize(id);
    else if (action === 'cancel') await this.proxy?.cancel(id);
    else
      await this.serialize(async () => {
        const record = await this.get(id);
        await this.persist({
          ...record,
          oauth: undefined,
          connectionVerified: undefined,
          authGeneration: randomUUID(),
        });
        await this.proxy?.revoke(id);
        this.setState(id, 'unauthorized');
      });
    return { managedId: id, state: this.state(await this.get(id)) };
  }
  async detachProvider(providerId: ProviderInstanceId): Promise<void> {
    if (!this.records && !this.store.listManagedMcp().length) return;
    await this.serialize(async () => {
      for (const record of [...(await this.load()).values()]) {
        if (!Object.hasOwn(record.providers, providerId)) continue;
        const providers = { ...record.providers };
        delete providers[providerId];
        if (Object.keys(providers).length)
          await this.persist({ ...record, providers, revision: randomUUID() });
        else {
          await this.proxy?.revoke(record.id);
          this.store.removeManagedMcp(record.id);
          this.records!.delete(record.id);
          this.states.delete(record.id);
        }
        this.changed(
          record.id,
          this.records!.has(record.id) ? this.state(this.records!.get(record.id)!) : 'unauthorized',
        );
      }
    });
  }
  async snapshotKey(provider: ProviderInstanceConfig): Promise<string> {
    if (this.closed) throw managedMcpError('MCP_CLOSED');
    if (!this.records && !this.store.listManagedMcp().length) return '';
    const records = [...(await this.load()).values()].filter((r) =>
      Object.hasOwn(r.providers, provider.instanceId),
    );
    return records.length
      ? createHash('sha256')
          .update(JSON.stringify(records.map((r) => [r.id, r.revision, r.authGeneration]).sort()))
          .digest('hex')
      : '';
  }
  async prepare(provider: ProviderInstanceConfig, sessionId: string): Promise<SessionMcpBinding[]> {
    if (this.closed) throw managedMcpError('MCP_CLOSED');
    // Empty databases do not load the proxy module, open sockets or decrypt anything.
    if (!this.records && !this.store.listManagedMcp().length) return [];
    const records = [...(await this.load()).values()].filter((r) =>
      Object.hasOwn(r.providers, provider.instanceId),
    );
    if (!records.length) return [];
    if (provider.kind === 'opencode' && provider.serverUrl)
      throw managedMcpError('MCP_INTERFACE_UNAVAILABLE');
    // Validate persisted configurations too, before allocating any session routes.
    assertManagedMcpNames(records.map((record) => record.name));
    const proxy = await this.ensureProxy();
    return proxy.bindAll(records, sessionId, provider);
  }
  release(sessionId: string) {
    this.proxy?.release(sessionId);
  }
  async close() {
    this.closed = true;
    this.edits.clear();
    this.releaseCloseGate();
    await this.mutation;
    await this.proxyStarting?.catch(() => undefined);
    await this.proxy?.close();
    this.records?.clear();
    this.states.clear();
  }
}
