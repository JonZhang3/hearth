import { describe, expect, test } from 'bun:test';

import {
  DEFAULT_AUTO_SAVE_DELAY_MS,
  MAX_AUTO_SAVE_DELAY_MS,
  MIN_AUTO_SAVE_DELAY_MS,
  clampAutoSaveDelay,
  readStoredAutoSaveDelay,
  readStoredAutoSaveMode,
  writeAutoSavePreference,
} from '../src/renderer/features/files/auto-save-preferences';

describe('Auto Save preferences', () => {
  test('defaults invalid and unavailable modes to off', () => {
    expect(readStoredAutoSaveMode({ getItem: () => null })).toBe('off');
    expect(readStoredAutoSaveMode({ getItem: () => 'invalid' })).toBe('off');
    expect(readStoredAutoSaveMode({ getItem: () => 'after-delay' })).toBe('after-delay');
  });

  test('bounds persisted and interactive delays', () => {
    expect(readStoredAutoSaveDelay({ getItem: () => null })).toBe(DEFAULT_AUTO_SAVE_DELAY_MS);
    expect(readStoredAutoSaveDelay({ getItem: () => '1' })).toBe(MIN_AUTO_SAVE_DELAY_MS);
    expect(clampAutoSaveDelay(90_000)).toBe(MAX_AUTO_SAVE_DELAY_MS);
    expect(clampAutoSaveDelay(Number.NaN)).toBe(DEFAULT_AUTO_SAVE_DELAY_MS);
  });

  test('persists explicit values through the supplied storage seam', () => {
    const writes: Array<[string, string]> = [];
    writeAutoSavePreference('mode', 'off', {
      setItem: (key, value) => {
        writes.push([key, value]);
      },
    });
    expect(writes).toEqual([['mode', 'off']]);
  });
});
