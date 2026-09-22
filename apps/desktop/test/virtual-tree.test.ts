import { describe, expect, test } from 'bun:test';

import {
  calculateVirtualTreeAnchoredScrollTop,
  calculateVirtualTreePoolRange,
  calculateVirtualTreePoolSize,
  calculateVirtualTreeScrollTopForIndex,
  clampVirtualTreeScrollTop,
} from '../src/renderer/components/virtual-tree/virtual-tree-model';

describe('virtual tree row pool range', () => {
  test('recalculates the physical pool when asynchronous rows arrive', () => {
    expect(calculateVirtualTreePoolSize(0, 640, 32, 20)).toBe(0);
    expect(calculateVirtualTreePoolSize(100, 640, 32, 20)).toBe(61);
    expect(calculateVirtualTreePoolSize(9, 640, 32, 20)).toBe(9);
  });

  test('keeps twenty rows on each side away from collection boundaries', () => {
    expect(calculateVirtualTreePoolRange(10_000, 3_200, 640, 32, 20)).toEqual({
      start: 80,
      end: 141,
    });
  });

  test('clamps the pool at the start and end of the collection', () => {
    expect(calculateVirtualTreePoolRange(50, 0, 320, 32, 20)).toEqual({ start: 0, end: 50 });
    expect(calculateVirtualTreePoolRange(50, 1_500, 320, 32, 20)).toEqual({ start: 0, end: 50 });
  });

  test('projects a complete viewport at a deep scroll offset', () => {
    expect(calculateVirtualTreePoolRange(100_000, 1_600_000, 640, 32, 20)).toEqual({
      start: 49_980,
      end: 50_041,
    });
  });

  test('biases the fixed pool toward the active direction by 520 pixels', () => {
    expect(calculateVirtualTreePoolRange(10_000, 3_200, 640, 32, 20, 520, 1)).toEqual({
      start: 96,
      end: 157,
    });
    expect(calculateVirtualTreePoolRange(10_000, 3_200, 640, 32, 20, 520, -1)).toEqual({
      start: 64,
      end: 125,
    });
  });

  test('never binds more logical rows than the mounted physical slots', () => {
    const range = calculateVirtualTreePoolRange(100, 1_600, 640, 32, 20, 0, 0, 9);
    expect(range).toEqual({ start: 30, end: 39 });
    expect(range.end - range.start).toBe(9);
  });
});

describe('virtual tree native scroll geometry', () => {
  test('clamps native offsets to the fixed-height content', () => {
    expect(clampVirtualTreeScrollTop(-10, 100, 32, 640)).toBe(0);
    expect(clampVirtualTreeScrollTop(4_000, 100, 32, 640)).toBe(2_560);
    expect(clampVirtualTreeScrollTop(100, 10, 32, 640)).toBe(0);
  });

  test('moves only enough to reveal an indexed row', () => {
    expect(calculateVirtualTreeScrollTopForIndex(5, 100, 32, 320, 0)).toBe(0);
    expect(calculateVirtualTreeScrollTopForIndex(10, 100, 32, 320, 0)).toBe(32);
    expect(calculateVirtualTreeScrollTopForIndex(4, 100, 32, 320, 320)).toBe(128);
    expect(calculateVirtualTreeScrollTopForIndex(-1, 100, 32, 320, 320)).toBe(320);
  });

  test('keeps rows inside the center comfort zone and centers rows outside it', () => {
    expect(calculateVirtualTreeScrollTopForIndex(14, 100, 32, 320, 320, 'adaptive-center')).toBe(
      320,
    );
    expect(calculateVirtualTreeScrollTopForIndex(15, 100, 32, 320, 320, 'adaptive-center')).toBe(
      320,
    );
    expect(calculateVirtualTreeScrollTopForIndex(13, 100, 32, 320, 320, 'adaptive-center')).toBe(
      272,
    );
    expect(calculateVirtualTreeScrollTopForIndex(16, 100, 32, 320, 320, 'adaptive-center')).toBe(
      368,
    );
    expect(calculateVirtualTreeScrollTopForIndex(30, 100, 32, 320, 320, 'adaptive-center')).toBe(
      816,
    );
  });

  test('clamps adaptive centering at collection boundaries', () => {
    expect(calculateVirtualTreeScrollTopForIndex(0, 100, 32, 320, 320, 'adaptive-center')).toBe(0);
    expect(calculateVirtualTreeScrollTopForIndex(99, 100, 32, 320, 320, 'adaptive-center')).toBe(
      2_880,
    );
    expect(calculateVirtualTreeScrollTopForIndex(-1, 100, 32, 320, 320, 'adaptive-center')).toBe(
      320,
    );
  });

  test('restores the previous top-row offset and clamps it after data changes', () => {
    expect(calculateVirtualTreeAnchoredScrollTop(50, 12, 100, 32, 640)).toBe(1_612);
    expect(calculateVirtualTreeAnchoredScrollTop(99, 12, 100, 32, 640)).toBe(2_560);
  });
});
