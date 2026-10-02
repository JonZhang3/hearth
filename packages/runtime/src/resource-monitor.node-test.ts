import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { setTimeout as delay } from 'node:timers/promises';
import { test } from 'node:test';
import { ResourceMonitor } from './resource-monitor.ts';
import { readProcessSamples } from './resource-process-sampler.ts';
import { InternalProcessRegistry } from './internal-process-registry.ts';
import { createTrackedClaudeProcess } from './providers/claude-process.ts';

test(
  'native sampler reports live workspace processes and does not own their lifetime',
  { skip: !['darwin', 'linux', 'win32'].includes(process.platform) },
  async () => {
    const children = [
      spawn(
        process.execPath,
        [
          '-e',
          'const memory = Buffer.alloc(24 * 1024 * 1024, 1); setInterval(() => { const until = Date.now() + 50; while (Date.now() < until) Math.sqrt(Math.random()); }, 100);',
        ],
        { stdio: 'ignore' },
      ),
      spawn(process.execPath, ['-e', 'setInterval(() => {}, 1000)'], { stdio: 'ignore' }),
    ];
    const monitor = new ResourceMonitor({
      runtimeInstanceId: 'native-test',
      inventory: () => ({
        workspaces: children.map((_, index) => ({
          workspaceId: `workspace-${index}`,
          workspaceName: `Workspace ${index}`,
          projectId: 'test',
          projectName: 'Test',
        })),
        roots: children.map((child, index) => ({
          id: String(index),
          kind: 'terminal',
          label: String(index),
          pid: child.pid,
          workspaceId: `workspace-${index}`,
        })),
      }),
    });
    try {
      await delay(500);
      const first = await monitor.getSnapshot();
      assert.equal(first.status, 'ready');
      assert.ok(first.workspaces.every((workspace) => workspace.memory! > 0));
      assert.ok(first.workspaces.every((workspace) => workspace.cpu === null));
      await delay(2000);
      const second = await monitor.getSnapshot();
      assert.equal(second.status, 'ready');
      assert.ok(second.workspaces[0]!.cpu! > 1, 'busy child must consume CPU');
      assert.deepEqual(
        second.workspaces.map((workspace) => workspace.sources[0]!.processes[0]!.pid),
        children.map((child) => child.pid),
      );
      const raw = await readProcessSamples(process.platform);
      for (const workspace of second.workspaces) {
        const pid = workspace.sources[0]!.processes[0]!.pid;
        const osRow = raw.find((row) => row.pid === pid)!;
        assert.ok(
          Math.abs(workspace.memory! - osRow.memory!) < 32 * 1024 * 1024,
          'RSS agrees with independent OS sweep',
        );
      }
      await monitor.close();
      for (const child of children)
        assert.equal(child.exitCode, null, 'closing monitor must not stop business processes');
      console.log(
        `RESOURCE_NATIVE: ${JSON.stringify(second.workspaces.map((workspace) => ({ workspace: workspace.workspaceId, cpu: workspace.cpu, memory: workspace.memory })))}`,
      );
    } finally {
      await monitor.close();
      await Promise.all(
        children.map(async (child) => {
          if (child.exitCode === null && child.signalCode === null) {
            const exited = once(child, 'exit');
            child.kill();
            await exited;
          }
        }),
      );
    }
  },
);

test('Claude spawn observer forwards stdio and preserves graceful stdin-EOF shutdown', async () => {
  const registry = new InternalProcessRegistry();
  const controller = new AbortController();
  const child = createTrackedClaudeProcess(registry, { label: 'Claude' }).spawn({
    command: process.execPath,
    args: [
      '-e',
      "process.stdin.resume(); process.stdin.on('data', data => process.stdout.write(data)); process.stdin.on('end', () => { process.stdout.write('closed'); });",
    ],
    cwd: process.cwd(),
    env: process.env,
    signal: controller.signal,
  });
  try {
    assert.equal(registry.has(child.pid!), true);
    let output = '';
    child.stdout.on('data', (data) => {
      output += String(data);
    });
    const exited = once(child, 'exit');
    child.stdin.end('hello');
    await exited;
    assert.equal(output, 'helloclosed');
    assert.equal(child.exitCode, 0);
    assert.equal(registry.has(child.pid!), false);
    assert.equal(controller.signal.aborted, false);
  } finally {
    if (child.exitCode === null && child.signalCode === null) child.kill();
  }
});
