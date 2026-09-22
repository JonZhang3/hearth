import { describe, expect, test } from 'bun:test';
import type { FileReadResult, WorkspaceId } from '@hearth/contracts';

import {
  getMarkdownImageSnapshot,
  invalidateMarkdownImage,
  loadMarkdownImage,
  resetMarkdownImageResourcesForTests,
  subscribeMarkdownImage,
} from '../src/renderer/features/files/markdown-image-resource';

const WORKSPACE_ID = 'workspace-images' as WorkspaceId;
const IMAGE_PATH = 'docs/diagram.png';

function deferred<T>(): { promise: Promise<T>; resolve: (value: T) => void } {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((next) => {
    resolve = next;
  });
  return { promise, resolve };
}

function imageResult(contentBase64 = 'YQ=='): FileReadResult {
  return {
    kind: 'binary-preview',
    relativePath: IMAGE_PATH,
    size: 1,
    modifiedAt: new Date().toISOString(),
    signature: 'b'.repeat(64),
    contentBase64,
    mimeType: 'image/png',
  };
}

interface InstalledImageWindow {
  reads: Array<ReturnType<typeof deferred<FileReadResult>>>;
  revoked: string[];
  restore: () => void;
}

function installImageWindow(): InstalledImageWindow {
  const previousWindow = globalThis.window;
  const originalCreate = URL.createObjectURL;
  const originalRevoke = URL.revokeObjectURL;
  const reads: Array<ReturnType<typeof deferred<FileReadResult>>> = [];
  const revoked: string[] = [];
  let sequence = 0;
  Object.defineProperty(URL, 'createObjectURL', {
    configurable: true,
    value: () => `blob:image-${++sequence}`,
  });
  Object.defineProperty(URL, 'revokeObjectURL', {
    configurable: true,
    value: (url: string) => revoked.push(url),
  });
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        files: {
          read: () => {
            const read = deferred<FileReadResult>();
            reads.push(read);
            return read.promise;
          },
        },
      },
      setTimeout: globalThis.setTimeout.bind(globalThis),
      clearTimeout: globalThis.clearTimeout.bind(globalThis),
    },
  });
  return {
    reads,
    revoked,
    restore: () => {
      resetMarkdownImageResourcesForTests();
      Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: originalCreate });
      Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: originalRevoke });
      if (previousWindow === undefined) delete (globalThis as { window?: Window }).window;
      else
        Object.defineProperty(globalThis, 'window', { configurable: true, value: previousWindow });
    },
  };
}

describe('Markdown image resources', () => {
  test('deduplicates reads and replaces a changed image without dropping the old snapshot', async () => {
    const installed = installImageWindow();
    try {
      const notifications: string[] = [];
      const unsubscribe = subscribeMarkdownImage(WORKSPACE_ID, IMAGE_PATH, () =>
        notifications.push('changed'),
      );
      const first = loadMarkdownImage(WORKSPACE_ID, IMAGE_PATH);
      const duplicate = loadMarkdownImage(WORKSPACE_ID, IMAGE_PATH);
      expect(installed.reads).toHaveLength(1);
      installed.reads[0]!.resolve(imageResult());
      await expect(Promise.all([first, duplicate])).resolves.toEqual([
        'blob:image-1',
        'blob:image-1',
      ]);

      invalidateMarkdownImage(WORKSPACE_ID, IMAGE_PATH);
      expect(installed.reads).toHaveLength(2);
      expect(getMarkdownImageSnapshot(WORKSPACE_ID, IMAGE_PATH)).toBe('blob:image-1');
      installed.reads[1]!.resolve(imageResult('Yg=='));
      await installed.reads[1]!.promise;
      await Promise.resolve();
      expect(getMarkdownImageSnapshot(WORKSPACE_ID, IMAGE_PATH)).toBe('blob:image-2');
      expect(notifications).toHaveLength(2);
      unsubscribe();
    } finally {
      installed.restore();
    }
  });

  test('rejects a stale in-flight result after invalidation', async () => {
    const installed = installImageWindow();
    try {
      const unsubscribe = subscribeMarkdownImage(WORKSPACE_ID, IMAGE_PATH, () => undefined);
      const stale = loadMarkdownImage(WORKSPACE_ID, IMAGE_PATH);
      invalidateMarkdownImage(WORKSPACE_ID, IMAGE_PATH);
      expect(installed.reads).toHaveLength(2);
      installed.reads[0]!.resolve(imageResult());
      await expect(stale).resolves.toBeUndefined();
      installed.reads[1]!.resolve(imageResult('Yg=='));
      await installed.reads[1]!.promise;
      await Promise.resolve();
      expect(getMarkdownImageSnapshot(WORKSPACE_ID, IMAGE_PATH)).toBe('blob:image-2');
      expect(installed.revoked).toContain('blob:image-1');
      unsubscribe();
    } finally {
      installed.restore();
    }
  });

  test('clears a deleted image immediately', async () => {
    const installed = installImageWindow();
    try {
      const unsubscribe = subscribeMarkdownImage(WORKSPACE_ID, IMAGE_PATH, () => undefined);
      const loading = loadMarkdownImage(WORKSPACE_ID, IMAGE_PATH);
      installed.reads[0]!.resolve(imageResult());
      await loading;
      invalidateMarkdownImage(WORKSPACE_ID, IMAGE_PATH, true);
      expect(getMarkdownImageSnapshot(WORKSPACE_ID, IMAGE_PATH)).toBeUndefined();
      unsubscribe();
    } finally {
      installed.restore();
    }
  });
});
