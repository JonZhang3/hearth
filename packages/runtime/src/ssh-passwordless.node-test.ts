import assert from 'node:assert/strict';
import test from 'node:test';
import fsPromises from 'node:fs/promises';
import { syncBuiltinESMExports } from 'node:module';
import { mkdtemp, mkdir, readFile, writeFile, rm, stat, chmod } from 'node:fs/promises';
import { execFile, spawn } from 'node:child_process';
import { promisify } from 'node:util';
import { createConnection, type Socket } from 'node:net';
import { quotePosix } from './remote-node-resolution.ts';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import ssh2 from 'ssh2';
import { RuntimeInstanceIdSchema } from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';
import { SshTargetManager } from './ssh-target-manager.ts';
import { SshConnectionManager } from './ssh-connection-manager.ts';
import { SshPasswordlessManager } from './ssh-passwordless-manager.ts';
import {
  remoteUnixAuthorizationCommand,
  unixAuthorizationScript,
} from './ssh-passwordless-scripts.ts';
import { buildSystemSshArgs, findSystemSsh } from './ssh-config.ts';
import { RuntimeEventBus } from './event-bus.ts';
import type { SshPasswordlessStart, SshPasswordlessAuthorization } from '@hearth/contracts';

for (const failRemovalWrite of [false, true]) {
  test(
    `host removal preserves another host's completed revocation (${failRemovalWrite ? 'rollback' : 'success'})`,
    { timeout: 10_000 },
    async () => {
      const directory = await mkdtemp(join(tmpdir(), 'hearth-key-removal-'));
      const root = join(directory, 'identities');
      const storage = new RuntimeStorage(join(directory, 'db.sqlite'));
      const targets = new SshTargetManager(storage);
      const events = new RuntimeEventBus(
        RuntimeInstanceIdSchema.parse('00000000-0000-4000-8000-000000000001'),
      );
      const connections = new SshConnectionManager(targets, events, join(directory, 'known_hosts'));
      const originalRm = fsPromises.rm;
      const originalRename = fsPromises.rename;
      let manager: SshPasswordlessManager | undefined;
      let release!: () => void;
      const cleanupGate = new Promise<void>((resolve) => {
        release = resolve;
      });
      let rejectNextWrite = false;
      try {
        const hosts = ['a.test', 'b.test'].map((host) =>
          targets.add({ source: 'manual', label: host, host, port: 22, username: 'test' }),
        );
        const ids = [
          '00000000-0000-4000-8000-000000000002',
          '00000000-0000-4000-8000-000000000003',
        ];
        const records = await Promise.all(
          hosts.map(async (target, index) => ({
            target,
            config: await targets.resolve(target.id),
            authorization: {
              id: ids[index],
              connectionProfileId: target.id,
              host: target.host,
              port: 22,
              username: 'test',
              enabled: false,
              status: 'failed',
              remoteMayContainKey: false,
            },
          })),
        );
        await mkdir(root);
        const store = join(root, 'authorizations.json');
        await writeFile(store, JSON.stringify({ version: 1, records }));
        manager = new SshPasswordlessManager(
          root,
          targets,
          connections,
          events,
          join(directory, 'known_hosts'),
        );
        fsPromises.rm = async (path, options) => {
          if (path === join(root, ids[0]!)) await cleanupGate;
          return originalRm(path, options);
        };
        fsPromises.rename = async (from, to) => {
          if (to === store && rejectNextWrite) {
            rejectNextWrite = false;
            throw Object.assign(new Error('Injected metadata write failure'), { code: 'EACCES' });
          }
          return originalRename(from, to);
        };
        syncBuiltinESMExports();
        const completion = new Promise<SshPasswordlessAuthorization[]>((resolve) => {
          events.on(({ event }) => {
            if (event.type === 'ssh.passwordless' && event.operationId)
              resolve(event.authorizations);
          });
        });
        const removal = manager.forget(hosts[0]!.id);
        const removalResult = failRemovalWrite
          ? assert.rejects(removal, { code: 'EACCES' })
          : removal;
        assert.throws(
          () => manager!.assertIdle(hosts[0]!.id),
          /SSH key operation is already running/,
        );
        await manager.start({ id: hosts[1]!.id, action: 'revoke', authorizationId: ids[1] });
        assert.deepEqual(
          (await completion).map((entry) => entry.host),
          ['a.test'],
        );
        rejectNextWrite = failRemovalWrite;
        release();
        await removalResult;
        const expected = failRemovalWrite ? ['a.test'] : [];
        assert.deepEqual(
          manager.list().map((entry) => entry.host),
          expected,
        );
        const durable = JSON.parse(await readFile(store, 'utf8'));
        assert.deepEqual(
          durable.records.map(
            (entry: { authorization: { host: string } }) => entry.authorization.host,
          ),
          expected,
        );
        manager.assertIdle(hosts[0]!.id);
      } finally {
        release();
        fsPromises.rm = originalRm;
        fsPromises.rename = originalRename;
        syncBuiltinESMExports();
        await manager?.close();
        connections.close();
        events.close();
        storage.close();
        await rm(directory, { recursive: true, force: true });
      }
    },
  );
}

