import { randomUUID } from 'node:crypto';
import {
  SshConnectionProfileIdSchema,
  SshTargetCreateSchema,
  SshTargetSchema,
  SshTargetUpdateSchema,
  type SshConfigHostListResult,
  type SshConnectionProfileId,
  type SshResolvedConfig,
  type SshTarget,
  type SshTargetCreate,
  type SshTargetUpdate,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import {
  discoverSshConfigHosts,
  listSshConfigHosts,
  resolveSshTarget,
  type SshExecutionTarget,
} from './ssh-config.ts';
import type { RuntimeStorage } from './storage.ts';

/** Owns durable non-secret SSH profiles and explicit OpenSSH config imports. */
export class SshTargetManager {
  private readonly storage: RuntimeStorage;
  private readonly configPath?: string;
  private identityResolver?: (target: SshTarget, config: SshResolvedConfig) => string | undefined;

  /** Installs the Runtime-only managed identity overlay for every SSH consumer. */
  setIdentityResolver(
    resolve: (target: SshTarget, config: SshResolvedConfig) => string | undefined,
  ): void {
    this.identityResolver = resolve;
  }

  constructor(storage: RuntimeStorage, configPath?: string) {
    this.storage = storage;
    this.configPath = configPath;
  }

  list(): SshTarget[] {
    return this.storage.listSshTargets();
  }

  add(input: SshTargetCreate): SshTarget {
    const value = SshTargetCreateSchema.parse(input);
    const now = new Date().toISOString();
    return this.storage.saveSshTarget(
      SshTargetSchema.parse({ ...value, id: randomUUID(), createdAt: now, updatedAt: now }),
    );
  }

  update(id: SshConnectionProfileId, patch: SshTargetUpdate): SshTarget {
    const profileId = SshConnectionProfileIdSchema.parse(id);
    const current = this.require(profileId);
    const update = SshTargetUpdateSchema.parse(patch);
    return this.storage.saveSshTarget(
      SshTargetSchema.parse({
        ...current,
        ...update,
        id: profileId,
        updatedAt: new Date().toISOString(),
      }),
    );
  }

  remove(id: SshConnectionProfileId): boolean {
    if (this.storage.hasSshProjectBindings(id))
      throw new HearthRuntimeError(
        'SSH_TARGET_REMOVE_BLOCKED',
        'Unbind the Project workspaces before removing this SSH target.',
      );
    return this.storage.deleteSshTarget(id);
  }

  listConfigHosts(query = ''): SshConfigHostListResult {
    return listSshConfigHosts(this.list(), query, this.configPath);
  }

  importConfig(aliases?: readonly string[]): SshTarget[] {
    const selected = new Set(aliases?.map((alias) => alias.toLowerCase()));
    const hosts = discoverSshConfigHosts(this.list(), this.configPath).filter(
      (host) => !selected.size || selected.has(host.alias.toLowerCase()),
    );
    const existing = this.list();
    const results: SshTarget[] = [];
    for (const host of hosts) {
      const current = existing.find(
        (target) =>
          target.source === 'ssh-config' &&
          target.configHost?.toLowerCase() === host.alias.toLowerCase(),
      );
      const value: SshTargetCreate = {
        label: host.alias,
        source: 'ssh-config',
        configHost: host.alias,
        host: host.hostname,
        port: host.port,
        username: host.username,
        ...(host.identityFile ? { identityFile: host.identityFile } : {}),
        ...(host.proxyCommand ? { proxyCommand: host.proxyCommand } : {}),
        ...(host.proxyJump ? { proxyJump: host.proxyJump } : {}),
      };
      results.push(current ? this.update(current.id, value) : this.add(value));
    }
    return results;
  }

  async resolve(id: SshConnectionProfileId): Promise<SshResolvedConfig> {
    return (await this.resolveExecutionTarget(id)).config;
  }

  /** Re-resolves imported aliases before applying an identity to the actual destination. */
  async resolveExecutionTarget(
    id: SshConnectionProfileId,
  ): Promise<{ target: SshExecutionTarget; config: SshResolvedConfig }> {
    const target = this.require(id);
    const config = await resolveSshTarget(target);
    const managedIdentityFile = this.identityResolver?.(target, config);
    return { target: managedIdentityFile ? { ...target, managedIdentityFile } : target, config };
  }

  async executionTarget(id: SshConnectionProfileId): Promise<SshExecutionTarget> {
    return (await this.resolveExecutionTarget(id)).target;
  }

  require(id: SshConnectionProfileId): SshTarget {
    const target = this.storage.getSshTarget(id);
    if (!target)
      throw new HearthRuntimeError('SSH_TARGET_NOT_FOUND', `SSH target ${id} does not exist.`);
    return target;
  }
}
