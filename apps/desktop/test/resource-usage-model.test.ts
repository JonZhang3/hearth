import { describe, expect, test } from 'bun:test';
import {
  formatResourceCpu,
  formatResourceMemory,
  resourceProcessTree,
  resourceProjects,
  applicationResourceGroups,
  totalResourceUsage,
} from '../src/renderer/features/resources/resource-usage-model';
import type { ResourceProcess, ResourceSource, WorkspaceResourceUsage } from '@hearth/contracts';

const row = (pid: number, parentPid: number, cpu: number | null): ResourceProcess => ({
  id: String(pid),
  pid,
  parentPid,
  cpu,
  memory: 1024,
  name: 'node',
});
describe('Resource usage presentation', () => {
  test('omits empty projects, empty workspaces and registrations with no local processes', () => {
    const source: ResourceSource = {
      id: 'terminal',
      kind: 'terminal',
      label: '',
      state: 'ready',
      cpu: 0,
      memory: 1024,
      processes: [row(1, 0, 0)],
    };
    const workspace = (
      id: string,
      projectId: string,
      sources: ResourceSource[],
    ): WorkspaceResourceUsage => ({
      workspaceId: id,
      workspaceName: id,
      projectId,
      projectName: projectId,
      cpu: 0,
      memory: 0,
      sources,
    });
    const unavailable = { ...source, id: 'missing', processes: [], state: 'unavailable' as const };
    const projects = resourceProjects([
      workspace('empty', 'empty-project', []),
      workspace('remote', 'remote-project', [{ ...unavailable, state: 'unsupported' }]),
      workspace('empty-sibling', 'active-project', [unavailable]),
      workspace('active', 'active-project', [source, unavailable]),
    ]);
    expect(projects.map(([id]) => id)).toEqual(['active-project']);
    expect(projects[0]![1].workspaces.map((entry) => entry.workspaceId)).toEqual(['active']);
    expect(projects[0]![1].workspaces[0]!.sources).toEqual([source]);
  });

  test('retains measured CPU when one application service is unavailable', () => {
    const source = (kind: ResourceSource['kind'], cpu: number | null): ResourceSource => ({
      id: kind,
      kind,
      label: '',
      state: 'ready',
      cpu,
      memory: 1024,
      processes: [],
    });
    const groups = applicationResourceGroups([
      source('main', 2),
      source('renderer', 3),
      source('runtime', 1),
      source('service', null),
    ]);
    expect(groups.map((entry) => entry.kind)).toEqual(['main', 'renderer', 'other']);
    expect(groups[2]).toMatchObject({ cpu: 1, memory: 2048 });
    expect(totalResourceUsage(groups)).toEqual({ cpu: 6, memory: 4096 });
  });
  test('distinguishes partial idle CPU from entirely unavailable CPU across empty categories', () => {
    const unavailable: ResourceSource = {
      id: 'runtime',
      kind: 'runtime',
      label: '',
      state: 'unavailable',
      cpu: null,
      memory: null,
      processes: [],
    };
    expect(totalResourceUsage(applicationResourceGroups([unavailable])).cpu).toBeNull();
    expect(totalResourceUsage([]).cpu).toBeNull();
    expect(totalResourceUsage([{ cpu: 0, memory: 1024 }, unavailable])).toEqual({
      cpu: 0,
      memory: null,
    });
  });
  test('distinguishes unknown from idle and permits multicore CPU values', () => {
    expect(formatResourceCpu(null)).toBe('—');
    expect(formatResourceCpu(0)).toBe('0.0%');
    expect(formatResourceCpu(220.25)).toBe('220.3%');
    expect(formatResourceMemory(undefined)).toBe('—');
    expect(formatResourceMemory(1048576)).toBe('1.0 MiB');
  });
  test('preserves tree structure and stable PID order as CPU measurements change', () => {
    const result = resourceProcessTree([
      row(1, 0, 0),
      row(4, 1, 10),
      row(3, 1, 10),
      row(5, 3, 100),
      row(2, 0, null),
    ]);
    expect(result.map(({ process }) => process.pid)).toEqual([1, 3, 5, 4, 2]);
    expect(result.map(({ depth }) => depth)).toEqual([0, 1, 2, 1, 0]);
    expect(
      resourceProcessTree(
        result.map(({ process }) => ({ ...process, cpu: 100 - process.pid })),
      ).map(({ process }) => process.pid),
    ).toEqual([1, 3, 5, 4, 2]);
  });
  test('handles cycles and orphaned children without losing rows or looping', () => {
    expect(resourceProcessTree([row(1, 2, 0), row(2, 1, 1), row(3, 99, 2)])).toHaveLength(3);
  });
});
