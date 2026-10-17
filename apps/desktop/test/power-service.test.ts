import { describe, expect, test } from 'bun:test';
import { PowerService, type SleepBlocker } from '../src/main/power-service';
import { DEFAULT_POWER_PREFERENCES } from '../src/main/power-preferences';

function fixture(persist = (_value: unknown) => {}) {
  const active = new Set<number>();
  const starts: string[] = [];
  let sequence = 0;
  const blocker: SleepBlocker = {
    start(type) {
      starts.push(type);
      active.add(++sequence);
      return sequence;
    },
    stop(id) {
      active.delete(id);
    },
    isStarted(id) {
      return active.has(id);
    },
  };
  const service = new PowerService({ ...DEFAULT_POWER_PREFERENCES }, blocker, persist, 'darwin');
  return { service, blocker, starts, active };
}

describe('device power policy', () => {
  test('defaults off, applies mid-task changes, and retains one blocker across concurrent tasks', () => {
    const { service, starts, active } = fixture();
    service.setWorkingCount(2);
    expect(starts).toEqual([]);
    service.update({ preventSleep: true });
    expect(starts).toEqual(['prevent-app-suspension']);
    service.setWorkingCount(1);
    expect(active.size).toBe(1);
    expect(starts.length).toBe(1);
    service.setWorkingCount(0);
    expect(active.size).toBe(0);
    expect(service.getStatus().sleep.state).toBe('waiting');
    service.dispose();
  });
  test('save failure preserves the previous preferences and effective assertion', () => {
    const { service, active } = fixture(() => {
      throw new Error('disk full');
    });
    service.setWorkingCount(1);
    expect(() => service.update({ preventSleep: true })).toThrow('disk full');
    expect(service.getStatus().preferences.preventSleep).toBe(false);
    expect(active.size).toBe(0);
    service.dispose();
  });
  test('retains the ID when release fails and reconciles it on retry', () => {
    const { service, blocker, active, starts } = fixture();
    service.update({ preventSleep: true });
    service.setWorkingCount(1);
    const stop = blocker.stop;
    blocker.stop = () => {
      throw new Error('release failed');
    };
    service.update({ preventSleep: false });
    expect(service.getStatus().sleep.error).toBe('release');
    expect(active.size).toBe(1);
    blocker.stop = stop;
    service.reconcile();
    expect(active.size).toBe(0);
    expect(starts.length).toBe(1);
    service.dispose();
  });
  test('resume replaces an invalid assertion without blocking display sleep', () => {
    const { service, starts, active } = fixture();
    service.update({ preventSleep: true });
    service.setWorkingCount(1);
    active.clear();
    service.reconcile();
    expect(starts).toEqual(['prevent-app-suspension', 'prevent-app-suspension']);
    service.dispose();
    expect(active.size).toBe(0);
  });
  test('application errors do not throw or retry on every activity event', () => {
    const { service, blocker } = fixture();
    let attempts = 0;
    blocker.start = () => {
      attempts++;
      throw new Error('unavailable');
    };
    service.update({ preventSleep: true });
    service.setWorkingCount(1);
    service.setWorkingCount(2);
    expect(attempts).toBe(1);
    expect(service.getStatus().sleep.error).toBe('service');
    service.setWorkingCount(0, true);
    expect(service.getStatus().sleep.error).toBe('sync');
    service.dispose();
  });
  test('disabled master retains lid preference and rejects unknown IPC properties', () => {
    const { service } = fixture();
    service.update({ keepAwakeOnLidClose: true });
    expect(service.getStatus().preferences.keepAwakeOnLidClose).toBe(true);
    expect(service.getStatus().lid.state).toBe('unsupported');
    expect(() => service.update({ command: 'invalid' } as never)).toThrow();
    service.dispose();
  });
});
