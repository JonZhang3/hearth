import type { ResourceSource, ResourceUsage, WorkspaceResourceUsage } from '@hearth/contracts';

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
