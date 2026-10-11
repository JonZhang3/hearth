import { createHash, randomUUID } from 'node:crypto';
import { execFile } from 'node:child_process';
import { existsSync, readFileSync, statSync } from 'node:fs';
import { chmod, mkdir, open, rename, rm } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { promisify } from 'node:util';
import type { Duplex } from 'node:stream';
import { z } from 'zod';
import {
  SshPasswordlessAuthorizationSchema,
  SshResolvedConfigSchema,
  SshTargetSchema,
  type SshConnectionProfileId,
  type SshPasswordlessAuthorization,
  type SshPasswordlessStart,
  type SshResolvedConfig,
  type SshTarget,
} from '@hearth/contracts';
import { SshTargetManager } from './ssh-target-manager.ts';
import { SshConnectionManager } from './ssh-connection-manager.ts';
import { buildSystemSshArgs, findSystemSsh, resolveSshTarget } from './ssh-config.ts';
import { OpenSshTransport } from './ssh-transport.ts';
import { HearthRuntimeError, toRuntimeError } from './errors.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import {
  unixAuthorizationScript,
  windowsAuthorizationScript,
  remoteUnixAuthorizationCommand,
  remoteWindowsAuthorizationCommand,
} from './ssh-passwordless-scripts.ts';
import { writeExclusiveIdentityConfig } from './ssh-passwordless-verification.ts';

const execFileAsync = promisify(execFile);
const RecordSchema = z.object({
  authorization: SshPasswordlessAuthorizationSchema,
  target: SshTargetSchema,
  config: SshResolvedConfigSchema,
  publicKey: z.string().max(8192).optional(),
  platform: z.enum(['unix', 'windows']).optional(),
  authorizationPath: z
    .string()
    .max(4096)
    .regex(/^[^\r\n\0]+$/)
    .optional(),
});
type KeyRecord = z.infer<typeof RecordSchema>;
type Operation = {
  id: string;
  hostId: SshConnectionProfileId;
  abort: AbortController;
  done: Promise<void>;
  finish(): void;
};
const StoreSchema = z.object({ version: z.literal(1), records: z.array(RecordSchema).max(10_000) });

function destinationMatches(
  record: KeyRecord,
  config: SshResolvedConfig,
  target: SshTarget,
): boolean {
  return (
    record.config.hostname === config.hostname &&
    record.config.port === config.port &&
    (record.config.user ?? record.target.username) === (config.user ?? target.username) &&
    record.target.source === target.source &&
    record.target.configHost === target.configHost
  );
}

/** Owns local identities and resumable explicit operations; constructor performs no network work. */
export class SshPasswordlessManager {
  private records: KeyRecord[] = [];
  private readonly operations = new Map<string, Operation>();
  private readonly forgetting = new Set<SshConnectionProfileId>();
  private persistence: Promise<void> = Promise.resolve();
  private closed = false;
  private loadError?: HearthRuntimeError;
  private readonly storePath: string;
  private initialization: Promise<void>;

