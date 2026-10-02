import { describe, expect, test } from 'bun:test';
import { ResourceUsageSnapshotSchema, type ApplicationResourceProcess } from '@hearth/contracts';
import {
  ResourceMonitor,
  sumResourceUsage,
  type ResourceInventory,
  type ResourceSourceRoot,
} from './resource-monitor.ts';
import type { ProcessSample } from './resource-process-sampler.ts';

function row(pid: number, parentPid: number, cpuMs = 0, startedAt = 'start'): ProcessSample {
  return { pid, parentPid, cpuMs, startedAt, memory: 1024, name: `process-${pid}` };
}
const workspace = (workspaceId: string) => ({
  workspaceId,
  workspaceName: workspaceId,
  projectId: 'project',
  projectName: 'Project',
});
const root = (id: string, pid: number, workspaceId?: string): ResourceSourceRoot => ({
  id,
  pid,
  workspaceId,
  kind: workspaceId ? 'terminal' : 'runtime',
  label: id,
});

function fixture() {
  let time = 1_000;
  let wallTime = 1_000;
  let rows = [row(1, 0), row(2, 1), row(3, 2), row(4, 1)];
  let fail = false;
  let calls = 0;
  const inventory: ResourceInventory = {
    workspaces: [workspace('a'), workspace('b')],
    roots: [root('a-root', 2, 'a'), root('b-root', 4, 'b'), root('runtime', 1)],
  };
  const monitor = new ResourceMonitor({
    runtimeInstanceId: 'runtime-1',
    platform: 'linux',
    inventory: () => inventory,
    now: () => wallTime,
    monotonicNow: () => time,
    read: async () => {
      calls++;
      if (fail) throw new Error('permission denied');
      return rows;
    },
  });
  return {
    monitor,
    inventory,
    setRows: (value: ProcessSample[]) => {
      rows = value;
    },
    fail: () => {
      fail = true;
    },
    recover: () => {
      fail = false;
    },
    calls: () => calls,
    advance: (ms = 2_000, wallMs = ms) => {
      time += ms;
      wallTime += wallMs;
    },
  };
}

