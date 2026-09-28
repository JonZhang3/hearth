import { describe, expect, test } from 'bun:test';
import { sanitizeRuntimeEnvironment } from '../src/main/runtime-environment';

describe('Runtime Utility Process environment', () => {
  test('omits unset values while preserving inherited and Runtime-owned entries', () => {
    expect(
      sanitizeRuntimeEnvironment({
        PATH: '/usr/bin:/bin',
        NODE_PATH: undefined,
        HEARTH_DATA_ROOT: '/data',
        HEARTH_WORK_ROOT: '/work',
      }),
    ).toEqual({
      PATH: '/usr/bin:/bin',
      HEARTH_DATA_ROOT: '/data',
      HEARTH_WORK_ROOT: '/work',
    });
  });
});
