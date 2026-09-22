import { describe, expect, test } from 'bun:test';
import {
  createTerminalGeometryStability,
  decideInitialTerminalMeasurement,
  decideRuntimeTerminalFit,
  isMeasurableTerminalGeometry,
  isUsableTerminalDimensions,
  MAX_RUNTIME_GEOMETRY_STABILITY_FRAMES,
  sampleTerminalGeometry,
  settledTerminalDimensions,
} from '../src/renderer/features/terminal/terminal-layout';

describe('Terminal geometry', () => {
  test('rejects missing and non-positive dimensions', () => {
    expect(isUsableTerminalDimensions(undefined)).toBe(false);
    expect(isUsableTerminalDimensions({ cols: 0, rows: 24 })).toBe(false);
    expect(isUsableTerminalDimensions({ cols: 80, rows: -1 })).toBe(false);

    const sampled = sampleTerminalGeometry(
      sampleTerminalGeometry(createTerminalGeometryStability(), { cols: 80, rows: 24 }, 0),
      undefined,
      16,
    );
    expect(sampled).toEqual(createTerminalGeometryStability());
  });

  test('rejects hidden, transiently tiny, and undersized grids', () => {
    expect(isMeasurableTerminalGeometry({ width: 0, height: 400 }, { cols: 80, rows: 24 })).toBe(
      false,
    );
    expect(isMeasurableTerminalGeometry({ width: 800, height: 20 }, { cols: 80, rows: 24 })).toBe(
      false,
    );
    expect(isMeasurableTerminalGeometry({ width: 800, height: 400 }, { cols: 7, rows: 24 })).toBe(
      false,
    );
    expect(isMeasurableTerminalGeometry({ width: 800, height: 400 }, { cols: 80, rows: 3 })).toBe(
      false,
    );
    expect(isMeasurableTerminalGeometry({ width: 800, height: 400 }, { cols: 80, rows: 24 })).toBe(
      true,
    );
  });

  test('waits for layout instead of retrying undersized initial geometry', () => {
    expect(decideInitialTerminalMeasurement({ width: 32, height: 400 }, undefined)).toBe('wait');
    expect(decideInitialTerminalMeasurement({ width: 800, height: 20 }, undefined)).toBe('wait');
    expect(
      decideInitialTerminalMeasurement({ width: 800, height: 400 }, { cols: 7, rows: 24 }),
    ).toBe('wait');
  });

  test('retries only missing xterm metrics for a measurable initial host', () => {
    expect(decideInitialTerminalMeasurement({ width: 800, height: 400 }, undefined)).toBe('retry');
    expect(
      decideInitialTerminalMeasurement({ width: 800, height: 400 }, { cols: 80, rows: 24 }),
    ).toBe('ready');
  });

  test('fits a changed runtime grid only after two matching samples', () => {
    const current = { cols: 80, rows: 24 };

    expect(decideRuntimeTerminalFit(current, undefined, { cols: 64, rows: 24 }, 1)).toBe('wait');
    expect(
      decideRuntimeTerminalFit(current, { cols: 72, rows: 24 }, { cols: 64, rows: 24 }, 2),
    ).toBe('wait');
    expect(
      decideRuntimeTerminalFit(current, { cols: 64, rows: 24 }, { cols: 64, rows: 24 }, 2),
    ).toBe('fit');
  });

  test('fits the latest runtime grid after the bounded stability wait', () => {
    const current = { cols: 80, rows: 24 };

    expect(
      decideRuntimeTerminalFit(
        current,
        { cols: 65, rows: 24 },
        { cols: 64, rows: 24 },
        MAX_RUNTIME_GEOMETRY_STABILITY_FRAMES - 1,
      ),
    ).toBe('wait');
    expect(
      decideRuntimeTerminalFit(
        current,
        { cols: 65, rows: 24 },
        { cols: 64, rows: 24 },
        MAX_RUNTIME_GEOMETRY_STABILITY_FRAMES,
      ),
    ).toBe('fit');
  });

  test('aborts invalid dimensions and completes an unchanged grid without fitting', () => {
    const current = { cols: 80, rows: 24 };

    expect(decideRuntimeTerminalFit(current, undefined, { cols: 0, rows: 24 }, 8)).toBe('abort');
    expect(decideRuntimeTerminalFit(current, current, current, 8)).toBe('complete');
  });

  test('starts stability with the first valid sample and preserves it for equal samples', () => {
    const first = sampleTerminalGeometry(
      createTerminalGeometryStability(),
      { cols: 54, rows: 43 },
      10,
    );
    const second = sampleTerminalGeometry(first, { cols: 54, rows: 43 }, 26);

    expect(first).toEqual({
      dimensions: { cols: 54, rows: 43 },
      changedAt: 10,
      consecutiveSamples: 1,
    });
    expect(second.changedAt).toBe(10);
    expect(second.consecutiveSamples).toBe(2);
  });

  test('restarts stability when dimensions change', () => {
    const first = sampleTerminalGeometry(
      createTerminalGeometryStability(),
      { cols: 80, rows: 24 },
      0,
    );
    const changed = sampleTerminalGeometry(first, { cols: 54, rows: 43 }, 100);

    expect(changed).toEqual({
      dimensions: { cols: 54, rows: 43 },
      changedAt: 100,
      consecutiveSamples: 1,
    });
  });

  test('returns dimensions only after matching samples remain quiet for 200ms', () => {
    const first = sampleTerminalGeometry(
      createTerminalGeometryStability(),
      { cols: 54, rows: 43 },
      0,
    );
    const second = sampleTerminalGeometry(first, { cols: 54, rows: 43 }, 16);

    expect(settledTerminalDimensions(second, 199)).toBeUndefined();
    expect(settledTerminalDimensions(second, 200)).toEqual({ cols: 54, rows: 43 });
  });
});
