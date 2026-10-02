import { expect, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import { ThreadIdSchema } from '@hearth/contracts';
import { InternalProcessRegistry } from './internal-process-registry.ts';
import { collectResourceInventory } from './resource-inventory.ts';

test('resource inventory binds explicit owners, classifies Scripts, and keeps remote PID namespaces separate', () => {
  const registry = new InternalProcessRegistry();
  const chatChild = Object.assign(new EventEmitter(), { pid: 20 });
  registry.track(chatChild as never, { threadId: ThreadIdSchema.parse('thread'), label: 'Codex' });
  registry.track(Object.assign(new EventEmitter(), { pid: 21 }) as never, { label: 'OpenCode' });
  const records = [
    {
      sessionId: 'local',
      workspaceId: 'a',
      state: 'running',
      target: { kind: 'local' },
      rootProcess: { pid: 10 },
      ownershipScope: { kind: 'process-group' },
    },
    {
      sessionId: 'ssh',
      workspaceId: 'b',
      state: 'running',
      target: { kind: 'ssh' },
      rootProcess: { pid: 9000 },
      ownershipScope: { kind: 'ssh-transport', localProcess: { pid: 11 } },
    },
    {
      sessionId: 'wsl',
      workspaceId: 'b',
      state: 'running',
      target: { kind: 'wsl' },
      rootProcess: { pid: 12 },
      ownershipScope: { kind: 'wsl-scope', rootPid: 8000 },
    },
    { sessionId: 'exited', workspaceId: 'a', state: 'exited' },
  ];
  const inventory = collectResourceInventory(
    {
      listProjects: () => [
        {
          project: { id: 'project', name: 'Project' },
          workspaces: [
            { id: 'a', path: '/repo/a', branch: 'main' },
            { id: 'b', path: '/repo/b', displayName: 'Feature' },
          ],
        },
      ],
      getChatThread: () => ({ workspaceId: 'a', title: 'Review' }),
    } as never,
    {
      list: () => ({
        sessions: [{ id: 'local', cwd: '/different/directory', terminalTitle: 'Shell' }],
      }),
      ownership: { list: () => records },
    } as never,
    { listRuns: () => [{ sessionId: 'local', name: 'Development server' }] } as never,
    registry,
    1,
  );
  expect(inventory.roots.find((root) => root.pid === 10)).toMatchObject({
    kind: 'script',
    workspaceId: 'a',
    label: 'Development server',
  });
  expect(inventory.roots.find((root) => root.pid === 20)).toMatchObject({
    kind: 'chat',
    workspaceId: 'a',
    label: 'Review',
  });
  expect(inventory.roots.find((root) => root.pid === 21)).toMatchObject({
    kind: 'service',
    label: 'OpenCode',
  });
  expect(inventory.roots.filter((root) => root.unsupported).map((root) => root.pid)).toEqual([
    11, 12,
  ]);
  expect(inventory.roots.some((root) => root.pid === 8000 || root.pid === 9000)).toBe(false);
  expect(inventory.roots.some((root) => root.id === 'terminal:exited')).toBe(false);
  expect(inventory.workspaces.map((workspace) => workspace.workspaceName)).toEqual([
    'main',
    'Feature',
  ]);
});
