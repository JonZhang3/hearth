import { describe, expect, test } from 'bun:test';
import {
  decideInitialTerminalMeasurement,
  isMeasurableTerminalGeometry,
  isUsableTerminalDimensions,
} from '../src/renderer/features/terminal/terminal-layout';

describe('Terminal geometry', () => {
  test('rejects missing and non-positive dimensions', () => {
    expect(isUsableTerminalDimensions(undefined)).toBe(false);
    expect(isUsableTerminalDimensions({ cols: 0, rows: 24 })).toBe(false);
    expect(isUsableTerminalDimensions({ cols: 80, rows: -1 })).toBe(false);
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
});
