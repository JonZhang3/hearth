import { describe, expect, test } from 'bun:test';
import { mkdtemp, writeFile, rm } from 'node:fs/promises';
import { isAbsolute, join } from 'node:path';
import { tmpdir } from 'node:os';
import { ExternalPathInspectInputSchema } from '@hearth/contracts';
import { inspectExternalPaths } from '../../../packages/runtime/src/external-path-metadata';

describe('External path metadata', () => {
  test.skipIf(isAbsolute('C:/code/project'))(
    'isolates Windows paths from valid native references',
    async () => {
      const root = await mkdtemp(join(tmpdir(), 'hearth-mixed-path-metadata-'));
      try {
        const file = join(root, 'file.ts');
        await writeFile(file, 'external content');
        const windowsPaths = ['C:/code/project', 'C:\\code\\project'];
        const result = await inspectExternalPaths([root, ...windowsPaths, file]);
        expect(result).toEqual([
          { path: root, pathKind: 'directory' },
          { path: windowsPaths[0], pathKind: null },
          { path: windowsPaths[1], pathKind: null },
          { path: file, pathKind: 'file' },
        ]);
      } finally {
        await rm(root, { recursive: true, force: true });
      }
    },
  );

  test('rejects relative, NUL and oversized inputs', async () => {
    await expect(inspectExternalPaths(['../outside'])).rejects.toThrow();
    await expect(inspectExternalPaths(['/outside\0'])).rejects.toThrow();
    await expect(inspectExternalPaths(Array(101).fill('/outside'))).rejects.toThrow();
    expect(
      ExternalPathInspectInputSchema.safeParse({ workspaceId: 'workspace', paths: ['/outside\0'] })
        .success,
    ).toBe(false);
    expect(
      ExternalPathInspectInputSchema.safeParse({
        workspaceId: 'workspace',
        paths: Array(101).fill('/outside'),
      }).success,
    ).toBe(false);
  });
});
