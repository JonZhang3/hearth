import type {
  ApplicationResourceProcess,
  ResourceProcess,
  ResourceSource,
  ResourceUsage,
  ResourceUsageSnapshot,
  WorkspaceResourceUsage,
} from '@hearth/contracts';
import { readProcessSamples, type ProcessSample } from './resource-process-sampler.ts';

export interface ResourceSourceRoot {
  /** Unique for this registration, even if its PID is later reused. */
  id: string;
  kind: ResourceSource['kind'];
  label: string;
  workspaceId?: string;
  pid?: number;
  unsupported?: boolean;
}

export interface ResourceInventory {
  workspaces: Omit<WorkspaceResourceUsage, 'sources' | 'cpu' | 'memory'>[];
  roots: ResourceSourceRoot[];
}

interface MonitorOptions {
  runtimeInstanceId: string;
  inventory(): ResourceInventory;
  platform?: NodeJS.Platform;
  read?: (signal: AbortSignal) => Promise<ProcessSample[]>;
  now?: () => number;
  monotonicNow?: () => number;
}

/** Partial CPU samples remain useful; without any measured CPU, the aggregate stays unknown. */
export function sumResourceUsage(values: readonly ResourceUsage[]): ResourceUsage {
  return {
    cpu: values.some((value) => value.cpu !== null)
      ? values.reduce((sum, value) => sum + (value.cpu ?? 0), 0)
      : null,
    memory: values.some((value) => value.memory === null)
      ? null
      : values.reduce((sum, value) => sum + value.memory!, 0),
  };
}

function identity(row: ProcessSample): string {
  return `${row.pid}:${row.startedAt}`;
}

/** Read-only, demand-driven sampler. Sampling never changes business-process lifetimes. */
export class ResourceMonitor {
  private readonly platform: NodeJS.Platform;
  private readonly now: () => number;
  private readonly monotonicNow: () => number;
  private readonly controller = new AbortController();
  private inflight?: Promise<ResourceUsageSnapshot>;
  private latest?: ResourceUsageSnapshot;
  private attemptedAt = -Infinity;
  private baseline?: { time: number; wallTime: number; rows: Map<string, ProcessSample> };
  private assignments = new Map<string, ResourceSourceRoot>();
  private rootIdentities = new Map<string, string>();
  private readonly options: MonitorOptions;

  constructor(options: MonitorOptions) {
    this.options = options;
    this.platform = options.platform ?? process.platform;
    this.now = options.now ?? Date.now;
    this.monotonicNow = options.monotonicNow ?? (() => performance.now());
  }

  /** Coalesces multiple windows and bounds repeated requests independently of Renderer timers. */
  getSnapshot(
    applicationProcesses: ApplicationResourceProcess[] = [],
  ): Promise<ResourceUsageSnapshot> {
    if (this.controller.signal.aborted)
      return Promise.reject(new Error('Resource monitor is closed.'));
    if (this.inflight) return this.inflight;
    if (this.latest && this.monotonicNow() - this.attemptedAt < 1_000)
      return Promise.resolve(this.latest);
    this.attemptedAt = this.monotonicNow();
    this.inflight = this.collect(applicationProcesses).finally(() => {
      this.inflight = undefined;
    });
    return this.inflight;
  }

  /** Cancels only the sampling subprocess and releases ephemeral attribution state. */
  async close(): Promise<void> {
    this.controller.abort();
    await this.inflight?.catch(() => undefined);
    this.latest = undefined;
    this.baseline = undefined;
    this.assignments.clear();
    this.rootIdentities.clear();
  }

  private empty(status: ResourceUsageSnapshot['status']): ResourceUsageSnapshot {
    return {
      runtimeInstanceId: this.options.runtimeInstanceId,
      platform: this.platform,
      memoryMetric: this.platform === 'win32' ? 'working-set' : 'rss',
      status,
      collectedAt: null,
      workspaces: [],
      shared: [],
    };
  }

