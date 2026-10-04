import { expect, test } from 'bun:test';
import type { FileReadResult, WorkspaceId } from '@hearth/contracts';
import {
  cacheSavedText,
  consumeFileRead,
  invalidateFileResource,
} from '../src/renderer/features/files/file-resource-cache';

test('invalidated and superseded reads cannot refill a saved file cache', async () => {
  const original = globalThis.window;
  const workspace = 'cache-races' as WorkspaceId;
  const reads: Array<(result: FileReadResult) => void> = [];
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        files: {
          read: () => new Promise<FileReadResult>((resolve) => reads.push(resolve)),
        },
      },
    },
  });
  const file = (content: string): FileReadResult => ({
    kind: 'text',
    content,
    relativePath: 'a.ts',
    size: content.length,
    mtime: 1,
    modifiedAt: new Date().toISOString(),
    etag: content,
  });
  try {
    const stale = consumeFileRead(workspace, 'a.ts');
    expect(consumeFileRead(workspace, 'a.ts')).toBe(stale);
    invalidateFileResource(workspace, 'a.ts');
    const current = consumeFileRead(workspace, 'a.ts');
    cacheSavedText(workspace, 'a.ts', 'saved', file('saved'));
    reads[0]!(file('stale'));
    reads[1]!(file('superseded'));
    await Promise.all([stale, current]);
    expect(await consumeFileRead(workspace, 'a.ts')).toMatchObject({ content: 'saved' });
    expect(reads).toHaveLength(2);
  } finally {
    invalidateFileResource(workspace);
    Object.defineProperty(globalThis, 'window', { configurable: true, value: original });
  }
});
