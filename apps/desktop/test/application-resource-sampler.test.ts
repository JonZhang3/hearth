import { describe, expect, test } from 'bun:test';
import type { ProcessMetric } from 'electron';
import { createApplicationResourceSampler } from '../src/main/application-resource-sampler';
import { ApplicationResourceProcessSchema } from '@hearth/contracts';

const metric = (pid: number, type: string, cpu = 2, memory = 100): ProcessMetric => ({
  pid,
  type,
  creationTime: 1000,
  cpu: { percentCPUUsage: cpu, idleWakeupsPerSecond: 0 },
  memory: { workingSetSize: memory, peakWorkingSetSize: memory },
});

describe('Application resource sampler', () => {
  test('classifies native process types and converts KiB to bytes', () => {
    const sample = createApplicationResourceSampler(() => [
      metric(1, 'Browser'),
      metric(2, 'Tab'),
      metric(3, 'renderer'),
      metric(4, 'GPU'),
      metric(5, 'Utility'),
      metric(6, 'Unknown', NaN, -1),
    ]);
    const rows = sample();
    expect(rows.map((row) => row.category)).toEqual([
      'main',
      'renderer',
      'renderer',
      'other',
      'other',
      'other',
    ]);
    expect(rows[0]).toMatchObject({ cpu: 2, memory: 102400 });
    expect(rows[5]).toMatchObject({ cpu: null, memory: null });
    expect(rows.every((row) => ApplicationResourceProcessSchema.safeParse(row).success)).toBe(true);
  });

  test('coalesces multiple windows without resetting the native CPU interval', () => {
    let time = 0;
    let calls = 0;
    const sample = createApplicationResourceSampler(
      () => {
        calls++;
        return [metric(1, 'Browser')];
      },
      () => time,
    );
    const first = sample();
    time = 500;
    expect(sample()).toBe(first);
    expect(calls).toBe(1);
    time = 1000;
    expect(sample()).not.toBe(first);
    expect(calls).toBe(2);
  });
});
