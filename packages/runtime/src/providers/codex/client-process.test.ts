import { expect, test } from 'bun:test';
import { spawn } from 'node:child_process';
import { mkdtemp, chmod, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { CodexAppServerClient } from './client';

const unixTest = process.platform === 'win32' ? test.skip : test;

for (const ending of ['close', 'exit'] as const) {
  test(`Codex rejects a request when ${ending} occurs during identity capture`, async () => {
    let releaseIdentity!: () => void;
    let writes = 0;
    // Keep identity capture pending without spawning or signaling real processes.
    const control = {
      pending: new Map(),
      nextId: 1,
      closing: false,
      terminated: false,
      identityReady: new Promise<void>((resolve) => {
        releaseIdentity = resolve;
      }),
      child: {
        pid: 123,
        exitCode: null,
        signalCode: null,
        stdin: {
          writable: true,
          write() {
            writes++;
          },
          end() {
            this.writable = false;
          },
        },
      },
      signalTree: async () => {},
      waitForTreeExit: async () => true,
    };
    const client = Object.assign(
      Object.create(CodexAppServerClient.prototype),
      control,
    ) as CodexAppServerClient;
    const result = client.request('initialize', {}, 1_000).catch((error: unknown) => error);
    const closed = ending === 'close' ? client.close() : undefined;
    if (ending === 'exit') {
      (client as unknown as { terminated: boolean }).terminated = true;
    }
    releaseIdentity();
    expect(await result).toMatchObject({ code: 'CODEX_PROCESS_CLOSED' });
    await closed;
    expect(writes).toBe(0);
    expect(control.pending.size).toBe(0);
  });
}

test('Codex reports a broken stdin followed by process exit only once', () => {
  let exits = 0;
  let failures = 0;
  const client = Object.assign(Object.create(CodexAppServerClient.prototype), {
    pending: new Map([
      [
        1,
        {
          timeout: setTimeout(() => {}, 1_000),
          reject: () => {
            failures++;
          },
        },
      ],
    ]),
    exitHandler: () => {
      exits++;
    },
    exitReported: false,
  }) as unknown as { handleExit(error: Error): void };
  client.handleExit(new Error('Broken pipe'));
  client.handleExit(new Error('Process exited'));
  expect(exits).toBe(1);
  expect(failures).toBe(1);
});

function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

async function fixture(ignoreTerm: boolean, toolIgnoresTerm = true, detachedTool = false) {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-codex-process-'));
  const binary = join(directory, 'codex');
  await writeFile(
    binary,
    `#!/usr/bin/env node
const { spawn } = require('node:child_process');
const child = spawn(process.execPath, ['-e', ${JSON.stringify(`${toolIgnoresTerm ? "process.on('SIGTERM', () => {});" : ''} console.log('ready'); setInterval(() => {}, 1000);`)}], { detached: ${detachedTool}, stdio: ['ignore', 'pipe', 'inherit'] });
process.on('SIGTERM', () => { ${ignoreTerm ? '' : 'process.exit(0);'} });
child.stdout.once('data', () => console.log(JSON.stringify({ method: 'fixture/ready', params: { root: process.pid, child: child.pid } })));
setInterval(() => {}, 1000);
`,
  );
  await chmod(binary, 0o755);
  const client = new CodexAppServerClient(binary, directory, process.env);
  const pids = await new Promise<{ root: number; child: number }>((resolve, reject) => {
    const timeout = setTimeout(() => reject(new Error('Fixture startup timed out')), 5_000);
    client.onNotification((method, params) => {
      if (method !== 'fixture/ready') return;
      clearTimeout(timeout);
      resolve(params as { root: number; child: number });
    });
  });
  const ownership = client as unknown as {
    identityReady: Promise<void>;
    processTree: { live(): Promise<unknown> };
  };
  await ownership.identityReady;
  await ownership.processTree.live();
  return {
    client,
    pids,
    async cleanup() {
      try {
        await client.close();
      } finally {
        for (const pid of [pids.child, pids.root]) {
          try {
            process.kill(pid, 'SIGKILL');
          } catch (error) {
            if ((error as NodeJS.ErrnoException).code !== 'ESRCH') throw error;
          }
        }
        await rm(directory, { recursive: true, force: true });
      }
    },
  };
}

for (const ignoreTerm of [false, true]) {
  unixTest(
    `Codex close reaps tool descendants when leader ${ignoreTerm ? 'ignores SIGTERM' : 'exits first'}`,
    async () => {
      const f = await fixture(ignoreTerm);
      const other = spawn('node', ['-e', 'setInterval(() => {}, 1000)'], {
        detached: true,
        stdio: 'ignore',
      });
      try {
        const started = Date.now();
        await Promise.all([f.client.close(), f.client.close()]);
        expect(Date.now() - started).toBeLessThan(4_500);
        expect(alive(f.pids.root)).toBe(false);
        expect(alive(f.pids.child)).toBe(false);
        expect(alive(other.pid!)).toBe(true);
        await f.client.close();
      } finally {
        other.kill('SIGKILL');
        await f.cleanup();
      }
    },
    10_000,
  );
}

unixTest(
  'Codex close cleans descendants after an unexpected leader exit',
  async () => {
    const f = await fixture(false);
    try {
      process.kill(f.pids.root, 'SIGKILL');
      await f.client.close();
      expect(alive(f.pids.root)).toBe(false);
      expect(alive(f.pids.child)).toBe(false);
    } finally {
      await f.cleanup();
    }
  },
  10_000,
);

unixTest('Codex closes a cooperative process group without escalation', async () => {
  const f = await fixture(false, false);
  try {
    const started = Date.now();
    await f.client.close();
    expect(Date.now() - started).toBeLessThan(1_500);
    expect(alive(f.pids.root)).toBe(false);
    expect(alive(f.pids.child)).toBe(false);
  } finally {
    await f.cleanup();
  }
});

unixTest('Codex close retries after a signaling failure', async () => {
  const f = await fixture(false, false);
  const control = f.client as unknown as {
    signalGroup(pid: number, signal: NodeJS.Signals): void;
  };
  const signalGroup = control.signalGroup.bind(f.client);
  let fail = true;
  control.signalGroup = (pid, signal) => {
    if (fail) {
      fail = false;
      throw new Error('Injected signal failure');
    }
    signalGroup(pid, signal);
  };
  try {
    await expect(f.client.close()).rejects.toThrow('Injected signal failure');
    expect(alive(f.pids.child)).toBe(true);
    await f.client.close();
    expect(alive(f.pids.child)).toBe(false);
  } finally {
    await f.cleanup();
  }
});

for (const ignoreTerm of [false, true]) {
  unixTest(
    `Codex closes independent tool groups when leader ${ignoreTerm ? 'ignores termination' : 'exits first'}`,
    async () => {
      const f = await fixture(ignoreTerm, true, true);
      try {
        await f.client.close();
        expect(alive(f.pids.root)).toBe(false);
        expect(alive(f.pids.child)).toBe(false);
      } finally {
        await f.cleanup();
      }
    },
    15_000,
  );
}