test(
  'startup recovery retries after write permissions are restored',
  {
    skip: process.platform === 'win32' || process.getuid?.() === 0,
    timeout: 10_000,
  },
  async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-key-recovery-'));
    const root = join(directory, 'identities');
    const storage = new RuntimeStorage(join(directory, 'db.sqlite'));
    const targets = new SshTargetManager(storage);
    const target = targets.add({
      source: 'manual',
      label: 'recovery',
      host: '127.0.0.1',
      port: 22,
      username: 'test',
    });
    const id = '00000000-0000-4000-8000-000000000002';
    const events = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('00000000-0000-4000-8000-000000000001'),
    );
    const connections = new SshConnectionManager(targets, events, join(directory, 'known_hosts'));
    let manager: SshPasswordlessManager | undefined;
    try {
      await mkdir(root);
      await writeFile(
        join(root, 'authorizations.json'),
        JSON.stringify({
          version: 1,
          records: [
            {
              target,
              config: await targets.resolve(target.id),
              authorization: {
                id,
                connectionProfileId: target.id,
                host: target.host,
                port: target.port,
                username: target.username,
                enabled: false,
                status: 'configuring',
                remoteMayContainKey: false,
              },
            },
          ],
        }),
      );
      await chmod(root, 0o500);
      manager = new SshPasswordlessManager(
        root,
        targets,
        connections,
        events,
        join(directory, 'known_hosts'),
      );
      await assert.rejects(
        manager.start({ id: target.id, action: 'revoke', authorizationId: id }),
        { code: 'EACCES' },
      );
      await chmod(root, 0o700);
      let prompts = 0;
      const completion = new Promise<SshPasswordlessAuthorization[]>((resolve) => {
        events.on(({ event }) => {
          if (event.type === 'ssh.prompt') prompts++;
          if (event.type === 'ssh.passwordless' && event.operationId) resolve(event.authorizations);
        });
      });
      await manager.start({ id: target.id, action: 'revoke', authorizationId: id });
      assert.deepEqual(await completion, []);
      assert.equal(prompts, 0);
      assert.deepEqual(
        JSON.parse(await readFile(join(root, 'authorizations.json'), 'utf8')).records,
        [],
      );
    } finally {
      await chmod(root, 0o700).catch(() => undefined);
      await manager?.close();
      connections.close();
      events.close();
      storage.close();
      await rm(directory, { recursive: true, force: true });
    }
  },
);

