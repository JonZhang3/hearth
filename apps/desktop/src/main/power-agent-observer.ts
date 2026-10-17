import type {
  AgentNavigationChange,
  AgentNavigationSnapshot,
  RuntimeEventEnvelope,
  WorkspaceAgentSummary,
} from '@hearth/contracts';

interface AgentSource {
  request(
    method: 'workspaceSession.agentSnapshot',
    params: Record<string, never>,
  ): Promise<AgentNavigationSnapshot>;
  subscribe(listener: (event: RuntimeEventEnvelope) => void): () => void;
}
const keyOf = (item: WorkspaceAgentSummary) =>
  item.kind === 'chat' ? `chat:${item.threadId}` : `terminal:${item.workspaceId}:${item.paneId}`;

/** Uses incremental activity updates; snapshots repair startup, invalidation, and lost events. */
export class PowerAgentObserver {
  private generation = 0;
  private disposeSource?: () => void;
  private refreshSource?: () => void;

  constructor(private readonly update: (count: number, failed?: boolean) => void) {}

  connect(source: AgentSource, instanceId: string): void {
    this.disconnect();
    const generation = this.generation;
    let items = new Map<string, WorkspaceAgentSummary>();
    let reading = false;
    let dirty = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let sequence = -1;
    let pending: RuntimeEventEnvelope[] = [];
    let lastCount = -1;
    const report = () => {
      const count = [...items.values()].filter(
        (item) =>
          item.executionLive === true &&
          (item.activity === 'connecting' || item.activity === 'working'),
      ).length;
      if (count !== lastCount) {
        lastCount = count;
        this.update(count);
      }
    };
    const apply = (changes: AgentNavigationChange[]) => {
      for (const change of changes) {
        if (change.operation === 'upsert') {
          const key = keyOf(change.summary);
          if (change.active) items.set(key, change.summary);
          else items.delete(key);
        } else if (change.operation === 'remove') items.delete(change.key);
        else {
          for (const [key, item] of items)
            if (item.workspaceId === change.workspaceId) items.delete(key);
          dirty = true;
        }
      }
    };
    const refresh = async () => {
      dirty = true;
      if (reading || generation !== this.generation) return;
      reading = true;
      if (retry) clearTimeout(retry);
      try {
        do {
          dirty = false;
          pending = [];
          const snapshot = await source.request('workspaceSession.agentSnapshot', {});
          if (generation !== this.generation) return;
          if (snapshot.runtimeInstanceId !== instanceId) throw new Error('Runtime changed');
          items = new Map(snapshot.items.map((item) => [keyOf(item), item]));
          for (const envelope of pending) {
            if (
              envelope.sequence > snapshot.sequence &&
              envelope.event.type === 'agent.navigation.changed'
            )
              apply(envelope.event.changes);
          }
          sequence = Math.max(sequence, snapshot.sequence);
          if (!dirty) report();
        } while (dirty);
      } catch {
        if (generation === this.generation) {
          items.clear();
          lastCount = -1;
          this.update(0, true);
          retry = setTimeout(() => void refresh(), 30_000);
          retry.unref();
        }
      } finally {
        reading = false;
        pending = [];
      }
    };
    const unsubscribe = source.subscribe((envelope) => {
      if (
        generation !== this.generation ||
        envelope.runtimeInstanceId !== instanceId ||
        envelope.sequence <= sequence
      )
        return;
      const gap = sequence >= 0 && envelope.sequence !== sequence + 1;
      sequence = envelope.sequence;
      if (reading) {
        if (envelope.event.type === 'agent.navigation.changed') pending.push(envelope);
        // Bound buffering under a stalled snapshot. A replacement snapshot repairs the overflow.
        if (pending.length > 1024) {
          pending = [];
          dirty = true;
        }
        if (gap) dirty = true;
        return;
      }
      if (envelope.event.type === 'agent.navigation.changed') {
        apply(envelope.event.changes);
        report();
      }
      if (gap || dirty) void refresh();
    });
    this.disposeSource = () => {
      unsubscribe();
      if (retry) clearTimeout(retry);
    };
    this.refreshSource = () => void refresh();
    void refresh();
  }

  refresh(): void {
    this.refreshSource?.();
  }

  disconnect(): void {
    this.generation++;
    this.disposeSource?.();
    this.disposeSource = undefined;
    this.refreshSource = undefined;
    this.update(0);
  }
}
