import { describe, expect, test } from 'bun:test';

import {
  nextSelectIndex,
  resolveSelectLayout,
  resolveSelectPlacement,
} from '@hearth/ui/components/motion/select';

describe('Select keyboard navigation', () => {
  test('moves cyclically through enabled options', () => {
    expect(nextSelectIndex(0, 3, 'ArrowDown')).toBe(1);
    expect(nextSelectIndex(2, 3, 'ArrowDown')).toBe(0);
    expect(nextSelectIndex(0, 3, 'ArrowUp')).toBe(2);
    expect(nextSelectIndex(-1, 3, 'ArrowUp')).toBe(2);
  });

  test('moves to absolute boundaries and ignores unrelated keys', () => {
    expect(nextSelectIndex(1, 3, 'Home')).toBe(0);
    expect(nextSelectIndex(1, 3, 'End')).toBe(2);
    expect(nextSelectIndex(1, 3, 'Enter')).toBeUndefined();
    expect(nextSelectIndex(0, 0, 'ArrowDown')).toBeUndefined();
  });

  test('opens upward only when the lower side cannot fit and the upper side is roomier', () => {
    expect(resolveSelectPlacement(600, 632, 240, 700)).toBe('top');
    expect(resolveSelectPlacement(100, 132, 240, 700)).toBe('bottom');
    expect(resolveSelectPlacement(260, 292, 500, 700)).toBe('bottom');
  });

  test('bounds a long menu to the selected side of the viewport', () => {
    expect(resolveSelectLayout(600, 632, 900, 700)).toEqual({
      placement: 'top',
      availableHeight: 584,
    });
    expect(resolveSelectLayout(100, 132, 900, 700)).toEqual({
      placement: 'bottom',
      availableHeight: 552,
    });
  });
});
