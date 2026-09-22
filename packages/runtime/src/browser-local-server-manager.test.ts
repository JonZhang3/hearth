import { describe, expect, test } from 'bun:test';
import type { WorkspaceId } from '@hearth/contracts';
import { mapWithConcurrency, parseListeningProcesses } from './browser-local-server-manager';
import { BrowserLocalServerManager, filterInternalProcesses } from './browser-local-server-manager';

describe('Browser local server discovery', () => {
  test('excludes only Runtime-owned PIDs before probing', () => {
    const listeners = [
      { pid: 10, name: 'opencode', port: 60863 },
      { pid: 11, name: 'opencode', port: 60864 },
    ];
    expect(filterInternalProcesses(listeners, { has: (pid) => pid === 10 })).toEqual([
      listeners[1]!,
    ]);
  });
  test('parses IPv4, IPv6, and wildcard listeners from field-oriented lsof output', () => {
    expect(
      parseListeningProcesses(
        [
          'p100',
          'cnode',
          'nTCP *:5173 (LISTEN)',
          'p101',
          'cbun',
          'nTCP 127.0.0.1:3000 (LISTEN)',
          'p102',
          'cvite',
          'nTCP [::1]:4173 (LISTEN)',
        ].join('\n'),
      ),
    ).toEqual([
      { pid: 100, name: 'node', port: 5173 },
      { pid: 101, name: 'bun', port: 3000 },
      { pid: 102, name: 'vite', port: 4173 },
    ]);
  });

  test('bounds asynchronous probes while preserving result order', async () => {
    let active = 0;
    let maximum = 0;
    const results = await mapWithConcurrency([1, 2, 3, 4, 5], 2, async (value) => {
      active += 1;
      maximum = Math.max(maximum, active);
      await new Promise((resolve) => setTimeout(resolve, 5));
      active -= 1;
      return value * 2;
    });
    expect(maximum).toBe(2);
    expect(results).toEqual([2, 4, 6, 8, 10]);
  });

  test('shares one active scan between concurrent Workspace requests', async () => {
    const workspaceId = 'workspace-browser' as WorkspaceId;
    const manager = new BrowserLocalServerManager({} as never);
    let scans = 0;
    let finish!: () => void;
    const gate = new Promise<void>((resolve) => {
      finish = resolve;
    });
    const expected = [
      {
        host: 'localhost',
        port: 5173,
        url: 'http://localhost:5173/',
        processName: 'node',
        pid: 42,
      },
    ];
    Object.assign(manager, {
      scan: async () => {
        scans += 1;
        await gate;
        return expected;
      },
    });
    const first = manager.list(workspaceId);
    const second = manager.list(workspaceId);
    finish();
    const [left, right] = await Promise.all([first, second]);
    expect(scans).toBe(1);
    expect(left).toBe(right);
  });
});
