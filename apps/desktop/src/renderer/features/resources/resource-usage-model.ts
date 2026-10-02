import type {
  ResourceProcess,
  ResourceSource,
  ResourceUsage,
  WorkspaceResourceUsage,
} from '@hearth/contracts';

/** Empty registrations and unsupported remote sessions have no locally measured processes. */
export function resourceProjects(workspaces: WorkspaceResourceUsage[]) {
  const projects = new Map<string, { name: string; workspaces: WorkspaceResourceUsage[] }>();
  for (const workspace of workspaces) {
    const sources = workspace.sources.filter((source) => source.processes.length > 0);
    if (!sources.length) continue;
    const project = projects.get(workspace.projectId) ?? {
      name: workspace.projectName,
      workspaces: [],
    };
    project.workspaces.push({ ...workspace, sources });
    projects.set(workspace.projectId, project);
  }
  return [...projects.entries()];
}

/** Empty groups must not turn an entirely unavailable CPU sample into a measured zero. */
export function totalResourceUsage(values: ResourceUsage[]): ResourceUsage {
  return {
    cpu: values.some((value) => value.cpu !== null)
      ? values.reduce((sum, value) => sum + (value.cpu ?? 0), 0)
      : null,
    memory: values.some((value) => value.memory === null)
      ? null
      : values.reduce((sum, value) => sum + value.memory!, 0),
  };
}

export function applicationResourceGroups(sources: ResourceSource[]) {
  return (['main', 'renderer', 'other'] as const).map((kind) => {
    const members = sources.filter(
      (source) =>
        (source.kind === 'main' || source.kind === 'renderer' ? source.kind : 'other') === kind,
    );
    return { kind, ...totalResourceUsage(members) };
  });
}

export function formatResourceCpu(cpu: number | null | undefined): string {
  return cpu == null ? '—' : `${cpu.toFixed(1)}%`;
}

export function formatResourceMemory(bytes: number | null | undefined): string {
  if (bytes == null) return '—';
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(0)} KiB`;
  if (bytes < 1024 ** 3) return `${(bytes / 1024 ** 2).toFixed(1)} MiB`;
  return `${(bytes / 1024 ** 3).toFixed(2)} GiB`;
}

/** Preserves the process tree with stable PID order as resource measurements change. */
export function resourceProcessTree(
  processes: ResourceProcess[],
): { process: ResourceProcess; depth: number }[] {
  const pids = new Set(processes.map((process) => process.pid));
  const children = new Map<number, ResourceProcess[]>();
  for (const process of processes) {
    const parent = pids.has(process.parentPid) ? process.parentPid : 0;
    const siblings = children.get(parent) ?? [];
    siblings.push(process);
    children.set(parent, siblings);
  }
  const compare = (a: ResourceProcess, b: ResourceProcess) => a.pid - b.pid;
  const result: { process: ResourceProcess; depth: number }[] = [];
  const visited = new Set<number>();
  const append = (root: ResourceProcess) => {
    const stack = [{ process: root, depth: 0 }];
    while (stack.length) {
      const item = stack.pop()!;
      if (visited.has(item.process.pid)) continue;
      visited.add(item.process.pid);
      result.push(item);
      for (const child of (children.get(item.process.pid) ?? []).toSorted(compare).reverse()) {
        stack.push({ process: child, depth: item.depth + 1 });
      }
    }
  };
  for (const root of (children.get(0) ?? []).toSorted(compare)) append(root);
  // A corrupt or racing parent chain cannot hide the remaining processes.
  for (const process of processes.toSorted(compare)) if (!visited.has(process.pid)) append(process);
  return result;
}
