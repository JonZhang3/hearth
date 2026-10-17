/** Opt-in Linux/logind check: HEARTH_TEST_LOGIND=1 node --test apps/desktop/test/linux-power-inhibitor.integration.ts */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { LinuxPowerInhibitor } from '../src/main/linux-power-inhibitor.ts';

if (process.argv.includes('--owner')) {
  setInterval(() => {}, 1000);
  const inhibitor = new LinuxPowerInhibitor(() => {
    if (inhibitor.status.state === 'requested') process.stdout.write('ready\n');
    if (inhibitor.status.state === 'failed') process.exitCode = 1;
  });
  process.stdin.on('data', () => {
    inhibitor.stop();
    process.stdin.pause();
  });
  inhibitor.start();
} else {
  for (const action of ['stop', 'kill'] as const) {
    test(
      `logind releases both locks after ${action}`,
      {
        skip: process.platform !== 'linux' || process.env.HEARTH_TEST_LOGIND !== '1',
        timeout: 20_000,
      },
      async () => {
        const owner = spawn(process.execPath, [fileURLToPath(import.meta.url), '--owner'], {
          stdio: 'pipe',
        });
        let output = '';
        owner.stdout.on('data', (chunk) => {
          output += chunk.toString();
        });
        const canary = spawn('/bin/cat', [], { stdio: 'pipe' });
        const waitFor = async (condition: () => boolean) => {
          for (let i = 0; i < 100; i++) {
            if (condition()) return;
            await delay(100);
          }
          throw new Error('Timed out waiting for lock lifecycle');
        };
        let children: number[] = [];
        try {
          await waitFor(() => output.includes('ready'));
          children = execFileSync('ps', ['-o', 'pid=', '--ppid', String(owner.pid)], {
            encoding: 'utf8',
          })
            .trim()
            .split(/\s+/)
            .map(Number);
          const locks = () =>
            execFileSync('systemd-inhibit', ['--list', '--no-pager', '--no-legend'], {
              encoding: 'utf8',
            });
          assert.ok(
            children.some((pid) =>
              locks()
                .split('\n')
                .some(
                  (line) =>
                    line.split(/\s+/).includes(String(pid)) &&
                    /sleep:handle-lid-switch|handle-lid-switch:sleep/.test(line),
                ),
            ),
          );
          const holders = children.flatMap((pid) =>
            execFileSync('ps', ['-o', 'pid=', '--ppid', String(pid)], { encoding: 'utf8' })
              .trim()
              .split(/\s+/)
              .map(Number),
          );
          children.push(...holders);
          const alive = (pid: number) => {
            try {
              process.kill(pid, 0);
              return true;
            } catch {
              return false;
            }
          };
          if (action === 'kill') owner.kill('SIGKILL');
          else owner.stdin.write('stop\n');
          await waitFor(() => children.every((pid) => !alive(pid)));
          assert.ok(canary.pid && alive(canary.pid), 'unrelated processes survive');
          if (action === 'stop')
            assert.ok(owner.pid && alive(owner.pid), 'stopping the lock preserves its owner');
          for (const pid of children)
            assert.ok(
              !locks()
                .split('\n')
                .some((line) => line.split(/\s+/).includes(String(pid))),
            );
        } finally {
          owner.kill('SIGKILL');
          canary.stdin.destroy();
          for (const pid of children) {
            try {
              process.kill(pid, 'SIGTERM');
            } catch {}
          }
        }
      },
    );
  }
}
