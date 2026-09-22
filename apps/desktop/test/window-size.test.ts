import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

import {
  readWindowState,
  writeWindowState,
  type WindowSizeConstraints,
} from '../src/main/window-size';

const constraints: WindowSizeConstraints = {
  defaultSize: { width: 1100, height: 780 },
  minSize: { width: 840, height: 620 },
  maxSize: { width: 1920, height: 1040 },
};
const temporaryDirectories: string[] = [];

afterEach(() => {
  for (const directory of temporaryDirectories.splice(0)) {
    rmSync(directory, { recursive: true, force: true });
  }
});

/** Creates an isolated path for one window-size persistence case. */
function createStatePath(): string {
  const directory = mkdtempSync(path.join(tmpdir(), 'hearth-window-size-'));
  temporaryDirectories.push(directory);
  return path.join(directory, 'nested', 'window-size.json');
}

describe('window size persistence', () => {
  test('restores a saved window size', () => {
    const statePath = createStatePath();

    expect(writeWindowState(statePath, { width: 1440, height: 900, maximized: false })).toBe(true);
    expect(readWindowState(statePath, constraints)).toEqual({
      width: 1440,
      height: 900,
      maximized: false,
    });
  });

  test('restores maximized state while constraining normal bounds', () => {
    const statePath = createStatePath();
    writeWindowState(statePath, { width: 3000, height: 400, maximized: true });

    expect(readWindowState(statePath, constraints)).toEqual({
      width: 1920,
      height: 620,
      maximized: true,
    });
  });

  test('supports legacy state files that contain only dimensions', () => {
    const statePath = createStatePath();
    writeWindowState(statePath, { width: 1280, height: 720, maximized: false });
    writeFileSync(statePath, JSON.stringify({ width: 1280, height: 720 }), 'utf8');

    expect(readWindowState(statePath, constraints)).toEqual({
      width: 1280,
      height: 720,
      maximized: false,
    });
  });

  test('uses the default size for missing or malformed state', () => {
    const missingStatePath = createStatePath();
    const malformedStatePath = createStatePath();
    writeWindowState(malformedStatePath, { ...constraints.defaultSize, maximized: false });
    writeFileSync(malformedStatePath, '{', 'utf8');

    expect(readWindowState(missingStatePath, constraints)).toEqual({
      ...constraints.defaultSize,
      maximized: false,
    });
    expect(readWindowState(malformedStatePath, constraints)).toEqual({
      ...constraints.defaultSize,
      maximized: false,
    });
  });

  test('constrains the default size when the current display is smaller', () => {
    const statePath = createStatePath();

    expect(
      readWindowState(statePath, {
        ...constraints,
        maxSize: { width: 1000, height: 700 },
      }),
    ).toEqual({ width: 1000, height: 700, maximized: false });
  });
});
