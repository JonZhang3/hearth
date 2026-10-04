import { expect, test } from 'bun:test';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { prepareRuntimeForceKill } from '../src/main/runtime-process-tree';
import {
  parseWindowsProcessSamples,
  type ProcessSample,
} from '../../../packages/runtime/src/resource-process-sampler';

const row = (pid: number, parentPid: number, startedAt = String(pid)): ProcessSample => ({
  pid,
  parentPid,
  startedAt,
  name: 'service',
  cpuMs: 0,
  memory: 0,
});

test('excludes stale Windows parent links with full creation-time precision', async () => {
  const rows = parseWindowsProcessSamples(
    [
      '100\t0\t0\t0\t0\t639000000000000001\truntime.exe',
      '200\t100\t0\t0\t0\t639000000000000000\tunrelated.exe',
      '300\t200\t0\t0\t0\t639000000000000003\tunrelated-child.exe',
      '400\t100\t0\t0\t0\t639000000000000001\towned.exe',
    ].join('\n'),
  );
  const killed: number[] = [];
  const stop = await prepareRuntimeForceKill(
    100,
    async () => rows,
    (pid) => {
      killed.push(pid);
    },
  );
  await stop(() => true);
  expect(killed).toEqual([400, 100]);
});

test('validates intermediate parent links in a fresh shutdown capture', async () => {
  let rows = [row(10, 0, '100')];
  const killed: number[] = [];
  const stop = await prepareRuntimeForceKill(
    10,
    async () => rows,
    (pid) => {
      killed.push(pid);
    },
  );
  rows = [row(10, 0, '100'), row(20, 10, '300'), row(30, 20, '200'), row(40, 30, '400')];
  await stop(() => true);
  expect(killed).toEqual([20, 10]);
});

test('compares formatted process timestamps chronologically across month boundaries', async () => {
  const rows = [
    row(10, 0, 'Sat Aug 1 00:00:00 2026'),
    row(20, 10, 'Fri Jul 31 23:59:59 2026'),
    row(30, 10, 'Sat Aug 1 00:00:01 2026'),
  ];
  const killed: number[] = [];
  const stop = await prepareRuntimeForceKill(
    10,
    async () => rows,
    (pid) => {
      killed.push(pid);
    },
  );
  await stop(() => true);
  expect(killed).toEqual([30, 10]);
});

test('does not capture descendants when the initial root is absent', async () => {
  let rows = [row(20, 10, '200')];
  const killed: number[] = [];
  const stop = await prepareRuntimeForceKill(
    10,
    async () => rows,
    (pid) => {
      killed.push(pid);
    },
  );
  rows = [row(10, 0, '300'), row(20, 0, '200')];
  await stop(() => true);
  expect(killed).toEqual([10]);
});

test('rejects duplicate root rows and excludes ambiguous intermediate parents', async () => {
  let rows = [row(10, 0, '100'), row(20, 10, '200'), row(20, 10, '201'), row(30, 20, '300')];
  const killed: number[] = [];
  const stop = await prepareRuntimeForceKill(
    10,
    async () => rows,
    (pid) => {
      killed.push(pid);
    },
  );
  await stop(() => true);
  expect(killed).toEqual([10]);
  killed.length = 0;
  rows = [row(10, 0, '100'), row(10, 0, '101')];
  await expect(stop(() => true)).rejects.toThrow('identity changed');
  expect(killed).toEqual([]);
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
