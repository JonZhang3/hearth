import { type ProcessSample } from '../../../packages/runtime/src/resource-process-sampler';
import { expect, test } from 'bun:test';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { prepareRuntimeForceKill } from '../src/main/runtime-process-tree';

const row = (pid: number, parentPid: number, startedAt = String(pid)): ProcessSample => ({
  pid,
  parentPid,
  startedAt,
  name: 'service',
  cpuMs: 0,
  memory: 0,
});

test('cleans reparented and new descendants while excluding reused PIDs and unrelated services', async () => {
  let rows = [row(1, 0), row(2, 1), row(3, 2), row(4, 1), row(9, 0)];
  const killed: number[] = [];
  const stop = await prepareRuntimeForceKill(
    1,
    async () => rows,
    (pid) => {
      killed.push(pid);
    },
  );
  rows = [row(1, 0), row(3, 0), row(4, 0, 'replacement'), row(5, 1), row(9, 0)];
  await stop(() => true);
  expect(killed).toEqual([5, 3, 1]);
});

test('does not signal a replaced Runtime or one no longer owned by Main', async () => {
  let rows = [row(1, 0), row(2, 1)];
  const killed: number[] = [];
  const stop = await prepareRuntimeForceKill(
    1,
    async () => rows,
    (pid) => {
      killed.push(pid);
    },
  );
  await stop(() => false);
  rows = [row(1, 0, 'replacement'), row(2, 0)];
  await expect(stop(() => true)).rejects.toThrow('identity changed');
  expect(killed).toEqual([]);
});

test('refuses blind PID-only termination when the verification sweep fails', async () => {
  let fail = false;
  const killed: number[] = [];
  const stop = await prepareRuntimeForceKill(
    1,
    async () => {
      if (fail) throw new Error('sampling failed');
      return [row(1, 0)];
    },
    (pid) => {
      killed.push(pid);
    },
  );
  fail = true;
  await expect(stop(() => true)).rejects.toThrow('sampling failed');
  expect(killed).toEqual([]);
});

test.skipIf(process.platform === 'win32')(
  'force shutdown stops a real owned background service',
  async () => {
    const service = 'setInterval(() => {}, 1000)';
    const child = spawn(
      'node',
      [
        '-e',
        `
    const {spawn}=require('node:child_process');
    process.on('SIGTERM',()=>{});
    const service=spawn(process.execPath,['-e',${JSON.stringify(service)}],{stdio:'ignore'});
    console.log(service.pid);
    setInterval(()=>{},1000);
  `,
      ],
      { stdio: ['ignore', 'pipe', 'pipe'] },
    );
    let servicePid: number | undefined;
    const alive = (pid: number) => {
      try {
        process.kill(pid, 0);
        return true;
      } catch {
        return false;
      }
    };
    try {
      const [output] = await once(child.stdout!, 'data');
      servicePid = Number(String(output).trim());
      expect(alive(servicePid)).toBe(true);
      const stop = await prepareRuntimeForceKill(child.pid!);
      child.kill('SIGTERM');
      const exited = once(child, 'exit');
      await stop(() => child.exitCode === null && child.signalCode === null);
      await exited;
      for (let retry = 0; retry < 100 && alive(servicePid); retry++)
        await new Promise((resolve) => setTimeout(resolve, 20));
      expect(alive(servicePid)).toBe(false);
    } finally {
      if (servicePid && alive(servicePid)) process.kill(servicePid, 'SIGKILL');
      if (child.exitCode === null && child.signalCode === null) child.kill('SIGKILL');
    }
  },
  10_000,
);