  private readonly root: string;
  private readonly targets: SshTargetManager;
  private readonly connections: SshConnectionManager;
  private readonly events: RuntimeEventBus;
  private readonly trustPath: string;
  constructor(
    root: string,
    targets: SshTargetManager,
    connections: SshConnectionManager,
    events: RuntimeEventBus,
    trustPath: string,
  ) {
    this.root = root;
    this.targets = targets;
    this.connections = connections;
    this.events = events;
    this.trustPath = trustPath;
    this.storePath = join(root, 'authorizations.json');
    try {
      if (statSync(this.storePath).size > 8 * 1024 * 1024)
        throw new Error('SSH authorization store is too large.');
      this.records = StoreSchema.parse(JSON.parse(readFileSync(this.storePath, 'utf8'))).records;
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'ENOENT')
        this.loadError = new HearthRuntimeError(
          'SSH_PASSWORDLESS_STORE_UNAVAILABLE',
          'SSH authorization metadata could not be read. Restore it before configuring or removing managed keys.',
        );
    }
    let interrupted = false;
    for (const record of this.records) {
      if (
        record.authorization.status === 'configuring' ||
        record.authorization.status === 'revoking'
      ) {
        const revoking = record.authorization.status === 'revoking';
        record.authorization.status = revoking ? 'revoke-failed' : 'failed';
        record.authorization.enabled = false;
        record.authorization.operationId = undefined;
        record.authorization.error = {
          code: 'SSH_PASSWORDLESS_INTERRUPTED',
          message: 'The previous operation was interrupted. Retry or revoke the authorization.',
        };
        interrupted = true;
      }
    }
    // Re-persist interrupted state locally; never resume an authentication request at startup.
    this.initialization = interrupted ? this.persist() : Promise.resolve();
    this.initialization.catch(() => undefined);
    targets.setIdentityResolver((target, config) => this.identityFor(target, config));
  }

  list(): SshPasswordlessAuthorization[] {
    if (this.loadError) throw this.loadError;
    return this.records.map(({ authorization }) =>
      SshPasswordlessAuthorizationSchema.parse(authorization),
    );
  }

  assertIdle(id: SshConnectionProfileId): void {
    if (this.loadError) throw this.loadError;
    if (
      this.forgetting.has(id) ||
      [...this.operations.values()].some((operation) => operation.hostId === id)
    )
      throw new HearthRuntimeError(
        'SSH_PASSWORDLESS_BUSY',
        'An SSH key operation is already running for this host.',
      );
  }

  async start(input: SshPasswordlessStart): Promise<{ operationId: string }> {
    const initialization = this.initialization;
    try {
      await initialization;
    } catch {
      // Retry a transient startup write; concurrent requests share the same recovery attempt.
      if (this.initialization === initialization) this.initialization = this.persist();
      await this.initialization;
    }
    if (this.closed)
      throw new HearthRuntimeError('RUNTIME_CLOSED', 'The SSH key manager is closed.');
    this.assertIdle(input.id);
    let finish!: () => void;
    const done = new Promise<void>((resolve) => {
      finish = resolve;
    });
    const operation: Operation = {
      id: randomUUID(),
      hostId: input.id,
      abort: new AbortController(),
      done,
      finish,
    };
    // Reserve before resolving ssh -G so concurrent starts and host edits cannot race.
    this.operations.set(operation.id, operation);
    let record: KeyRecord | undefined;
    try {
      const target = this.targets.require(input.id);
      if (input.action === 'revoke') {
        const found = this.records.find(
          (entry) =>
            entry.authorization.id === input.authorizationId &&
            entry.authorization.connectionProfileId === input.id,
        );
        if (!found)
          throw new HearthRuntimeError(
            'SSH_PASSWORDLESS_NOT_FOUND',
            'The SSH authorization no longer exists.',
          );
        record = found;
      } else {
        const config = await resolveSshTarget(target);
        operation.abort.signal.throwIfAborted();
        const found = [...this.records]
          .reverse()
          .find(
            (entry) =>
              entry.authorization.connectionProfileId === input.id &&
              destinationMatches(entry, config, target) &&
              (!entry.publicKey || existsSync(join(this.keyDirectory(entry), 'identity'))),
          );
        record = found ?? {
          target: SshTargetSchema.parse(target),
          config,
          authorization: {
            id: randomUUID(),
            connectionProfileId: input.id,
            host: config.hostname,
            port: config.port,
            username: config.user ?? target.username,
            enabled: false,
            status: 'configuring',
            remoteMayContainKey: false,
          },
        };
        if (!found) this.records.push(record);
        else {
          record.target = SshTargetSchema.parse(target);
          record.config = config;
        }
        for (const entry of this.records)
          if (entry !== record && entry.authorization.connectionProfileId === input.id) {
            entry.authorization.enabled = false;
            if (entry.authorization.status === 'configured')
              entry.authorization.status = 'disabled';
          }
      }
      // A reused authorization must remain the latest result after completion or failure.
      this.records = [...this.records.filter((entry) => entry !== record), record];
      record.authorization.enabled = false;
      record.authorization.status = input.action === 'revoke' ? 'revoking' : 'configuring';
      record.authorization.operationId = operation.id;
      record.authorization.error = undefined;
      record.authorization.phase = input.action === 'revoke' ? 'revocation' : 'tools';
      await this.save();
      operation.abort.signal.throwIfAborted();
      void this.run(record, input.action, operation).finally(operation.finish);
      return { operationId: operation.id };
    } catch (error) {
      if (record) {
        record.authorization.enabled = false;
        record.authorization.status = input.action === 'revoke' ? 'revoke-failed' : 'failed';
        const failure = toRuntimeError(error);
        record.authorization.error = { code: failure.code, message: failure.message };
        // A failed preparation must remain retryable even when persistence itself failed.
        await this.save().catch(() => undefined);
      }
      this.operations.delete(operation.id);
      operation.finish();
      throw error;
    }
  }

  cancel(operationId: string): void {
    this.operations.get(operationId)?.abort.abort();
  }

  async disable(id: SshConnectionProfileId): Promise<null> {
    this.assertIdle(id);
    for (const record of this.records)
      if (record.authorization.connectionProfileId === id) {
        record.authorization.enabled = false;
        if (record.authorization.status === 'configured') record.authorization.status = 'disabled';
      }
    await this.save();
    return null;
  }

  async forget(id: SshConnectionProfileId): Promise<void> {
    this.assertIdle(id);
    this.forgetting.add(id);
    const removed = this.records.filter((entry) => entry.authorization.connectionProfileId === id);
    try {
      // Keep public recovery metadata until local cleanup has actually succeeded.
      for (const record of removed)
        await rm(this.keyDirectory(record), { recursive: true, force: true });
      // Other hosts may have completed operations while filesystem cleanup was pending.
      this.records = this.records.filter((entry) => entry.authorization.connectionProfileId !== id);
      try {
        await this.save();
      } catch (error) {
        this.records = [...removed, ...this.records];
        // Queue recovery after pending writes so their snapshots cannot discard these records.
        await this.persist().catch(() => undefined);
        throw error;
      }
    } finally {
      this.forgetting.delete(id);
    }
  }

  async close(): Promise<void> {
    this.closed = true;
    for (const operation of this.operations.values()) operation.abort.abort();
    await Promise.all([...this.operations.values()].map((operation) => operation.done));
    await this.persistence.catch(() => undefined);
  }

  private identityFor(target: SshTarget, config: SshResolvedConfig): string | undefined {
    if (this.loadError) return undefined;
    const record = this.records.find(
      (entry) =>
        entry.authorization.connectionProfileId === target.id &&
        entry.authorization.enabled &&
        entry.authorization.status === 'configured' &&
        destinationMatches(entry, config, target),
    );
    if (!record) {
      let changed = false;
      for (const entry of this.records)
        if (entry.authorization.connectionProfileId === target.id && entry.authorization.enabled) {
          entry.authorization.enabled = false;
          entry.authorization.status = 'disabled';
          changed = true;
        }
      if (changed) void this.save().catch(() => undefined);
      return undefined;
    }
    const path = join(this.keyDirectory(record), 'identity');
    if (!existsSync(path))
      throw new HearthRuntimeError(
        'SSH_PASSWORDLESS_KEY_MISSING',
        'The managed SSH key is missing. Reconfigure or disable passwordless login.',
      );
    return path;
  }

  private keyDirectory(record: KeyRecord): string {
    return join(this.root, record.authorization.id);
  }

  private persist(): Promise<void> {
    const snapshot = JSON.stringify(StoreSchema.parse({ version: 1, records: this.records }));
    const next = this.persistence
      .catch(() => undefined)
      .then(async () => {
        await mkdir(this.root, { recursive: true, mode: 0o700 });
        const temporary = `${this.storePath}.${randomUUID()}.tmp`;
        const file = await open(temporary, 'wx', 0o600);
        try {
          await file.writeFile(snapshot);
          await file.sync();
        } finally {
          await file.close();
        }
        try {
          await rename(temporary, this.storePath);
        } finally {
          await rm(temporary, { force: true });
        }
      });
    this.persistence = next;
    return next;
  }

  private async save(operationId?: string): Promise<void> {
    await this.persist();
    this.refreshIdentities();
    this.events.publish({
      type: 'ssh.passwordless',
      ...(operationId ? { operationId } : {}),
      authorizations: this.list(),
    });
  }

  private refreshIdentities(): void {
    const ids = new Set(this.records.map((entry) => entry.authorization.connectionProfileId));
    for (const id of ids) {
      const enabled = this.records.find(
        (entry) =>
          entry.authorization.connectionProfileId === id &&
          entry.authorization.enabled &&
          entry.authorization.status === 'configured',
      );
      this.connections.updateManagedIdentity(
        id,
        enabled ? join(this.keyDirectory(enabled), 'identity') : undefined,
      );
    }
  }

  private async phase(
    record: KeyRecord,
    phase: SshPasswordlessAuthorization['phase'],
  ): Promise<void> {
    record.authorization.phase = phase;
    await this.save();
  }

  private async run(
    record: KeyRecord,
    action: 'configure' | 'revoke',
    operation: Operation,
  ): Promise<void> {
    let scope: ReturnType<SshConnectionManager['authenticationScope']> | undefined;
    const abort = () => {
      scope?.close();
      transport?.close();
      verification?.close();
    };
    let transport: OpenSshTransport | undefined;
    let verification: OpenSshTransport | undefined;
    const signal = operation.abort.signal;
    signal.addEventListener('abort', abort, { once: true });
    const cache = new Map<string, string>();
    const ask: import('./ssh-transport.ts').SshAsk = async (question) => {
      signal.throwIfAborted();
      if (question.kind === 'password' || question.kind === 'passphrase') {
        if (cache.has(question.message)) return cache.get(question.message)!;
        let answer: string;
        try {
          answer = await scope!.ask(question);
        } catch (error) {
          operation.abort.abort();
          throw error;
        }
        cache.set(question.message, answer);
        return answer;
      }
      try {
        return await scope!.ask(question);
      } catch (error) {
        operation.abort.abort();
        throw error;
      }
    };
    try {
      signal.throwIfAborted();
      scope = this.connections.authenticationScope(operation.hostId);
      const ssh = findSystemSsh();
      if (!ssh)
        throw new HearthRuntimeError(
          'SSH_CLIENT_UNAVAILABLE',
          'Install the system OpenSSH client to configure passwordless login.',
        );
      const directory = this.keyDirectory(record);
      const identity = join(directory, 'identity');
      if (action === 'configure') {
        await this.phase(record, 'key');
        await this.prepareKey(record, identity, signal);
      }
      if (!record.publicKey) {
        // A key-generation failure before upload leaves no remote authorization to remove.
        if (record.authorization.remoteMayContainKey)
          throw new Error('The authorization public key is unavailable.');
      } else if (action === 'configure' || record.authorization.remoteMayContainKey) {
        if (record.authorization.remoteMayContainKey && !record.authorizationPath)
          throw new HearthRuntimeError(
            'SSH_PASSWORDLESS_PATH_UNKNOWN',
            'The original remote authorization path is unknown. Remove the dedicated public key manually before removing this host profile.',
          );
        await this.phase(record, 'authentication');
        // Pin the original destination even if an imported alias later changes its address.
        const args = [
          '-o',
          'AddKeysToAgent=no',
          '-o',
          'StdinNull=no',
          '-o',
          'ForkAfterAuthentication=no',
          '-o',
          'RemoteCommand=none',
          '-o',
          'SessionType=default',
          '-o',
          'ForwardAgent=no',
          '-o',
          'ClearAllForwardings=yes',
          '-o',
          `Hostname=${record.config.hostname}`,
          '-p',
          String(record.config.port),
          '-l',
          record.config.user ?? record.target.username,
          ...buildSystemSshArgs(record.target).slice(1),
        ];
        if (existsSync(identity)) args.unshift('-i', identity);
        transport = new OpenSshTransport(record.target, record.config, this.trustPath, ask, args);
        const sentinel = `hearth-${randomUUID()}`;
        const authenticated = await this.execute(transport, `echo ${sentinel}`, '', signal);
        if (!authenticated.split(/\r?\n/).includes(sentinel))
          throw new Error('SSH authentication probe failed.');
        if (!record.platform) {
          try {
            const platform = await this.execute(transport, 'uname -s', '', signal);
            if (!/^(Linux|Darwin|FreeBSD|OpenBSD|NetBSD)\r?$/m.test(platform))
              throw new Error('Unsupported Unix host.');
            record.platform = 'unix';
          } catch {
            signal.throwIfAborted();
            const platform = await this.execute(
              transport,
              'powershell.exe -NoLogo -NoProfile -NonInteractive -Command "[Console]::WriteLine(\'HEARTH_WINDOWS\')"',
              '',
              signal,
            );
            if (!platform.split(/\r?\n/).includes('HEARTH_WINDOWS'))
              throw new Error('Unsupported SSH host operating system.');
            record.platform = 'windows';
          }
        }
        await this.phase(record, action === 'configure' ? 'deployment' : 'revocation');
        if (action === 'configure') {
          if (!record.authorizationPath) {
            const locate =
              record.platform === 'windows'
                ? remoteWindowsAuthorizationCommand(windowsAuthorizationScript('locate'))
                : remoteUnixAuthorizationCommand(unixAuthorizationScript('locate'));
            const result = await this.execute(transport, locate, `${record.publicKey}\n\n`, signal);
            const path = /^HEARTH_KEY_PATH:(.+)$/m.exec(result.replaceAll('\r', ''))?.[1];
            if (!path || !RecordSchema.shape.authorizationPath.safeParse(path).success)
              throw new Error('The authorization file path was not confirmed.');
            record.authorizationPath = path;
          }
          record.authorization.remoteMayContainKey = true;
          await this.save(); // Persist the exact path before any remote authorization write.
        }
        const script =
          record.platform === 'windows'
            ? windowsAuthorizationScript(action === 'configure' ? 'install' : 'revoke')
            : unixAuthorizationScript(action === 'configure' ? 'install' : 'revoke');
        const command =
          record.platform === 'windows'
            ? remoteWindowsAuthorizationCommand(script)
            : remoteUnixAuthorizationCommand(script);
        const result = await this.execute(
          transport,
          command,
          `${record.publicKey}\n${record.authorizationPath ?? ''}\n`,
          signal,
        );
        const expected =
          action === 'configure'
            ? /^(HEARTH_KEY_INSERTED|HEARTH_KEY_PRESENT)$/m
            : /^HEARTH_KEY_REMOVED$/m;
        if (!expected.test(result.replaceAll('\r', '')))
          throw new Error('The SSH authorization update was not confirmed.');
        if (action === 'configure') {
          const path = /^HEARTH_KEY_PATH:(.+)$/m.exec(result.replaceAll('\r', ''))?.[1];
          if (!path || path.length > 4096)
            throw new Error('The authorization file path was not confirmed.');
          if (record.authorizationPath && path !== record.authorizationPath)
            throw new Error('The authorization file path changed during installation.');
          record.authorizationPath = path;
          await this.save();
        }
      }
      signal.throwIfAborted();
      if (action === 'configure') {
        const currentTarget = this.targets.require(operation.hostId);
        const currentConfig = await resolveSshTarget(currentTarget);
        signal.throwIfAborted();
        if (!destinationMatches(record, currentConfig, currentTarget))
          throw new HearthRuntimeError(
            'SSH_PASSWORDLESS_TARGET_CHANGED',
            'The SSH destination changed during configuration. The original authorization remains available to revoke.',
          );
        await this.phase(record, 'verification');
        const verificationPath = join(directory, 'verification.config');
        await writeExclusiveIdentityConfig(record.target, identity, verificationPath, signal);
        verification = new OpenSshTransport(record.target, record.config, this.trustPath, ask, [
          '-F',
          verificationPath,
          '-o',
          `Hostname=${record.config.hostname}`,
          '-p',
          String(record.config.port),
          '-l',
          record.config.user ?? record.target.username,
          '--',
          record.target.configHost ?? record.target.host,
        ]);
        const sentinel = `hearth-key-${randomUUID()}`;
        const result = await this.execute(verification, `echo ${sentinel}`, '', signal);
        if (!result.split(/\r?\n/).includes(sentinel))
          throw new Error('The dedicated SSH key could not authenticate.');
        signal.throwIfAborted();
        this.targets.require(operation.hostId);
        record.authorization.status = 'configured';
        record.authorization.enabled = true;
      } else {
        record.authorization.remoteMayContainKey = false;
        await this.save(); // Commit remote removal before deleting the local key.
        await rm(directory, { recursive: true, force: true });
        this.records = this.records.filter((entry) => entry !== record);
        this.connections.updateManagedIdentity(operation.hostId, undefined);
      }
      record.authorization.phase = undefined;
      await this.persist();
    } catch (error) {
      record.authorization.enabled = false;
      record.authorization.status = action === 'configure' ? 'failed' : 'revoke-failed';
      const failure = signal.aborted
        ? {
            code: 'SSH_PASSWORDLESS_CANCELED',
            message:
              'SSH key operation canceled. Remote authorization may still exist; retry or revoke it.',
          }
        : toRuntimeError(error);
      record.authorization.error = { code: failure.code, message: failure.message };
      try {
        await this.persist();
      } catch {
        /* The prior durable snapshot remains resumable. */
      }
    } finally {
      signal.removeEventListener('abort', abort);
      transport?.close();
      verification?.close();
      scope?.close();
      cache.clear();
      await rm(join(this.keyDirectory(record), 'verification.config'), { force: true }).catch(
        () => undefined,
      );
      this.operations.delete(operation.id);
      this.refreshIdentities();
      this.events.publish({
        type: 'ssh.passwordless',
        operationId: operation.id,
        authorizations: this.list(),
      });
    }
  }

  private async prepareKey(
    record: KeyRecord,
    identity: string,
    signal: AbortSignal,
  ): Promise<void> {
    const directory = dirname(identity);
    await mkdir(directory, { recursive: true, mode: 0o700 });
    await this.protectDirectory(directory, signal);
    const executable = findSystemSsh();
    if (!executable)
      throw new HearthRuntimeError('SSH_CLIENT_UNAVAILABLE', 'System OpenSSH is unavailable.');
    const keygen = join(
      dirname(executable),
      process.platform === 'win32' ? 'ssh-keygen.exe' : 'ssh-keygen',
    );
    try {
      if (existsSync(identity) && process.platform !== 'win32') await chmod(identity, 0o600);
      if (!existsSync(identity))
        await execFileAsync(
          keygen,
          [
            '-q',
            '-t',
            'ed25519',
            '-N',
            '',
            '-C',
            `hearth-ssh:${record.authorization.id}`,
            '-f',
            identity,
          ],
          { signal, timeout: 30_000, windowsHide: true },
        );
      // Derive from the private key on every retry, so a partial .pub write cannot change ownership.
      const { stdout } = await execFileAsync(keygen, ['-y', '-P', '', '-f', identity], {
        signal,
        timeout: 15_000,
        windowsHide: true,
        maxBuffer: 8192,
      });
      const parts = stdout.trim().split(/\s+/);
      if (parts[0] !== 'ssh-ed25519' || !/^[A-Za-z0-9+/=]+$/.test(parts[1] ?? ''))
        throw new Error('Invalid managed public key.');
      const publicKey = `${parts[0]} ${parts[1]} hearth-ssh:${record.authorization.id}`;
      if (record.publicKey && record.publicKey !== publicKey)
        throw new Error('The managed SSH private key changed.');
      record.publicKey = publicKey;
      record.authorization.fingerprint = `SHA256:${createHash('sha256').update(Buffer.from(parts[1]!, 'base64')).digest('base64').replace(/=+$/, '')}`;
      if (process.platform !== 'win32') await chmod(identity, 0o600);
      else await this.protectDirectory(directory, signal);
      await this.save();
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code === 'ENOENT')
        throw new HearthRuntimeError(
          'SSH_KEYGEN_UNAVAILABLE',
          'Install system ssh-keygen to configure passwordless login.',
        );
      throw error;
    }
  }

  private async protectDirectory(directory: string, signal: AbortSignal): Promise<void> {
    if (process.platform !== 'win32') {
      await chmod(this.root, 0o700);
      await chmod(directory, 0o700);
      return;
    }
    const script = `$ErrorActionPreference='Stop'; $path=$env:HEARTH_SSH_KEY_DIRECTORY; $sid=[Security.Principal.WindowsIdentity]::GetCurrent().User; $acl=[Security.AccessControl.DirectorySecurity]::new(); $acl.SetAccessRuleProtection($true,$false); $acl.SetOwner($sid); foreach($s in @($sid,[Security.Principal.SecurityIdentifier]::new('S-1-5-18'))) { $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new($s,'FullControl','ContainerInherit,ObjectInherit','None','Allow')) }; Set-Acl -LiteralPath $path -AclObject $acl; Get-ChildItem -LiteralPath $path -File | ForEach-Object { $a=[Security.AccessControl.FileSecurity]::new(); $a.SetAccessRuleProtection($false,$false); Set-Acl -LiteralPath $_.FullName -AclObject $a }`;
    await execFileAsync(
      'powershell.exe',
      ['-NoLogo', '-NoProfile', '-NonInteractive', '-Command', script],
      {
        signal,
        timeout: 15_000,
        windowsHide: true,
        env: { ...process.env, HEARTH_SSH_KEY_DIRECTORY: directory },
      },
    );
  }

  private async execute(
    transport: OpenSshTransport,
    command: string,
    input: string,
    signal: AbortSignal,
  ): Promise<string> {
    signal.throwIfAborted();
    const channel: Duplex = await transport.exec(command);
    return new Promise((resolve, reject) => {
      let output = '';
      const abort = () =>
        channel.destroy(
          new HearthRuntimeError('SSH_PASSWORDLESS_CANCELED', 'SSH key operation canceled.'),
        );
      const timer = setTimeout(
        () =>
          channel.destroy(
            new HearthRuntimeError('SSH_PASSWORDLESS_TIMEOUT', 'SSH key operation timed out.'),
          ),
        240_000,
      );
      const cleanup = () => {
        clearTimeout(timer);
        signal.removeEventListener('abort', abort);
      };
      signal.addEventListener('abort', abort, { once: true });
      channel.on('data', (bytes: Buffer) => {
        output += bytes.toString('utf8');
        if (output.length > 64 * 1024)
          channel.destroy(new Error('SSH key operation exceeded its output limit.'));
      });
      channel.once('error', (error) => {
        cleanup();
        reject(error);
      });
      channel.once('end', () => {
        cleanup();
        resolve(output);
      });
      channel.once('close', () => {
        cleanup();
        reject(
          new HearthRuntimeError(
            'SSH_CONNECTION_LOST',
            'SSH closed before the key operation completed.',
          ),
        );
      });
      if (signal.aborted) abort();
      else channel.end(input);
    });
  }
}
