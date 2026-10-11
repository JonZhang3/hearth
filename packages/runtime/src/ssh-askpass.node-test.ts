import assert from 'node:assert/strict';
import test from 'node:test';
import { createServer } from 'node:net';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { mkdtemp, rm, readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { createSshAskpass } from './ssh-askpass.ts';

const exec = promisify(execFile);
for (const accepted of [true, false])
  test(`system askpass preserves UTF-8 and shell metacharacters with accepted=${accepted}`, async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hearth-askpass-test-'));
    const prompt = '密码 for "host"\n$(echo injected) `command` \' & % ^ !';
    const secret = '口令 \' "$() `&%\\\nsecond line';
    const server = createServer((socket) => {
      let bytes = Buffer.alloc(0);
      socket.on('data', (chunk) => {
        bytes = Buffer.concat([bytes, Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk)]);
        if (!bytes.includes(0)) return;
        assert.equal(bytes.toString('utf8'), `token\nconfirm\n${prompt}\0`);
        socket.write(accepted ? 'ok\n' : 'error\n');
        socket.end(accepted ? secret + '\n' : '');
      });
    });
    try {
      await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
      const address = server.address();
      assert.ok(address && typeof address !== 'string');
      const helper = await createSshAskpass(directory);
      assert.equal(
        (await readFile(helper.wrapper, 'utf8')).includes('ELECTRON_RUN_AS_NODE'),
        false,
      );
      const executable =
        process.platform === 'win32'
          ? join(
              process.env.WINDIR ?? 'C:\\Windows',
              'System32',
              'WindowsPowerShell',
              'v1.0',
              'powershell.exe',
            )
          : helper.wrapper;
      const args =
        process.platform === 'win32'
          ? [
              '-NoProfile',
              '-NonInteractive',
              '-ExecutionPolicy',
              'Bypass',
              '-File',
              helper.env.HEARTH_ASKPASS_HELPER,
              prompt,
            ]
          : [prompt];
      const run = exec(executable, args, {
        env: {
          ...process.env,
          ...helper.env,
          HEARTH_ASKPASS_PORT: String(address.port),
          HEARTH_ASKPASS_TOKEN: 'token',
          SSH_ASKPASS_PROMPT: 'confirm',
          HEARTH_ASKPASS_NODE: '/unavailable-node',
        },
        timeout: 5000,
      });
      if (accepted) assert.equal((await run).stdout, secret + '\n');
      else await assert.rejects(run);
    } finally {
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(directory, { recursive: true, force: true });
    }
  });
