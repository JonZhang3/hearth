import { z } from 'zod';

/** CPU is a percentage of one core; memory is resident bytes, not private allocation. */
export const ResourceUsageSchema = z.object({
  cpu: z.number().finite().nonnegative().nullable(),
  memory: z.number().finite().nonnegative().nullable(),
});
export type ResourceUsage = z.infer<typeof ResourceUsageSchema>;

export const ResourceProcessSchema = ResourceUsageSchema.extend({
  id: z.string(),
  pid: z.number().int().positive(),
  parentPid: z.number().int().nonnegative(),
  name: z.string().max(128),
});
export type ResourceProcess = z.infer<typeof ResourceProcessSchema>;

/** Native application metrics supplied by the desktop host, never by the Renderer. */
export const ApplicationResourceProcessSchema = ResourceUsageSchema.extend({
  pid: z.number().int().positive(),
  creationTime: z.number().finite().nonnegative(),
  category: z.enum(['main', 'renderer', 'other']),
  name: z.string().max(128),
});
export type ApplicationResourceProcess = z.infer<typeof ApplicationResourceProcessSchema>;

/** A source is an owned process tree, or an unsupported remote session. */
export const ResourceSourceSchema = ResourceUsageSchema.extend({
  id: z.string(),
  kind: z.enum([
    'terminal',
    'script',
    'agent',
    'chat',
    'service',
    'runtime',
    'main',
    'renderer',
    'other',
  ]),
  label: z.string(),
  state: z.enum(['ready', 'unavailable', 'unsupported']),
  processes: z.array(ResourceProcessSchema),
});
export type ResourceSource = z.infer<typeof ResourceSourceSchema>;

export const WorkspaceResourceUsageSchema = ResourceUsageSchema.extend({
  workspaceId: z.string(),
  workspaceName: z.string(),
  projectId: z.string(),
  projectName: z.string(),
  sources: z.array(ResourceSourceSchema),
});
export type WorkspaceResourceUsage = z.infer<typeof WorkspaceResourceUsageSchema>;

/** Ephemeral, transport-neutral snapshot. Failed sweeps preserve collectedAt and last good data. */
export const ResourceUsageSnapshotSchema = z.object({
  runtimeInstanceId: z.string(),
  platform: z.string(),
  memoryMetric: z.enum(['rss', 'working-set']),
  status: z.enum(['ready', 'stale', 'unavailable', 'unsupported']),
  collectedAt: z.number().nullable(),
  workspaces: z.array(WorkspaceResourceUsageSchema),
  shared: z.array(ResourceSourceSchema),
});
export type ResourceUsageSnapshot = z.infer<typeof ResourceUsageSnapshotSchema>;

/** Batch termination reports only the sessions and surfaces targeted when the operation began. */
export const ResourceTerminateResultSchema = z.object({
  sessions: z.array(z.object({ sessionId: z.string(), state: z.enum(['exited', 'closing']) })),
  closedTabs: z.array(z.object({ workspaceId: z.string(), tabId: z.string() })),
  remainingTabs: z.number().int().nonnegative(),
});
export type ResourceTerminateResult = z.infer<typeof ResourceTerminateResultSchema>;
export const ResourceRestartResultSchema = z.object({ runtimeInstanceId: z.string() });
export type ResourceRestartResult = z.infer<typeof ResourceRestartResultSchema>;
