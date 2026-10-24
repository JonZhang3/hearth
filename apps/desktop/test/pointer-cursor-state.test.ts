import { describe, expect, test } from 'bun:test';

import {
  POINTER_CURSOR_STORAGE_KEY,
  applyPointerCursor,
  readStoredPointerCursor,
  writeStoredPointerCursor,
} from '../src/renderer/theme/pointer-cursor-state';

function memoryStorage(initial: Record<string, string> = {}) {
  const values = new Map(Object.entries(initial));
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      values.set(key, value);
    },
    values,
  };
}

describe('Renderer pointer cursor preference', () => {
  test('defaults to enabled and accepts only stored booleans', () => {
    expect(readStoredPointerCursor(memoryStorage())).toBe(true);
    expect(readStoredPointerCursor(memoryStorage({ [POINTER_CURSOR_STORAGE_KEY]: 'true' }))).toBe(
      true,
    );
    expect(readStoredPointerCursor(memoryStorage({ [POINTER_CURSOR_STORAGE_KEY]: 'false' }))).toBe(
      false,
    );
    expect(
      readStoredPointerCursor(memoryStorage({ [POINTER_CURSOR_STORAGE_KEY]: 'invalid' })),
    ).toBe(true);
  });

  test('applies and persists the live preference', () => {
    const root = { dataset: {} } as unknown as HTMLElement;
    const storage = memoryStorage();

    applyPointerCursor(false, root);
    writeStoredPointerCursor(false, storage);

    expect(root.dataset.pointerCursor).toBe('disabled');
    expect(storage.values.get(POINTER_CURSOR_STORAGE_KEY)).toBe('false');
  });
});
