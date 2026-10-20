import { expect, test } from 'bun:test';
import { mkdtemp, rm, writeFile, mkdir, readFile, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { Duplex } from 'node:stream';
import { RemoteRelayInstaller } from './remote-relay-installer.ts';
import { spawn, execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { quotePosix } from './remote-node-resolution.ts';
import type { SshTransport } from './ssh-transport.ts';

for (const kind of ['redacted', 'unavailable', 'incompatible', 'node-start'] as const) {
  const missingLog = kind === 'unavailable';
  test(`SSH setup reports a failed release path with ${kind} diagnostics`, async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-install-test-'));
    try {
      await writeFile(join(root, 'manifest.json'), JSON.stringify({ buildId: 'a'.repeat(64) }));
      for (const name of ['relay.mjs', 'package.json', 'package-lock.json'])
        await writeFile(join(root, name), '{}');
      const installer = new RemoteRelayInstaller(root, root);
      Object.defineProperty(installer, 'download', {
        value: async () => Buffer.from('test archive'),
      });
      const transport = {
        async exec(command: string) {
          let output = '';
          if (command === 'uname -sm') output = 'Linux x86_64\n';
          if (command.includes('HEARTH_UPLOAD_OK')) output = 'HEARTH_UPLOAD_OK\n';
          // OpenSSH reports a remote command exit as a channel error.
          if (kind === 'node-start' && command.includes('HEARTH_INSTALL_OK'))
            output = 'HEARTH_NODE_START_FAILED\n';
          if (!missingLog && kind !== 'node-start' && command.includes('HEARTH_INSTALL_OK'))
            throw new Error('Remote setup command exited with code 1');
          if (command.includes('tail -c')) {
            if (missingLog) throw new Error('SSH disconnected while reading log');
            output =
              kind === 'incompatible'
                ? "node: /lib64/libc.so.6: version `GLIBC_2.28' not found\nnode: /lib64/libstdc++.so.6: version `CXXABI_1.3.11' not found"
                : kind === 'node-start'
                  ? 'node: Permission denied'
                  : 'npm error gyp ERR! find Python\nhttps://user:private@registry.test/pkg\n_authToken=private-token\nAuthorization: Bearer private-bearer';
          }
          let emitted = false;
          return new Duplex({
            read() {
              if (emitted) return;
              emitted = true;
              if (output) this.push(Buffer.from(output));
              this.push(null);
            },
            write(_chunk, _encoding, callback) {
              callback();
            },
          });
        },
      } as SshTransport;
      let failure: any;
      try {
        await installer.attach(transport);
      } catch (error) {
        failure = error;
      }
      expect(failure.code).toBe(
        kind === 'incompatible'
          ? 'REMOTE_SYSTEM_INCOMPATIBLE'
          : kind === 'node-start'
            ? 'REMOTE_NODE_START_FAILED'
            : 'REMOTE_SETUP_FAILED',
      );
      expect(failure.details.installLogPath).toMatch(
        /^~\/\.hearth\/relay-releases\/a{64}-[\da-f-]+\/install\.log$/,
      );
      expect(failure.message).toContain(failure.details.installLogPath);
      if (kind === 'incompatible') {
        expect(failure.message).toContain('glibc >= 2.28');
        expect(failure.message).toContain('libstdc++ >= 6.0.25');
      }
      if (kind === 'redacted') {
        expect(failure.message).toContain('find Python');
        expect(failure.message).not.toContain('private');
        expect(failure.message).toContain('[redacted]');
      }
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  });
}

test('a verified host toolchain skips Node download and uses isolated dependency releases', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-host-node-test-'));
  try {
    await writeFile(join(root, 'manifest.json'), JSON.stringify({ buildId: 'a'.repeat(64) }));
    for (const name of ['relay.mjs', 'package.json', 'package-lock.json'])
      await writeFile(join(root, name), '{}');
    const releases: string[] = [];
    for (const version of ['v22.19.0', 'v24.21.0']) {
      const installer = new RemoteRelayInstaller(root, root);
      Object.defineProperty(installer, 'download', {
        value: async () => {
          throw new Error('Must not download Node');
        },
      });
      const commands: string[] = [];
      const transport = {
        async exec(command: string) {
          commands.push(command);
          let output = '';
          if (command === 'uname -sm') output = 'Linux x86_64\n';
          if (command.includes('command -v node 2>') && !command.includes('relay.token'))
            output = '/opt/host node/bin/node\n';
          if (command.includes('HEARTH_NODE_TOOLCHAIN'))
            output = `HEARTH_NODE_TOOLCHAIN ${JSON.stringify({ nodePath: '/opt/host node/bin/node', version, abi: version.startsWith('v22') ? '127' : '137', platform: 'linux', arch: 'x64' })}\nHEARTH_NPM_PATH /opt/host node/bin/npm\nHEARTH_NPM_VERSION\n10.9.3\n`;
          if (command.includes('HEARTH_UPLOAD_OK')) output = 'HEARTH_UPLOAD_OK\n';
          if (command.includes('HEARTH_INSTALL_OK')) output = 'HEARTH_INSTALL_OK\n';
          if (command.includes('HEARTH_RELEASE_OK')) output = 'HEARTH_RELEASE_OK\n';
          if (command.includes('--bridge')) throw new Error('Stop before relay handshake');
          let emitted = false;
          return new Duplex({
            read() {
              if (emitted) return;
              emitted = true;
              if (output) this.push(Buffer.from(output));
              this.push(null);
            },
            write(_chunk, _encoding, callback) {
              callback();
            },
          });
        },
      } as SshTransport;
      await expect(installer.attach(transport)).rejects.toThrow('Stop before relay handshake');
      const setup = commands.find((command) => command.includes('HEARTH_INSTALL_OK'))!;
      expect(setup).toContain(quotePosix("'/opt/host node/bin/npm' ci").slice(1, -1));
      expect(setup).not.toContain('tar -xzf');
      expect(commands.filter((command) => command.includes('HEARTH_UPLOAD_OK')).length).toBe(3);
      const launch = commands.at(-1)!;
      expect(launch).toContain(quotePosix("exec '/opt/host node/bin/node'").slice(1, -1));
      releases.push(launch.match(/relay-releases\/([^/]+)\//)![1]!);
    }
    expect(releases[0]).not.toBe(releases[1]);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test.skipIf(!existsSync('/bin/csh')).each([false, true])(
  'csh deployment validates the bundle before marking ready (broken bundle: %s)',
  async (brokenBundle) => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-csh-install-'));
    const bin = join(root, 'host tools', 'bin');
    const node = join(bin, 'node');
    const marker = join(root, 'launched');
    try {
      await mkdir(bin, { recursive: true });
      await mkdir(join(root, '.hearth', 'remote'), { recursive: true });
      await writeFile(join(root, '.hearth', 'remote', 'relay.token'), 'a'.repeat(64));
      await writeFile(join(root, 'manifest.json'), JSON.stringify({ buildId: 'a'.repeat(64) }));
      for (const name of ['relay.mjs', 'package.json', 'package-lock.json'])
        await writeFile(join(root, name), '{}');
      const toolchain = JSON.stringify({
        nodePath: node,
        version: 'v24.21.0',
        abi: '137',
        platform: 'darwin',
        arch: 'arm64',
      });
      await writeFile(
        node,
        `#!/bin/sh
case "$*" in
  *HEARTH_NODE_TOOLCHAIN*) printf '%s\\n' ${quotePosix('HEARTH_NODE_TOOLCHAIN ' + toolchain)} ;;
  --version) echo v24.21.0 ;;
  *--check*) ${brokenBundle ? `echo "Cannot find module './impl/format'" >&2; exit 1` : 'exit 0'} ;;
  *--bridge*) touch ${quotePosix(marker)} ;;
  *Buffer.from*) exec ${quotePosix(execFileSync('which', ['node'], { encoding: 'utf8' }).trim())} "$@" ;;
  *renameSync*) exec ${quotePosix(process.execPath)} "$@" ;;
  *) exit 0 ;;
esac
`,
        { mode: 0o700 },
      );
      await writeFile(
        join(bin, 'npm'),
        '#!/bin/sh\nif [ "$1" = --version ]; then echo 11.0.0; fi\n',
        { mode: 0o700 },
      );
      const commands: string[] = [];
      const transport = {
        async exec(command: string) {
          commands.push(command);
          const child = spawn(
            '/bin/csh',
            ['-f', '-c', command === 'uname -sm' ? 'echo Darwin arm64' : command],
            {
              env: { ...process.env, HOME: root, PATH: `${bin}:/usr/bin:/bin` },
            },
          );
          const stream = new Duplex({
            read() {
              child.stdout.resume();
            },
            write(bytes, encoding, callback) {
              child.stdin.write(bytes, encoding, callback);
            },
            final(callback) {
              child.stdin.end(callback);
            },
            destroy(error, callback) {
              child.kill();
              callback(error);
            },
          });
          child.stdout.on('data', (bytes) => {
            if (!stream.push(bytes)) child.stdout.pause();
          });
          child.stdout.on('end', () => stream.push(null));
          child.stdin.on('error', (error) => stream.destroy(error));
          let diagnostics = '';
          child.stderr.on('data', (bytes) => {
            diagnostics += bytes;
          });
          child.on('error', (error) => stream.destroy(error));
          child.on('exit', (code) => {
            if (code) stream.destroy(new Error(diagnostics || `Command exited ${code}`));
          });
          return stream;
        },
      } as SshTransport;
      const installer = new RemoteRelayInstaller(root, root);
      Object.defineProperty(installer, 'download', {
        value: async () => {
          throw new Error('Host Node must be used');
        },
      });
      if (brokenBundle) {
        let failure: any;
        try {
          await installer.attach(transport);
        } catch (error) {
          failure = error;
        }
        expect(failure.code).toBe('REMOTE_SETUP_FAILED');
        expect(failure.message).toContain("Cannot find module './impl/format'");
        const installLog = failure.details.installLogPath.replace('~', root);
        expect(existsSync(join(installLog, '..', 'ready'))).toBe(false);
        expect(existsSync(marker)).toBe(false);
        return;
      }
      // The shim exits at launch instead of serving RPC; all deployment stages have already run.
      await installer.attach(transport).catch((error) => {
        if (!existsSync(marker)) throw error;
      });
      expect(await readFile(marker, 'utf8')).toBe('');
      expect(commands.filter((command) => command.includes('HEARTH_UPLOAD_OK')).length).toBe(3);
      expect(commands.find((command) => command.includes('HEARTH_INSTALL_OK'))).toStartWith(
        '/bin/sh -c ',
      );
      expect(commands.at(-1)).toStartWith('/bin/sh -c ');
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  },
);

for (const mode of ['healthy', 'busy-old', 'idle-old', 'legacy-old', 'unresponsive'] as const)
  test(`read-only relay probe handles ${mode} without installing dependencies`, async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-relay-probe-'));
    const buildId = 'a'.repeat(64);
    const incarnation = '11111111-1111-4111-8111-111111111111';
    const commands: string[] = [];
    const requests: string[] = [];
    const { encodeRemoteFrame, RemoteFrameDecoder } = await import('./remote-frame.ts');
    try {
      await writeFile(join(root, 'manifest.json'), JSON.stringify({ buildId }));
      const transport = {
        async exec(command: string) {
          commands.push(command);
          if (commands.length > 3) throw new Error('Deployment started after idle retirement');
          if (command.includes('Buffer.from')) {
            let sent = false;
            const decoder = new RemoteFrameDecoder((request: any) => {
              if (request.kind === 'relay.ping')
                stream.push(encodeRemoteFrame({ kind: 'relay.pong', id: request.id }));
              if (request.kind === 'request') {
                requests.push(request.method);
                stream.push(
                  encodeRemoteFrame({
                    kind: 'response',
                    id: request.id,
                    ok: true,
                    result: {
                      buildId: 'old',
                      incarnation,
                      blockers: mode === 'idle-old' ? [] : ['running-terminal'],
                      activeRequests: 0,
                      stopped: mode === 'idle-old',
                    },
                  }),
                );
                if (mode === 'idle-old') stream.push(null);
              }
            });
            const stream = new Duplex({
              read() {
                if (sent) return;
                sent = true;
                this.push(
                  encodeRemoteFrame(
                    mode === 'unresponsive'
                      ? { kind: 'relay.unavailable', reason: 'unresponsive' }
                      : {
                          kind: 'relay.hello',
                          protocolVersion: 1,
                          buildId: mode === 'healthy' ? buildId : 'old',
                          incarnation,
                          platform: 'linux',
                          arch: 'x64',
                          homePath: '/home/test',
                          capabilities: ['busy-old', 'idle-old'].includes(mode)
                            ? ['relay-lifecycle']
                            : [],
                        },
                  ),
                );
              },
              write(bytes, _encoding, done) {
                decoder.feed(bytes);
                done();
              },
            });
            return stream;
          }
          const output = command === 'uname -sm' ? 'Linux x86_64\n' : '/opt/node\n';
          let sent = false;
          return new Duplex({
            read() {
              if (sent) return;
              sent = true;
              this.push(output);
              this.push(null);
            },
            write(_bytes, _encoding, done) {
              done();
            },
          });
        },
      } as SshTransport;
      const installer = new RemoteRelayInstaller(root, root);
      if (mode === 'idle-old')
        Object.defineProperty(installer, 'download', {
          value: async () => {
            throw new Error('Deployment started after idle retirement');
          },
        });
      if (mode === 'unresponsive')
        await expect(installer.attach(transport)).rejects.toMatchObject({
          code: 'REMOTE_SERVICE_UNRESPONSIVE',
        });
      else if (mode === 'idle-old')
        await expect(installer.attach(transport)).rejects.toThrow(
          'Deployment started after idle retirement',
        );
      else {
        const client = await installer.attach(transport);
        expect(client.buildCompatible).toBe(mode === 'healthy');
        client.close();
      }
      if (mode === 'idle-old') expect(commands.length).toBeGreaterThan(3);
      else expect(commands).toHaveLength(3);
      expect(requests).toEqual(
        ['busy-old', 'idle-old'].includes(mode) ? ['sshRelay.stopIfIdle'] : [],
      );
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  });

for (const scenario of [
  { saved: 'valid', fallback: 'path', absent: false },
  { saved: 'missing', fallback: 'path', absent: false },
  { saved: 'broken', fallback: 'bundled', absent: false },
  { saved: 'missing', fallback: 'path', absent: true },
] as const)
  test(`relay probe selects a runnable Node with ${scenario.saved} saved path and ${scenario.absent ? 'absent' : 'live'} service`, async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-probe-node-'));
    const buildId = 'a'.repeat(64);
    const node = execFileSync('which', ['node'], { encoding: 'utf8' }).trim();
    const saved = join(root, 'old tools', 'node');
    const fallback = join(
      root,
      scenario.fallback === 'bundled' ? '.hearth/relay-releases/test/node-test/bin' : 'new tools',
      'node',
    );
    const { dirname } = await import('node:path');
    const { encodeRemoteFrame, RemoteFrameDecoder } = await import('./remote-frame.ts');
    let selected: string | undefined;
    let launched = false;
    try {
      await mkdir(join(root, '.hearth/remote'), { recursive: true });
      await mkdir(dirname(saved), { recursive: true });
      await mkdir(dirname(fallback), { recursive: true });
      await writeFile(join(root, 'manifest.json'), JSON.stringify({ buildId }));
      await writeFile(join(root, '.hearth/remote/relay.token'), 'b'.repeat(64));
      await writeFile(join(root, '.hearth/remote/relay-node'), saved);
      await symlink(node, fallback);
      if (scenario.saved === 'valid') await symlink(node, saved);
      if (scenario.saved === 'broken')
        await writeFile(saved, '#!/bin/sh\nexit 1\n', { mode: 0o700 });
      const transport = {
        async exec(command: string) {
          if (launched) throw new Error('Deployment reached');
          if (command.includes('Buffer.from')) {
            launched = true;
            expect(command).toContain(quotePosix(quotePosix(selected!)).slice(1, -1));
            let sent = false;
            const decoder = new RemoteFrameDecoder((message: any) => {
              if (message.kind === 'relay.ping')
                stream.push(encodeRemoteFrame({ kind: 'relay.pong', id: message.id }));
            });
            const stream = new Duplex({
              read() {
                if (sent) return;
                sent = true;
                this.push(
                  encodeRemoteFrame(
                    scenario.absent
                      ? { kind: 'relay.unavailable', reason: 'absent' }
                      : {
                          kind: 'relay.hello',
                          protocolVersion: 1,
                          buildId,
                          incarnation: '11111111-1111-4111-8111-111111111111',
                          platform: 'linux',
                          arch: 'x64',
                          homePath: root,
                          capabilities: [],
                        },
                  ),
                );
              },
              write(bytes, _encoding, done) {
                decoder.feed(bytes);
                done();
              },
            });
            return stream;
          }
          const output =
            command === 'uname -sm'
              ? 'Linux x86_64\n'
              : execFileSync('/bin/sh', ['-c', command], {
                  encoding: 'utf8',
                  env: { ...process.env, HOME: root, PATH: `${dirname(fallback)}:/usr/bin:/bin` },
                });
          if (command !== 'uname -sm') selected = output.trim();
          let sent = false;
          return new Duplex({
            read() {
              if (sent) return;
              sent = true;
              this.push(output);
              this.push(null);
            },
            write(_bytes, _encoding, done) {
              done();
            },
          });
        },
      } as SshTransport;
      const installer = new RemoteRelayInstaller(root, root);
      Object.defineProperty(installer, 'download', {
        value: async () => {
          throw new Error('Deployment reached');
        },
      });
      if (scenario.absent)
        await expect(installer.attach(transport)).rejects.toThrow('Deployment reached');
      else {
        const client = await installer.attach(transport);
        expect(client.buildCompatible).toBe(true);
        client.close();
      }
      expect(selected).toBe(scenario.saved === 'valid' ? saved : fallback);
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  });
