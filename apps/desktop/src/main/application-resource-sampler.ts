import type { ApplicationResourceProcess } from '@hearth/contracts';
import type { ProcessMetric } from 'electron';

const measurement = (value: number | undefined): number | null =>
  value !== undefined && Number.isFinite(value) && value >= 0 ? value : null;

/** Shares the Electron CPU sampling interval across windows and repeated IPC requests. */
export function createApplicationResourceSampler(
  read: () => ProcessMetric[],
  now = () => performance.now(),
): () => ApplicationResourceProcess[] {
  let sampledAt = -Infinity;
  let latest: ApplicationResourceProcess[] = [];
  return () => {
    const time = now();
    if (time - sampledAt < 1_000) return latest;
    latest = read().map((entry) => {
      const type = entry.type.toLowerCase();
      const memory = measurement(entry.memory?.workingSetSize);
      return {
        pid: entry.pid,
        creationTime: entry.creationTime,
        category:
          type === 'browser'
            ? 'main'
            : type === 'tab' || type === 'renderer'
              ? 'renderer'
              : 'other',
        name: (entry.name || entry.type).slice(0, 128),
        cpu: measurement(entry.cpu?.percentCPUUsage),
        memory: memory === null ? null : memory * 1024,
      };
    });
    sampledAt = time;
    return latest;
  };
}