test(
  'ambiguous legacy authorization keeps its local key without guessing the remote path',
  { timeout: 10_000 },
  async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-key-unknown-path-'));
    const root = join(directory, 'identities');
    const storage = new RuntimeStorage(join(directory, 'db.sqlite'));
    const targets = new SshTargetManager(storage);
    const target = targets.add({
      source: 'manual',
      label: 'legacy',
      host: '127.0.0.1',
      port: 22,
      username: 'test',
    });
    const id = '00000000-0000-4000-8000-000000000002';
    const events = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('00000000-0000-4000-8000-000000000001'),
    );
    const connections = new SshConnectionManager(targets, events, join(directory, 'known_hosts'));
    let manager: SshPasswordlessManager | undefined;
    try {
      await mkdir(join(root, id), { recursive: true });
      const identity = join(root, id, 'identity');
      await writeFile(identity, 'preserve this identity');
      await writeFile(
        join(root, 'authorizations.json'),
        JSON.stringify({
          version: 1,
          records: [
            {
              target,
              config: await targets.resolve(target.id),
              publicKey: `ssh-ed25519 AAAA hearth-ssh:${id}`,
              authorization: {
                id,
                connectionProfileId: target.id,
                host: target.host,
                port: target.port,
                username: target.username,
                enabled: false,
                status: 'failed',
                remoteMayContainKey: true,
              },
            },
            {
              target: { ...target, host: 'other.test' },
              config: { ...(await targets.resolve(target.id)), hostname: 'other.test' },
              authorization: {
                id: '00000000-0000-4000-8000-000000000003',
                connectionProfileId: target.id,
                host: 'other.test',
                port: target.port,
                username: target.username,
                enabled: false,
                status: 'disabled',
                remoteMayContainKey: false,
              },
            },
          ],
        }),
      );
      manager = new SshPasswordlessManager(
        root,
        targets,
        connections,
        events,
        join(directory, 'known_hosts'),
      );
      let prompts = 0;
      const completion = new Promise<SshPasswordlessAuthorization[]>((resolve) => {
        events.on(({ event }) => {
          if (event.type === 'ssh.prompt') prompts++;
          if (event.type === 'ssh.passwordless' && event.operationId) resolve(event.authorizations);
        });
      });
      await manager.start({ id: target.id, action: 'revoke', authorizationId: id });
      const result = await completion;
      assert.equal(result.at(-1)?.id, id, 'a retried older record must become the latest result');
      assert.equal(result.at(-1)?.status, 'revoke-failed');
      assert.equal(result.at(-1)?.error?.code, 'SSH_PASSWORDLESS_PATH_UNKNOWN');
      assert.equal(result.at(-1)?.remoteMayContainKey, true);
      const persisted = JSON.parse(await readFile(join(root, 'authorizations.json'), 'utf8'));
      assert.equal(persisted.records.at(-1).authorization.id, id);
      assert.equal(await readFile(identity, 'utf8'), 'preserve this identity');
      assert.equal(prompts, 0);
    } finally {
      await manager?.close();
      connections.close();
      events.close();
      storage.close();
      await rm(directory, { recursive: true, force: true });
    }
  },
);

test(
  'managed connections exclude unrelated agent keys before the authentication limit',
  { timeout: 30_000 },
  async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-key-agent-'));
    const executable = findSystemSsh();
    assert.ok(executable);
    const exec = promisify(execFile);
    const socket = join(directory, 'agent.sock');
    const agent = spawn('/usr/bin/ssh-agent', ['-D', '-a', socket], {
      stdio: ['ignore', 'ignore', 'pipe'],
    });
    const clients = new Set<import('ssh2').Connection>();
    let server: import('ssh2').Server | undefined;
    try {
      const deadline = Date.now() + 3000;
      while (!(await stat(socket).catch(() => undefined))) {
        assert.ok(Date.now() < deadline, 'The isolated SSH agent did not bind its socket.');
        await new Promise((resolve) => setTimeout(resolve, 20));
      }
      const env = { ...process.env, SSH_AUTH_SOCK: socket };
      for (let index = 0; index < 6; index++) {
        const file = join(directory, `agent-${index}`);
        await exec('/usr/bin/ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-f', file]);
        await exec('/usr/bin/ssh-add', [file], { env });
      }
      const identity = join(directory, 'dedicated');
      await exec('/usr/bin/ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-f', identity]);
      const parsed = ssh2.utils.parseKey(await readFile(`${identity}.pub`, 'utf8'));
      assert.ok(!(parsed instanceof Error) && !Array.isArray(parsed));
      const allowed = parsed.getPublicSSH();
      server = new ssh2.Server(
        { hostKeys: [ssh2.utils.generateKeyPairSync('ed25519').private] },
        (client) => {
          clients.add(client);
          client.on('error', () => undefined);
          client.once('close', () => clients.delete(client));
          let rejected = 0;
          client.on('authentication', (context) => {
            if (context.method === 'publickey' && context.key.data.equals(allowed))
              return context.accept();
            if (context.method === 'publickey' && ++rejected >= 6) return client.end();
            context.reject(['publickey']);
          });
          client.on('ready', () =>
            client.on('session', (accept) =>
              accept().on('exec', (accept) => {
                const channel = accept();
                channel.write('HEARTH_KEY_OK\n');
                channel.exit(0);
                channel.end();
              }),
            ),
          );
        },
      );
      await new Promise<void>((resolve) => server!.listen(0, '127.0.0.1', resolve));
      const address = server.address();
      assert.ok(address && typeof address !== 'string');
      const target = {
        source: 'manual' as const,
        host: '127.0.0.1',
        port: address.port,
        username: 'test',
        identitiesOnly: false,
      };
      const connect = (managed: boolean) =>
        exec(
          executable,
          [
            '-T',
            '-o',
            'UserKnownHostsFile=/dev/null',
            '-o',
            'GlobalKnownHostsFile=/dev/null',
            '-o',
            'StrictHostKeyChecking=no',
            '-o',
            'BatchMode=yes',
            ...buildSystemSshArgs({
              ...target,
              ...(managed ? { managedIdentityFile: identity } : { identityFile: identity }),
            } as Parameters<typeof buildSystemSshArgs>[0]).slice(1),
            'echo HEARTH_KEY_OK',
          ],
          { env, timeout: 5000 },
        );
      await assert.rejects(connect(false), { code: 255 });
      assert.equal((await connect(true)).stdout.trim(), 'HEARTH_KEY_OK');
    } finally {
      for (const client of clients) client.end();
      if (server) await new Promise<void>((resolve) => server!.close(() => resolve()));
      agent.kill();
      await new Promise<void>((resolve) => {
        if (agent.exitCode !== null || agent.signalCode !== null) resolve();
        else agent.once('exit', () => resolve());
      });
      await rm(directory, { recursive: true, force: true });
    }
  },
);

