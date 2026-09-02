import { describe, expect, test } from 'bun:test';

import {
  isVirtualRowsNearEnd,
  shouldAutoLoadHistoryCursor,
} from '../src/renderer/features/source-control/source-control-panel';

describe('Source Control virtual history pagination', () => {
  test('enters the load-ahead window five rows before the content end', () => {
    expect(isVirtualRowsNearEnd(51, undefined)).toBeFalse();
    expect(isVirtualRowsNearEnd(51, 45)).toBeFalse();
    expect(isVirtualRowsNearEnd(51, 46)).toBeTrue();
    expect(isVirtualRowsNearEnd(51, 50)).toBeTrue();
    expect(isVirtualRowsNearEnd(0, 0)).toBeFalse();
  });

  test('automatically requests each opaque cursor at most once', () => {
    expect(shouldAutoLoadHistoryCursor(undefined, undefined)).toBeFalse();
    expect(shouldAutoLoadHistoryCursor('page-2', undefined)).toBeTrue();
    expect(shouldAutoLoadHistoryCursor('page-2', 'page-2')).toBeFalse();
    expect(shouldAutoLoadHistoryCursor('page-3', 'page-2')).toBeTrue();
  });
});
