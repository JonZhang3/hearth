import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { ExternalFileAccessController } from '../src/main/external-file-access';

const workspaceId = WorkspaceIdSchema.parse('workspace-1');
const metadata = (path: string, inode = 1) => ({
  absolutePath: path,
  kind: 'file' as const,
  device: 1,
  inode,
  mode: 0o644,
});

describe('External file authorization', () => {
  test('grants canonical directory descendants only to the owning window and workspace', async () => {
    let confirmations = 0;
    const controller = new ExternalFileAccessController(
      async (path) => metadata(path),
      async () => {
        confirmations++;
        return true;
      },
    );
    await controller.authorize('window-1', workspaceId, '/outside/file.ts');
    await controller.authorize('window-1', workspaceId, '/outside/nested/other.ts');
    expect(confirmations).toBe(1);
    await controller.authorize('window-1', workspaceId, '/outside-sibling/file.ts');
    await controller.authorize('window-2', workspaceId, '/outside/file.ts');
    await controller.authorize(
      'window-1',
      WorkspaceIdSchema.parse('workspace-2'),
      '/outside/file.ts',
    );
    expect(confirmations).toBe(4);
    controller.revokeOwner('window-1');
    await controller.authorize('window-1', workspaceId, '/outside/file.ts');
    expect(confirmations).toBe(5);
  });

  test('concurrent requests share a verified directory grant', async () => {
    let confirmations = 0;
    const controller = new ExternalFileAccessController(
      async (path) => metadata(path),
      async () => {
        confirmations++;
        return true;
      },
    );
    expect(
      await Promise.all([
        controller.authorize('window-1', workspaceId, '/outside/a.ts'),
        controller.authorize('window-1', workspaceId, '/outside/b.ts'),
        controller.authorize('window-1', workspaceId, '/outside/nested/c.ts'),
      ]),
    ).toEqual(['/outside/a.ts', '/outside/b.ts', '/outside/nested/c.ts']);
    expect(confirmations).toBe(1);
  });

  test('a rejected confirmation does not block or authorize the next queued request', async () => {
    let confirmations = 0;
    const controller = new ExternalFileAccessController(
      async (path) => metadata(path),
      async () => {
        if (++confirmations === 1) throw new Error('dialog failed');
        return true;
      },
    );
    const results = await Promise.allSettled([
      controller.authorize('window-1', workspaceId, '/outside/a.ts'),
      controller.authorize('window-1', workspaceId, '/outside/b.ts'),
    ]);
    expect(results[0]?.status).toBe('rejected');
    expect(results[1]).toEqual({ status: 'fulfilled', value: '/outside/b.ts' });
    expect(confirmations).toBe(2);
  });

  test('cancellation never creates a grant', async () => {
    let confirmations = 0;
    const controller = new ExternalFileAccessController(
      async (path) => metadata(path),
      async () => {
        confirmations++;
        return false;
      },
    );
    expect(await controller.authorize('window-1', workspaceId, '/outside/file.ts')).toBeNull();
    expect(await controller.authorize('window-1', workspaceId, '/outside/file.ts')).toBeNull();
    expect(confirmations).toBe(2);
  });

  test('rejects identity changes and revocation during the authorization dialog', async () => {
    let inode = 1;
    const controller = new ExternalFileAccessController(
      async (path) => metadata(path, inode),
      async () => {
        inode = 2;
        return true;
      },
    );
    await expect(controller.authorize('window-1', workspaceId, '/outside/file.ts')).rejects.toThrow(
      'changed',
    );
    const revoked = new ExternalFileAccessController(
      async (path) => metadata(path),
      async () => {
        revoked.clear();
        return true;
      },
    );
    await expect(revoked.authorize('window-1', workspaceId, '/outside/file.ts')).rejects.toThrow(
      'changed',
    );
  });

  test('does not authorize relative paths, directories, or special entries', async () => {
    const controller = new ExternalFileAccessController(
      async (path) => ({ ...metadata(path), kind: 'directory' }),
      async () => true,
    );
    await expect(controller.authorize('window-1', workspaceId, '../outside.ts')).rejects.toThrow(
      'absolute',
    );
    await expect(controller.authorize('window-1', workspaceId, '/outside')).rejects.toThrow(
      'not a file',
    );
  });
});