/** Exercises the actual system ssh/ssh-keygen and askpass with an isolated test server. */
test(
  'dedicated key survives restart, verifies without passwords, and revokes only its own authorization',
  { timeout: 120_000 },
  async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-key-e2e-'));
    const home = join(directory, 'remote');
    let sessionHome = home;
    await mkdir(join(home, '.ssh'), { recursive: true });
    const otherKey = ssh2.utils.generateKeyPairSync('ed25519').public + ' unrelated';
    const authorizedPath = join(home, '.ssh', 'authorized_keys');
    await writeFile(authorizedPath, '# existing key\n' + otherKey); // Intentionally no final newline.
    let passwords = 0;
    let passwordPrompts = 0;
    let cancelOnPrompt = false;
    let publicKeys = 0;
    let forwards = 0;
    const forwardedSockets = new Set<Socket>();
    let rejectKeys = false;
    let loseDeploymentReceipt = true;
    const clients = new Set<import('ssh2').Connection>();
    const children = new Set<ReturnType<typeof spawn>>();
    const server = new ssh2.Server(
      { hostKeys: [ssh2.utils.generateKeyPairSync('ed25519').private] },
      (client) => {
        clients.add(client);
        client.on('error', () => undefined);
        client.once('close', () => clients.delete(client));
        client.on('authentication', (context) => {
          if (context.method === 'password') {
            passwords++;
            return context.password === 'test-password'
              ? context.accept()
              : context.reject(['publickey', 'password']);
          }
          if (context.method !== 'publickey' || rejectKeys)
            return context.reject(['publickey', 'password']);
          const keyContext = context;
          void readFile(authorizedPath, 'utf8')
            .then((contents) => {
              const line = contents.split(/\r?\n/).find((line) => {
                const fields = line.trim().split(/\s+/);
                return (
                  fields[0] === keyContext.key.algo &&
                  Buffer.from(fields[1] ?? '', 'base64').equals(keyContext.key.data)
                );
              });
              if (!line) return keyContext.reject(['publickey', 'password']);
              if (!keyContext.signature) return keyContext.accept();
              const parsed = ssh2.utils.parseKey(line);
              if (
                parsed instanceof Error ||
                Array.isArray(parsed) ||
                !keyContext.blob ||
                !parsed.verify(keyContext.blob, keyContext.signature, keyContext.hashAlgo)
              )
                return keyContext.reject(['publickey', 'password']);
              publicKeys++;
              keyContext.accept();
            })
            .catch(() => keyContext.reject(['publickey', 'password']));
        });
        client.on('tcpip', (accept, reject, info) => {
          const address = server.address();
          if (
            !address ||
            typeof address === 'string' ||
            info.destIP !== '127.0.0.1' ||
            info.destPort !== address.port
          )
            return reject();
          forwards++;
          const socket = createConnection({ host: info.destIP, port: info.destPort });
          forwardedSockets.add(socket);
          socket.once('close', () => forwardedSockets.delete(socket));
          socket.on('error', () => undefined);
          socket.once('connect', () => {
            const stream = accept();
            stream.on('error', () => socket.destroy());
            stream.once('close', () => socket.destroy());
            stream.pipe(socket).pipe(stream);
          });
        });
        client.on('ready', () =>
          client.on('session', (accept) =>
            accept().on('exec', (accept, _reject, info) => {
              const stream = accept();
              stream.on('error', () => undefined);
              const loseReceipt =
                loseDeploymentReceipt &&
                info.command === remoteUnixAuthorizationCommand(unixAuthorizationScript('install'));
              if (loseReceipt) loseDeploymentReceipt = false;
              const child = spawn('/bin/sh', ['-c', info.command], {
                cwd: home,
                env: { ...process.env, HOME: sessionHome },
              });
              children.add(child);
              stream.pipe(child.stdin);
              if (loseReceipt) child.stdout.resume();
              else child.stdout.pipe(stream, { end: false });
              child.stderr.pipe(stream.stderr, { end: false });
              child.on('error', () => {
                stream.exit(1);
                stream.end();
              });
              child.on('close', (code) => {
                children.delete(child);
                stream.exit(loseReceipt ? 1 : (code ?? 1));
                stream.end();
              });
              stream.on('close', () => child.kill());
            }),
          ),
        );
      },
    );
    await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
    const address = server.address();
    assert.ok(address && typeof address !== 'string');
    const storage = new RuntimeStorage(join(directory, 'db.sqlite'));
    const targets = new SshTargetManager(storage);
    const target = targets.add({
      source: 'manual',
      label: 'test',
      host: '127.0.0.1',
      port: address.port,
      username: 'test-user',
    });
    const events = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('00000000-0000-4000-8000-000000000001'),
    );
    const connections = new SshConnectionManager(
      targets,
      events,
      join(directory, 'ssh', 'known_hosts'),
    );
    let manager = new SshPasswordlessManager(
      join(directory, 'identities'),
      targets,
      connections,
      events,
      join(directory, 'ssh', 'known_hosts'),
    );
    const stop = events.on(({ event }) => {
      if (event.type === 'ssh.prompt' && cancelOnPrompt) {
        const operationId = manager
          .list()
          .find((entry) => entry.status === 'configuring')?.operationId;
        if (operationId) manager.cancel(operationId);
        return;
      }
      if (event.type === 'ssh.prompt' && event.prompt.kind === 'password') passwordPrompts++;
      if (event.type === 'ssh.prompt')
        connections.answer({
          id: event.prompt.id,
          generation: event.prompt.generation,
          accepted: true,
          value: event.prompt.kind === 'host-key' ? 'yes' : 'test-password',
        });
    });
    const run = async (input: SshPasswordlessStart): Promise<SshPasswordlessAuthorization[]> => {
      const completions = new Map<string, SshPasswordlessAuthorization[]>();
      let operationId: string | undefined;
      let resolve!: (value: SshPasswordlessAuthorization[]) => void;
      const completed = new Promise<SshPasswordlessAuthorization[]>((done) => {
        resolve = done;
      });
      const unsubscribe = events.on(({ event }) => {
        if (event.type !== 'ssh.passwordless' || !event.operationId) return;
        if (event.operationId === operationId) resolve(event.authorizations);
        else completions.set(event.operationId, event.authorizations);
      });
      try {
        operationId = (await manager.start(input)).operationId;
        const early = completions.get(operationId);
        return early ?? (await completed);
      } finally {
        unsubscribe();
      }
    };
    try {
      let result = await run({ id: target.id, action: 'configure' });
      assert.equal(result[0]?.status, 'failed');
      assert.equal(result[0]?.remoteMayContainKey, true);
      const persisted = JSON.parse(
        await readFile(join(directory, 'identities', 'authorizations.json'), 'utf8'),
      );
      assert.equal(
        persisted.records[0].authorizationPath,
        authorizedPath,
        'the original path must survive losing the deployment receipt',
      );
      assert.ok((await readFile(authorizedPath, 'utf8')).includes('hearth-ssh:'));
      sessionHome = join(directory, 'changed-home');
      await mkdir(sessionHome);
      result = await run({ id: target.id, action: 'configure' });
      assert.equal(result[0]?.status, 'configured', JSON.stringify(result));
      assert.equal(result[0]?.enabled, true);
      assert.ok(publicKeys > 0);
      assert.equal(
        passwordPrompts,
        1,
        'bootstrap password must be cached throughout the explicit operation',
      );
      const keyId = result[0]!.id;
      const identity = join(directory, 'identities', keyId, 'identity');
      assert.equal((await stat(identity)).mode & 0o777, 0o600);
      const remote = await readFile(authorizedPath, 'utf8');
      assert.ok(remote.includes(otherKey));
      assert.equal(remote.split('hearth-ssh:').length - 1, 1);
      const effective = await targets.executionTarget(target.id);
      assert.equal(effective.managedIdentityFile, identity);
      await manager.close();
      manager = new SshPasswordlessManager(
        join(directory, 'identities'),
        targets,
        connections,
        events,
        join(directory, 'ssh', 'known_hosts'),
      );
      assert.equal(manager.list()[0]?.status, 'configured');
      assert.equal((await targets.executionTarget(target.id)).managedIdentityFile, identity);
      const passwordCount = passwords;
      const state = await connections.connect(target.id);
      assert.equal(state.transport, 'openssh');
      assert.equal(
        passwords,
        passwordCount,
        'normal connection after restart must use the persisted key',
      );
      const activeTransport = connections.requireTransport(target.id);
      await manager.disable(target.id);
      assert.equal((await targets.executionTarget(target.id)).managedIdentityFile, undefined);
      assert.ok((await readFile(authorizedPath, 'utf8')).includes('hearth-ssh:'));
      result = await run({ id: target.id, action: 'configure' });
      assert.equal(result[0]?.id, keyId, 'retry/re-enable must reuse the key');
      assert.equal(result[0]?.status, 'configured', JSON.stringify(result));
      assert.equal(passwords, passwordCount, 'retry must reuse the already-authorized key');
      assert.equal((await readFile(authorizedPath, 'utf8')).split('hearth-ssh:').length - 1, 1);
      await assert.rejects(stat(join(sessionHome, '.ssh')), { code: 'ENOENT' });
      assert.equal(connections.requireTransport(target.id), activeTransport);
      assert.equal((await connections.connect(target.id)).generation, state.generation);
      connections.disconnect(target.id);
      // Use an actual authenticated proxy channel; final verification must still offer only its own key.
      const trust = join(directory, 'ssh', 'known_hosts');
      targets.update(target.id, {
        proxyCommand: [
          '/usr/bin/ssh',
          '-o',
          `UserKnownHostsFile=${trust}`,
          '-o',
          'StrictHostKeyChecking=yes',
          '-o',
          'ControlPath=none',
          '-W',
          '%h:%p',
          '-p',
          String(address.port),
          '-l',
          'test-user',
          '--',
          '127.0.0.1',
        ]
          .map(quotePosix)
          .join(' '),
      });
      result = await run({ id: target.id, action: 'configure' });
      assert.equal(result[0]?.status, 'configured', JSON.stringify(result));
      assert.ok(
        forwards >= 3,
        'deployment and exclusive verification must use the actual proxy route',
      );
      targets.update(target.id, { proxyCommand: undefined });
      // A successful bootstrap must not mask rejection of the dedicated key.
      rejectKeys = true;
      result = await run({ id: target.id, action: 'configure' });
      assert.equal(result[0]?.status, 'failed');
      assert.equal(result[0]?.enabled, false);
      assert.equal(result[0]?.phase, 'verification');
      assert.equal(result[0]?.remoteMayContainKey, true);
      cancelOnPrompt = true;
      result = await run({ id: target.id, action: 'configure' });
      cancelOnPrompt = false;
      assert.equal(result[0]?.status, 'failed');
      assert.equal(result[0]?.error?.code, 'SSH_PASSWORDLESS_CANCELED');
      assert.equal(connections.listPrompts().length, 0);
      await manager.close();
      const storePath = join(directory, 'identities', 'authorizations.json');
      const store = JSON.parse(await readFile(storePath, 'utf8'));
      store.records[0].authorization.status = 'configuring';
      await writeFile(storePath, JSON.stringify(store));
      const beforeRestart = passwords;
      manager = new SshPasswordlessManager(
        join(directory, 'identities'),
        targets,
        connections,
        events,
        join(directory, 'ssh', 'known_hosts'),
      );
      assert.equal(manager.list()[0]?.status, 'failed');
      assert.equal(manager.list()[0]?.error?.code, 'SSH_PASSWORDLESS_INTERRUPTED');
      assert.equal(passwords, beforeRestart, 'local recovery must not initiate SSH authentication');
      rejectKeys = false;
      result = await run({ id: target.id, action: 'revoke', authorizationId: keyId });
      assert.deepEqual(result, []);
      const revoked = await readFile(authorizedPath, 'utf8');
      assert.ok(revoked.includes(otherKey));
      assert.ok(!revoked.includes('hearth-ssh:'));
      await assert.rejects(stat(identity), { code: 'ENOENT' });
    } finally {
      await manager.close();
      connections.close();
      stop();
      events.close();
      storage.close();
      for (const child of children) child.kill();
      for (const socket of forwardedSockets) socket.destroy();
      for (const client of clients) client.end();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(directory, { recursive: true, force: true });
    }
  },
);
