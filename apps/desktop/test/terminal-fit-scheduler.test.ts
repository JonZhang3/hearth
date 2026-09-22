import { describe, expect, test } from 'bun:test';
import { createStableTerminalFitScheduler } from '../src/renderer/features/terminal/terminal-fit-scheduler';

function createFrameHarness() {
  let nextId = 1;
  const callbacks = new Map<number, () => void>();
  return {
    cancel: (id: number) => callbacks.delete(id),
    flush: () => {
      const current = [...callbacks.values()];
      callbacks.clear();
      for (const callback of current) callback();
    },
    get pendingCount() {
      return callbacks.size;
    },
    request: (callback: () => void) => {
      const id = nextId++;
      callbacks.set(id, callback);
      return id;
    },
  };
}

describe('stable Terminal fit scheduler', () => {
  test('calls frame callbacks without binding the scheduler options as receiver', () => {
    const callbacks = new Map<number, () => void>();
    let nextId = 1;
    const scheduler = createStableTerminalFitScheduler({
      cancelFrame(this: unknown, id: number) {
        expect(this).toBeUndefined();
        callbacks.delete(id);
      },
      canMeasure: Boolean,
      fit: () => true,
      getCurrent: () => ({ cols: 80, rows: 24 }),
      measure: () => ({ cols: 64, rows: 24 }),
      requestFrame(this: unknown, callback: () => void) {
        expect(this).toBeUndefined();
        const id = nextId++;
        callbacks.set(id, callback);
        return id;
      },
    });

    scheduler.request();
    scheduler.cancel();
    expect(callbacks.size).toBe(0);
  });

  test('coalesces repeated requests and fits once after a matching frame', () => {
    const frames = createFrameHarness();
    let fits = 0;
    const scheduler = createStableTerminalFitScheduler({
      cancelFrame: frames.cancel,
      canMeasure: Boolean,
      fit: () => {
        fits += 1;
        return true;
      },
      getCurrent: () => ({ cols: 80, rows: 24 }),
      measure: () => ({ cols: 64, rows: 24 }),
      requestFrame: frames.request,
    });

    scheduler.request();
    scheduler.request();
    expect(frames.pendingCount).toBe(1);
    frames.flush();
    expect(fits).toBe(1);
  });

  test('waits through changing grids and uses the final stable dimensions', () => {
    const frames = createFrameHarness();
    const measured = [
      { cols: 70, rows: 24 },
      { cols: 68, rows: 24 },
      { cols: 64, rows: 24 },
      { cols: 64, rows: 24 },
    ];
    let index = 0;
    let fittedAt = 0;
    const scheduler = createStableTerminalFitScheduler({
      cancelFrame: frames.cancel,
      canMeasure: Boolean,
      fit: () => {
        fittedAt = measured[Math.max(0, index - 1)]?.cols ?? 0;
        return true;
      },
      getCurrent: () => ({ cols: 80, rows: 24 }),
      measure: () => measured[Math.min(index++, measured.length - 1)],
      requestFrame: frames.request,
    });

    scheduler.request();
    frames.flush();
    frames.flush();
    frames.flush();
    expect(fittedAt).toBe(64);
  });

  test('does not fit an unchanged grid', () => {
    const frames = createFrameHarness();
    let fits = 0;
    const scheduler = createStableTerminalFitScheduler({
      cancelFrame: frames.cancel,
      canMeasure: Boolean,
      fit: () => {
        fits += 1;
        return true;
      },
      getCurrent: () => ({ cols: 80, rows: 24 }),
      measure: () => ({ cols: 80, rows: 24 }),
      requestFrame: frames.request,
    });

    scheduler.request();
    frames.flush();
    expect(fits).toBe(0);
  });

  test('fits once at the bounded frame limit when the grid never stabilizes', () => {
    const frames = createFrameHarness();
    let cols = 70;
    let fits = 0;
    const scheduler = createStableTerminalFitScheduler({
      cancelFrame: frames.cancel,
      canMeasure: Boolean,
      fit: () => {
        fits += 1;
        return true;
      },
      getCurrent: () => ({ cols: 80, rows: 24 }),
      measure: () => ({ cols: cols--, rows: 24 }),
      requestFrame: frames.request,
    });

    scheduler.request();
    for (let frame = 0; frame < 8; frame += 1) frames.flush();
    expect(fits).toBe(1);
    expect(frames.pendingCount).toBe(0);
  });

  test('cancels queued work without fitting after disposal', () => {
    const frames = createFrameHarness();
    let fits = 0;
    const scheduler = createStableTerminalFitScheduler({
      cancelFrame: frames.cancel,
      canMeasure: Boolean,
      fit: () => {
        fits += 1;
        return true;
      },
      getCurrent: () => ({ cols: 80, rows: 24 }),
      measure: () => ({ cols: 64, rows: 24 }),
      requestFrame: frames.request,
    });

    scheduler.request();
    scheduler.cancel();
    frames.flush();
    scheduler.request();
    expect(fits).toBe(0);
    expect(frames.pendingCount).toBe(0);
  });
});