  private async collect(
    applicationProcesses: ApplicationResourceProcess[],
  ): Promise<ResourceUsageSnapshot> {
    if (!['darwin', 'linux', 'win32'].includes(this.platform)) {
      return (this.latest = this.empty('unsupported'));
    }
    try {
      const samples = await (this.options.read?.(this.controller.signal) ??
        readProcessSamples(this.platform, this.controller.signal));
      if (this.controller.signal.aborted) throw new Error('Resource monitor is closed.');
      if (!samples.length) throw new Error('No process samples.');
      // Resolve owners after the await so exited registrations cannot claim a reused PID.
      const inventory = this.options.inventory();
      const applicationByPid = new Map(applicationProcesses.map((entry) => [entry.pid, entry]));
      const sampledPids = new Set(samples.map((row) => row.pid));
      const ownedPids = new Set(inventory.roots.map((root) => root.pid));
      const applicationRoots: ResourceSourceRoot[] = [];
      for (const entry of applicationByPid.values()) {
        if (!ownedPids.has(entry.pid)) {
          applicationRoots.push({
            id: `application:${entry.pid}:${entry.creationTime}`,
            pid: entry.pid,
            kind: entry.category,
            label: entry.name,
          });
        }
      }
      const collectedAt = this.now();
      const time = this.monotonicNow();
      const elapsed = this.baseline ? time - this.baseline.time : 0;
      const wallElapsed = this.baseline ? collectedAt - this.baseline.wallTime : 0;
      const usableBaseline =
        elapsed >= 250 && elapsed <= 15_000 && Math.abs(wallElapsed - elapsed) < 2_000;
      const byPid = new Map(samples.map((row) => [row.pid, row]));
      const children = new Map<number, number[]>();
      for (const row of samples) {
        const siblings = children.get(row.parentPid) ?? [];
        siblings.push(row.pid);
        children.set(row.parentPid, siblings);
      }
      const workspaceIds = new Set(inventory.workspaces.map((workspace) => workspace.workspaceId));
      const roots = [...inventory.roots, ...applicationRoots].filter(
        (root) => !root.workspaceId || workspaceIds.has(root.workspaceId),
      );
      const rootByPid = new Map(
        roots.filter((root) => root.pid !== undefined).map((root) => [root.pid!, root]),
      );
      const groups = new Map<string, { root: ResourceSourceRoot; source: ResourceSource }>();
      const assignments = new Map<string, ResourceSourceRoot>();
      const claimed = new Set<number>();
      const activeRoots = new Set(roots.map((root) => root.id));
      for (const id of this.rootIdentities.keys())
        if (!activeRoots.has(id)) this.rootIdentities.delete(id);

      const group = (root: ResourceSourceRoot) => {
        let value = groups.get(root.id);
        if (!value) {
          value = {
            root,
            source: {
              id: root.id,
              kind: root.kind,
              label: root.label,
              state: root.unsupported ? 'unsupported' : 'unavailable',
              processes: [],
              cpu: null,
              memory: null,
            },
          };
          groups.set(root.id, value);
        }
        return value.source;
      };
      const add = (row: ProcessSample, root: ResourceSourceRoot) => {
        claimed.add(row.pid);
        if (root.unsupported) return;
        const key = identity(row);
        const previous = usableBaseline ? this.baseline?.rows.get(key) : undefined;
        const application = applicationByPid.get(row.pid);
        const cpu = application
          ? application.cpu
          : previous?.cpuMs != null && row.cpuMs != null && row.cpuMs >= previous.cpuMs
            ? ((row.cpuMs - previous.cpuMs) / elapsed) * 100
            : null;
        const entry: ResourceProcess = {
          id: key,
          pid: row.pid,
          parentPid: row.parentPid,
          name: row.name,
          cpu,
          memory:
            row.memory != null && row.memory > 0 ? row.memory : (application?.memory ?? row.memory),
        };
        group(root).processes.push(entry);
        assignments.set(key, root);
      };
      const walk = (pid: number, owner: ResourceSourceRoot) => {
        const queue = [{ pid, owner }];
        const seen = new Set<number>();
        while (queue.length) {
          const { pid: current, owner: inherited } = queue.pop()!;
          if (seen.has(current)) continue;
          seen.add(current);
          const explicit = rootByPid.get(current);
          if (explicit && explicit.id !== inherited.id) continue;
          const row = byPid.get(current);
          if (!row || claimed.has(current)) continue;
          // A previously observed detached child keeps its owner, including its new descendants.
          const retained = this.assignments.get(identity(row));
          const priority = (root: ResourceSourceRoot) =>
            root.workspaceId ? 2 : root.kind === 'runtime' ? 0 : 1;
          const effective =
            !explicit &&
            retained &&
            priority(retained) >= priority(inherited) &&
            (!retained.workspaceId || workspaceIds.has(retained.workspaceId))
              ? retained
              : inherited;
          add(row, effective);
          for (const child of children.get(current) ?? [])
            queue.push({ pid: child, owner: effective });
        }
      };

      for (const root of roots) {
        group(root);
        if (root.pid === undefined) continue;
        const row = byPid.get(root.pid);
        if (!row) continue;
        const key = identity(row);
        const pinned = this.rootIdentities.get(root.id);
        if (pinned && pinned !== key) continue;
        this.rootIdentities.set(root.id, key);
        walk(root.pid, root);
      }
      for (const row of samples) {
        const retained = this.assignments.get(identity(row));
        if (
          retained &&
          !claimed.has(row.pid) &&
          !rootByPid.has(row.pid) &&
          (!retained.workspaceId || workspaceIds.has(retained.workspaceId))
        ) {
          walk(row.pid, retained);
        }
      }

      const workspaces = inventory.workspaces.map((workspace) => ({
        ...workspace,
        sources: [] as ResourceSource[],
        cpu: 0 as number | null,
        memory: 0 as number | null,
      }));
      const workspaceMap = new Map(
        workspaces.map((workspace) => [workspace.workspaceId, workspace]),
      );
      const shared: ResourceSource[] = [];
      for (const { root, source } of groups.values()) {
        if (source.processes.length) {
          Object.assign(source, sumResourceUsage(source.processes), { state: 'ready' });
        }
        if (root.workspaceId) workspaceMap.get(root.workspaceId)?.sources.push(source);
        else shared.push(source);
      }
      for (const workspace of workspaces) {
        // Remote sessions remain identifiable, but do not contribute to the local footprint.
        Object.assign(
          workspace,
          sumResourceUsage(workspace.sources.filter((source) => source.state !== 'unsupported')),
        );
      }
      // Missing OS rows use the native metric without pinning a synthetic process identity.
      for (const entry of applicationByPid.values()) {
        if (
          sampledPids.has(entry.pid) ||
          roots.some((root) => root.pid === entry.pid && root.workspaceId)
        )
          continue;
        shared.push({
          id: `application:${entry.pid}:${entry.creationTime}`,
          kind: entry.category,
          label: entry.name,
          state: 'ready',
          cpu: entry.cpu,
          memory: entry.memory,
          processes: [
            {
              id: `application:${entry.pid}:${entry.creationTime}`,
              pid: entry.pid,
              parentPid: 0,
              name: entry.name,
              cpu: entry.cpu,
              memory: entry.memory,
            },
          ],
        });
      }
      // Classify individual PIDs, so descendants of Main do not inflate the Main bucket.
      const applicationGroups: ResourceSource[] = applicationProcesses.length
        ? (['main', 'renderer', 'other'] as const).map((kind) => {
            const processes = shared
              .flatMap((source) => source.processes)
              .filter((entry) => (applicationByPid.get(entry.pid)?.category ?? 'other') === kind);
            return {
              id: `application:${kind}`,
              kind,
              label: '',
              state: 'ready',
              processes,
              ...sumResourceUsage(processes),
            };
          })
        : shared;
      this.assignments = assignments;
      this.baseline = {
        time,
        wallTime: collectedAt,
        rows: new Map(samples.map((row) => [identity(row), row])),
      };
      return (this.latest = {
        ...this.empty('ready'),
        collectedAt,
        workspaces,
        shared: applicationGroups,
      });
    } catch {
      this.baseline = undefined;
      return (this.latest =
        this.latest?.collectedAt != null
          ? { ...this.latest, status: 'stale' }
          : this.empty('unavailable'));
    }
  }
}
