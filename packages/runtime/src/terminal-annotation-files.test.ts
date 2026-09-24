import { describe, expect, test } from 'bun:test';
import { readFile, rm, stat } from 'node:fs/promises';
import { dirname } from 'node:path';
import {
  removeTerminalAnnotationScreenshots,
  stageTerminalAnnotationScreenshots,
} from './terminal-annotation-files.ts';
import type { SshTargetManager } from './ssh-target-manager.ts';

const onePixelPng =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScL/nwAAAABJRU5ErkJggg==';

describe('Terminal Browser screenshot staging', () => {
  test('writes readable PNGs in order with private permissions', async () => {
    const paths = await stageTerminalAnnotationScreenshots(
      { kind: 'local' },
      [onePixelPng, onePixelPng],
      {} as SshTargetManager,
    );
    try {
      expect(paths).toHaveLength(2);
      expect(paths[0]).toEndWith('/1.png');
      expect(paths[1]).toEndWith('/2.png');
      expect((await readFile(paths[0]!)).subarray(0, 8)).toEqual(
        Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
      );
      if (process.platform !== 'win32') expect((await stat(paths[0]!)).mode & 0o777).toBe(0o600);
      await removeTerminalAnnotationScreenshots({ kind: 'local' }, paths, {} as SshTargetManager);
      await expect(stat(paths[0]!)).rejects.toThrow();
    } finally {
      await rm(dirname(paths[0]!), { recursive: true, force: true });
    }
  });

  test('rejects invalid image bytes before creating files', async () => {
    await expect(
      stageTerminalAnnotationScreenshots(
        { kind: 'local' },
        ['data:image/png;base64,YWJj'],
        {} as SshTargetManager,
      ),
    ).rejects.toThrow('valid PNG');
  });
});