describe('Resource monitor', () => {
  test('new descendants do not hide measured CPU and become measurable on the next sweep', async () => {
    const f = fixture();
    await f.monitor.getSnapshot();
    f.advance();
    f.setRows([row(1, 0, 40), row(2, 1, 1000), row(3, 2, 0), row(4, 1, 0), row(5, 2, 200)]);
    const snapshot = await f.monitor.getSnapshot();
    const active = snapshot.workspaces[0]!;
    expect(active.sources[0]!.processes.find((entry) => entry.pid === 5)!.cpu).toBeNull();
    expect(active.sources[0]!.cpu).toBe(50);
    expect(active.cpu).toBe(50);
    expect(active.memory).toBe(3 * 1024);
    f.advance();
    f.setRows([row(1, 0, 80), row(2, 1, 2000), row(3, 2, 0), row(4, 1, 0), row(5, 2, 600)]);
    expect((await f.monitor.getSnapshot()).workspaces[0]!.cpu).toBe(70);
  });

  test('empty workspaces and application categories preserve entirely unknown CPU', async () => {
    const f = fixture();
    f.inventory.workspaces.push(workspace('empty'));
    const snapshot = await f.monitor.getSnapshot([
      { pid: 1, creationTime: 1, category: 'other', name: 'Runtime', cpu: null, memory: 1024 },
    ]);
    expect(snapshot.workspaces.every((entry) => entry.cpu === null)).toBe(true);
    expect(snapshot.shared.every((entry) => entry.cpu === null)).toBe(true);
    f.advance();
    const idle = await f.monitor.getSnapshot();
    expect(idle.workspaces[0]!.cpu).toBe(0);
    expect(idle.workspaces[2]!.cpu).toBeNull();
  });

  test('includes native application buckets, prefers host RSS and excludes workspace descendants', async () => {
    const f = fixture();
    const application: ApplicationResourceProcess[] = [
      { pid: 100, creationTime: 1, category: 'main', name: 'Main', cpu: 2, memory: 9999 },
      { pid: 101, creationTime: 1, category: 'renderer', name: 'Tab', cpu: 3, memory: 9999 },
      { pid: 102, creationTime: 1, category: 'other', name: 'GPU', cpu: 4, memory: 9999 },
      { pid: 1, creationTime: 1, category: 'other', name: 'Runtime', cpu: 5, memory: 9999 },
    ];
    const rows = [
      row(100, 0),
      row(101, 100),
      row(1, 100),
      row(2, 1),
      row(3, 2),
      row(4, 1),
      row(10, 1),
      row(11, 100),
    ];
    f.inventory.roots.push({ id: 'service', pid: 10, kind: 'service', label: 'Shared provider' });
    f.setRows(rows);
    await f.monitor.getSnapshot(application);
    f.advance();
    const snapshot = await f.monitor.getSnapshot(application);
    expect(snapshot.shared.map((group) => group.kind)).toEqual(['main', 'renderer', 'other']);
    expect(snapshot.shared[0]).toMatchObject({ cpu: 2, memory: 1024 });
    expect(snapshot.shared[1]).toMatchObject({ cpu: 3, memory: 1024 });
    expect(snapshot.shared[2]).toMatchObject({ cpu: 9, memory: 3 * 1024 + 9999 });
    expect(snapshot.shared[2]!.processes.map((entry) => entry.pid).sort((a, b) => a - b)).toEqual([
      1, 10, 11, 102,
    ]);
    const pids = [
      ...snapshot.shared,
      ...snapshot.workspaces.flatMap((entry) => entry.sources),
    ].flatMap((entry) => entry.processes.map((process) => process.pid));
    expect(new Set(pids).size).toBe(pids.length);
    expect(pids).toHaveLength(9);
    expect(ResourceUsageSnapshotSchema.safeParse(snapshot).success).toBe(true);
    // Returning OS rows must replace fallback memory instead of being rejected as PID reuse.
    f.advance();
    f.setRows([...rows, row(102, 100)]);
    expect((await f.monitor.getSnapshot(application)).shared[2]!.memory).toBe(4 * 1024);
    f.advance();
    f.fail();
    const stale = await f.monitor.getSnapshot(application);
    expect(stale.status).toBe('stale');
    expect(stale.shared[2]!.memory).toBe(4 * 1024);
  });

  test('attributes trees without double-counting Runtime and computes single-core delta CPU', async () => {
    const f = fixture();
    const first = await f.monitor.getSnapshot();
    expect(first.workspaces[0]!.cpu).toBeNull();
    expect(first.workspaces[0]!.memory).toBe(2048);
    expect(first.shared[0]!.processes.map((process) => process.pid)).toEqual([1]);
    f.advance();
    f.setRows([row(1, 0, 20), row(2, 1, 100), row(3, 2, 3000), row(4, 1, 0)]);
    const next = await f.monitor.getSnapshot();
    expect(next.workspaces[0]!.cpu).toBe(155);
    expect(next.workspaces[1]!.cpu).toBe(0);
    expect(ResourceUsageSnapshotSchema.safeParse(next).success).toBe(true);
  });

  test('deduplicates overlapping roots even when the Runtime root is listed first', async () => {
    const f = fixture();
    f.inventory.roots.reverse();
    f.inventory.roots.push(root('nested', 3, 'b'));
    const snapshot = await f.monitor.getSnapshot();
    expect(snapshot.workspaces.map((workspace) => workspace.memory)).toEqual([1024, 2048]);
    expect(snapshot.shared[0]!.memory).toBe(1024);
  });

  test('keeps detached descendants and their new children until exit, then forgets PID reuse', async () => {
    const f = fixture();
    await f.monitor.getSnapshot();
    f.advance();
    f.inventory.roots = f.inventory.roots.filter((root) => root.id !== 'a-root');
    f.setRows([row(1, 0), row(3, 1), row(4, 1), row(5, 3)]);
    let snapshot = await f.monitor.getSnapshot();
    expect(
      snapshot.workspaces[0]!.sources[0]!.processes.map((process) => process.pid).sort(),
    ).toEqual([3, 5]);
    f.advance();
    f.setRows([row(1, 0), row(3, 0, 0, 'reused'), row(4, 1)]);
    snapshot = await f.monitor.getSnapshot();
    expect(snapshot.workspaces[0]!.sources).toEqual([]);
  });

  test('does not let a reused registered root claim unrelated descendants', async () => {
    const f = fixture();
    await f.monitor.getSnapshot();
    f.advance();
    f.setRows([row(1, 0), row(2, 1, 6000, 'reused'), row(6, 2)]);
    const snapshot = await f.monitor.getSnapshot();
    expect(snapshot.workspaces[0]!.sources[0]!.state).toBe('unavailable');
    expect(snapshot.shared[0]!.processes.map((process) => process.pid)).toEqual([1]);
  });

  test('promotes previously unattributed descendants to an explicitly registered session', async () => {
    const f = fixture();
    f.inventory.roots = [root('runtime', 1)];
    await f.monitor.getSnapshot();
    f.advance();
    f.inventory.roots.unshift(root('chat', 2, 'a'));
    expect((await f.monitor.getSnapshot()).workspaces[0]!.memory).toBe(2048);
  });

  test('does not expose SSH or WSL bridge subtrees as local resource usage', async () => {
    const f = fixture();
    f.inventory.roots[0]!.unsupported = true;
    const snapshot = await f.monitor.getSnapshot();
    expect(snapshot.workspaces[0]!.sources[0]!.state).toBe('unsupported');
    expect(snapshot.workspaces[0]!.memory).toBe(0);
    expect(snapshot.shared[0]!.processes.map((process) => process.pid)).toEqual([1]);
  });

  test('remote-only and mixed workspaces do not invalidate the local status total', async () => {
    const f = fixture();
    f.inventory.roots[1]!.unsupported = true;
    f.inventory.roots.push({ ...root('wsl', 5, 'a'), unsupported: true });
    f.setRows([row(1, 0), row(2, 1), row(3, 2), row(4, 1), row(5, 1)]);
    const snapshot = await f.monitor.getSnapshot([
      { pid: 1, creationTime: 1, category: 'other', name: 'Runtime', cpu: 2, memory: 1024 },
    ]);
    expect(snapshot.workspaces.map((entry) => entry.memory)).toEqual([2048, 0]);
    expect(
      snapshot.workspaces
        .flatMap((entry) => entry.sources)
        .filter((source) => source.state === 'unsupported'),
    ).toHaveLength(2);
    expect(sumResourceUsage([...snapshot.workspaces, ...snapshot.shared])).toEqual({
      cpu: 2,
      memory: 3072,
    });
    expect(snapshot.status).toBe('ready');
  });

  test('unavailable local sources still report unknown memory', async () => {
    const f = fixture();
    f.inventory.roots.push(root('missing-local', 999, 'a'));
    expect((await f.monitor.getSnapshot()).workspaces[0]!.memory).toBeNull();
  });

  test('coalesces concurrent callers and caches immediate repeats', async () => {
    const f = fixture();
    const [a, b] = await Promise.all([f.monitor.getSnapshot(), f.monitor.getSnapshot()]);
    expect(a).toBe(b);
    await f.monitor.getSnapshot();
    expect(f.calls()).toBe(1);
    f.advance();
    await f.monitor.getSnapshot();
    expect(f.calls()).toBe(2);
  });

  test('retains the last successful sample on failure and resets the CPU baseline on recovery', async () => {
    const f = fixture();
    const original = await f.monitor.getSnapshot();
    f.advance();
    f.fail();
    const stale = await f.monitor.getSnapshot();
    expect(stale.status).toBe('stale');
    expect(stale.collectedAt).toBe(original.collectedAt);
    expect(stale.workspaces).toEqual(original.workspaces);
    f.advance();
    f.recover();
    expect((await f.monitor.getSnapshot()).workspaces[0]!.cpu).toBeNull();
  });

  test('first failure and unsupported platforms do not claim zero usage', async () => {
    const f = fixture();
    f.fail();
    expect((await f.monitor.getSnapshot()).status).toBe('unavailable');
    const monitor = new ResourceMonitor({
      platform: 'aix',
      runtimeInstanceId: 'id',
      inventory: () => {
        throw new Error('must not read');
      },
    });
    expect((await monitor.getSnapshot()).status).toBe('unsupported');
  });

  test('resets CPU after suspend and counter resets', async () => {
    const f = fixture();
    f.setRows([row(2, 1, 6000)]);
    await f.monitor.getSnapshot();
    f.advance();
    f.setRows([row(2, 1, 5)]);
    expect((await f.monitor.getSnapshot()).workspaces[0]!.cpu).toBeNull();
    f.advance(2000, 60_000);
    expect((await f.monitor.getSnapshot()).workspaces[0]!.cpu).toBeNull();
  });

  test('removing a workspace drops retained attribution', async () => {
    const f = fixture();
    await f.monitor.getSnapshot();
    f.advance();
    f.inventory.workspaces = [workspace('b')];
    const snapshot = await f.monitor.getSnapshot();
    expect(snapshot.workspaces).toHaveLength(1);
    expect(snapshot.workspaces[0]!.workspaceId).toBe('b');
  });

  test('close cancels only the sampler and rejects future requests', async () => {
    let signal: AbortSignal | undefined;
    const monitor = new ResourceMonitor({
      runtimeInstanceId: 'id',
      inventory: () => ({ roots: [], workspaces: [] }),
      read: (value) => {
        signal = value;
        return new Promise((_, reject) =>
          value.addEventListener('abort', () => reject(new Error('aborted'))),
        );
      },
    });
    const pending = monitor.getSnapshot();
    await monitor.close();
    await pending;
    expect(signal?.aborted).toBe(true);
    await expect(monitor.getSnapshot()).rejects.toThrow('closed');
  });
});
