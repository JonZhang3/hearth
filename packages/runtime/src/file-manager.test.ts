import { afterEach, describe, expect, test } from 'bun:test';
import {
  lstat,
  mkdtemp,
  mkdir,
  readFile,
  readlink,
  realpath,
  rm,
  stat,
  symlink,
  utimes,
  writeFile,
} from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { RuntimeInstanceIdSchema, WorkspaceIdSchema } from '@hearth/contracts';

import { RuntimeEventBus } from './event-bus';
import { FileManager } from './file-manager';
import type { RuntimeStorage } from './storage';

const temporaryDirectories: string[] = [];
const workspaceId = WorkspaceIdSchema.parse('workspace-files');

/** Creates a FileManager backed by one isolated Workspace without requiring SQLite. */
async function createFixture(): Promise<{
  root: string;
  manager: FileManager;
  events: RuntimeEventBus;
}> {
  const root = await mkdtemp(join(tmpdir(), 'hearth-files-'));
  temporaryDirectories.push(root);
  const storage = {
    getLocalProjectBinding: () => ({ projectId: 'project-files', host: { kind: 'local' } }),
    getWorkspace: (id: string) =>
      id === workspaceId
        ? { path: root, projectId: 'project-files', availability: 'available' }
        : undefined,
  } as unknown as RuntimeStorage;
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-files'));
  return { root, manager: new FileManager(storage, events), events };
}

/** Waits for one file event without allowing a broken native watcher to hang the suite. */

/** Reads the internal revision so watcher invalidation policy can be asserted without timing a large scan. */

afterEach(async () => {
  await Promise.all(
    temporaryDirectories
      .splice(0)
      .map((directory) => rm(directory, { recursive: true, force: true })),
  );
});

describe('Workspace file manager', () => {
  test('conditionally saves matching files and rejects changed baselines', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'file.txt'), 'before');
    const initial = await manager.read(workspaceId, 'file.txt');
    if (initial.kind !== 'text') throw new Error('Expected text fixture.');

    const saved = await manager.writeTextConditional(workspaceId, 'file.txt', 'after', {
      kind: 'existing',
      mtime: initial.mtime,
      size: initial.size,
      etag: initial.etag,
    });
    expect(saved.status).toBe('saved');
    await writeFile(join(root, 'file.txt'), 'external');
    const conflict = await manager.writeTextConditional(
      workspaceId,
      'file.txt',
      'draft',
      saved.status === 'saved'
        ? {
            kind: 'existing',
            mtime: saved.result.mtime,
            size: saved.result.size,
            etag: saved.result.etag,
          }
        : { kind: 'existing', mtime: initial.mtime, size: initial.size, etag: initial.etag },
    );
    expect(conflict.status).toBe('conflict');
    expect(await readFile(join(root, 'file.txt'), 'utf8')).toBe('external');
    await manager.close();
  });

  test('accepts an externally updated file when the requested content is already on disk', async () => {
    const { root, manager } = await createFixture();
    const target = join(root, 'same-content.txt');
    await writeFile(target, 'a');
    const initial = await manager.read(workspaceId, 'same-content.txt');
    if (initial.kind !== 'text') throw new Error('Expected text fixture.');
    await writeFile(target, 'external');
    await utimes(target, new Date(), new Date(initial.mtime + 2_000));

    const saved = await manager.writeTextConditional(workspaceId, 'same-content.txt', 'external', {
      kind: 'existing',
      mtime: initial.mtime,
      size: initial.size,
      etag: initial.etag,
    });

    expect(saved.status).toBe('saved');
    expect(await readFile(target, 'utf8')).toBe('external');
    await manager.close();
  });

  test('recreates a missing file exclusively without replacing an external creation', async () => {
    const { root, manager } = await createFixture();
    const created = await manager.writeTextConditional(workspaceId, 'restored.txt', 'restored', {
      kind: 'missing',
    });
    expect(created.status).toBe('saved');
    expect(await readFile(join(root, 'restored.txt'), 'utf8')).toBe('restored');

    const conflict = await manager.writeTextConditional(
      workspaceId,
      'restored.txt',
      'overwritten',
      { kind: 'missing' },
    );
    expect(conflict.status).toBe('conflict');
    expect(await readFile(join(root, 'restored.txt'), 'utf8')).toBe('restored');
    await manager.close();
  });

  test('rejects traversal and symbolic-link escape attempts', async () => {
    const { root, manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-files-outside-'));
    temporaryDirectories.push(outside);
    await writeFile(join(outside, 'secret.txt'), 'secret');
    await symlink(join(outside, 'secret.txt'), join(root, 'linked.txt'));

    await expect(manager.read(workspaceId, '../secret.txt')).rejects.toThrow('escapes');
    await expect(manager.read(workspaceId, 'linked.txt')).rejects.toThrow('Symbolic links');
    await manager.close();
  });

  test('creates files and folders exclusively and renames without overwriting', async () => {
    const { root, manager } = await createFixture();
    await manager.createEntry(workspaceId, '', 'notes.txt', 'file');
    await manager.createEntry(workspaceId, '', 'src', 'directory');
    await writeFile(join(root, 'occupied.txt'), 'occupied');

    await expect(manager.createEntry(workspaceId, '', 'notes.txt', 'file')).rejects.toMatchObject({
      code: 'FILE_ENTRY_EXISTS',
    });
    await expect(
      manager.renameEntry(workspaceId, 'notes.txt', 'occupied.txt'),
    ).rejects.toMatchObject({ code: 'FILE_ENTRY_EXISTS' });
    const renamed = await manager.renameEntry(workspaceId, 'notes.txt', 'renamed.txt');

    expect(renamed).toEqual({
      previousRelativePath: 'notes.txt',
      relativePath: 'renamed.txt',
      kind: 'file',
    });
    expect(await readFile(join(root, 'occupied.txt'), 'utf8')).toBe('occupied');
    expect((await lstat(join(root, 'src'))).isDirectory()).toBeTrue();
    await manager.close();
  });

  test('does not replace a destination symlink that resolves to the source', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'source.txt'), 'source');
    await symlink(join(root, 'source.txt'), join(root, 'alias.txt'));

    await expect(manager.renameEntry(workspaceId, 'source.txt', 'alias.txt')).rejects.toThrow(
      'already exists',
    );

    expect(await readFile(join(root, 'source.txt'), 'utf8')).toBe('source');
    expect((await lstat(join(root, 'alias.txt'))).isSymbolicLink()).toBeTrue();
    await manager.close();
  });

  test('allows only one concurrent rename to claim the same destination', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'first.txt'), 'first');
    await writeFile(join(root, 'second.txt'), 'second');

    const results = await Promise.allSettled([
      manager.renameEntry(workspaceId, 'first.txt', 'claimed.txt'),
      manager.renameEntry(workspaceId, 'second.txt', 'claimed.txt'),
    ]);

    expect(results.filter(({ status }) => status === 'fulfilled')).toHaveLength(1);
    expect(results.filter(({ status }) => status === 'rejected')).toHaveLength(1);
    const claimed = await readFile(join(root, 'claimed.txt'), 'utf8');
    const remaining = claimed === 'first' ? 'second.txt' : 'first.txt';
    expect(await readFile(join(root, remaining), 'utf8')).toBe(
      claimed === 'first' ? 'second' : 'first',
    );
    await manager.close();
  });

  test('does not move a losing concurrent directory inside the winning directory', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'first'));
    await mkdir(join(root, 'second'));

    const results = await Promise.allSettled([
      manager.renameEntry(workspaceId, 'first', 'claimed'),
      manager.renameEntry(workspaceId, 'second', 'claimed'),
    ]);

    expect(results.filter(({ status }) => status === 'fulfilled')).toHaveLength(1);
    expect(results.filter(({ status }) => status === 'rejected')).toHaveLength(1);
    const remaining = await Promise.all(
      ['first', 'second'].map(async (name) => ({
        name,
        exists: await lstat(join(root, name)).then(
          () => true,
          () => false,
        ),
      })),
    );
    const remainingName = remaining.find(({ exists }) => exists)?.name;
    expect(remainingName).toBeDefined();
    expect(
      await lstat(join(root, 'claimed', remainingName ?? '')).then(
        () => true,
        () => false,
      ),
    ).toBeFalse();
    await manager.close();
  });

  test('preserves nested symbolic links without dereferencing and rejects descendant destinations', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'source'));
    await mkdir(join(root, 'source', 'nested'));
    await writeFile(join(root, 'source', 'target.txt'), 'target');
    await symlink('../target.txt', join(root, 'source', 'nested', 'linked.txt'));

    await manager.copyEntry(workspaceId, 'source', '');

    expect(
      (await lstat(join(root, 'source copy', 'nested', 'linked.txt'))).isSymbolicLink(),
    ).toBeTrue();
    expect(await readlink(join(root, 'source copy', 'nested', 'linked.txt'))).toBe('../target.txt');
    await expect(manager.copyEntry(workspaceId, 'source', 'source/nested')).rejects.toThrow(
      'cannot be copied into itself',
    );
    await manager.close();
  });
});

test('binary previews enforce owner, range, file version, and close lifetimes', async () => {
  const { root, manager } = await createFixture();
  const bytes = Buffer.alloc(50 * 1024 * 1024, 97);
  const path = join(root, 'large.pdf');
  await writeFile(path, bytes);
  try {
    const metadata = await manager.read(workspaceId, 'large.pdf');
    expect(metadata.kind).toBe('binary-preview');
    expect('contentBase64' in metadata).toBeFalse();
    const resource = await manager.openPreview(workspaceId, 'large.pdf', 'window-a');
    const range = () =>
      manager.readPreview(
        'window-a',
        resource.resourceId,
        resource.version,
        bytes.length - 1024,
        1024,
      );
    expect(await range()).toEqual(new Uint8Array(bytes.subarray(bytes.length - 1024)));
    await expect(
      manager.readPreview('window-b', resource.resourceId, resource.version, 0, 1),
    ).rejects.toThrow('unavailable');
    await expect(
      manager.readPreview('window-a', resource.resourceId, 'stale', 0, 1),
    ).rejects.toThrow('unavailable');
    await expect(
      manager.readPreview('window-a', resource.resourceId, resource.version, 0, 1024 * 1024 + 1),
    ).rejects.toThrow('range');
    await expect(
      manager.readPreview('window-a', resource.resourceId, resource.version, bytes.length, 1),
    ).rejects.toThrow('range');
    await manager.closePreview('window-b', resource.resourceId);
    expect((await range()).length).toBe(1024);
    const oldTime = (await stat(path)).mtime;
    await writeFile(path, Buffer.alloc(bytes.length, 98));
    await utimes(path, oldTime, oldTime);
    await expect(range()).rejects.toThrow('changed');
    const second = await manager.openPreview(workspaceId, 'large.pdf', 'window-a');
    const reading = manager.readPreview(
      'window-a',
      second.resourceId,
      second.version,
      0,
      1024 * 1024,
    );
    const closed = manager.closePreviewOwner('window-a');
    await expect(reading).rejects.toThrow();
    await closed;
    await expect(
      manager.readPreview('window-a', second.resourceId, second.version, 0, 1),
    ).rejects.toThrow('unavailable');
    await symlink(path, join(root, 'link.pdf'));
    await expect(manager.openPreview(workspaceId, 'link.pdf', 'window-a')).rejects.toThrow(
      'Symbolic',
    );
    await expect(manager.openPreview(workspaceId, '../outside.pdf', 'window-a')).rejects.toThrow();
  } finally {
    await manager.close();
  }
});

describe('External read-only file access', () => {
  test('keeps external capabilities owner-scoped and workspace writes confined', async () => {
    const { root, manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-external-files-'));
    temporaryDirectories.push(outside);
    const path = join(await realpath(outside), 'external.ts');
    await writeFile(path, 'export const outside = true;');
    const access = await manager.openExternal(workspaceId, path, 'window-1');
    expect(access.result.kind).toBe('text');
    if (access.result.kind === 'text')
      expect(access.result.content).toBe('export const outside = true;');
    await expect(manager.externalTarget('window-2', access.accessId)).rejects.toThrow('expired');
    await expect(manager.read(workspaceId, path)).rejects.toThrow();
    await expect(manager.writeText(workspaceId, '../external.ts', 'overwritten')).rejects.toThrow();
    expect(await readFile(path, 'utf8')).toBe('export const outside = true;');
    await manager.closeExternal('window-1', access.accessId);
    await expect(manager.externalTarget('window-1', access.accessId)).rejects.toThrow('expired');
    await manager.close();
  });

  test('canonicalizes SSH external paths on their owning filesystem without weakening local authorization', async () => {
    const { root, manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-ssh-external-'));
    temporaryDirectories.push(outside);
    const path = join(await realpath(outside), 'remote.txt');
    await writeFile(path, 'remote user content');
    const alias = join(root, 'remote-link.txt');
    await symlink(path, alias);
    await expect(manager.openExternal(workspaceId, alias, 'window-1')).rejects.toThrow('canonical');
    const access = await manager.openExternal(workspaceId, alias, 'window-1', true);
    expect(access.absolutePath).toBe(path);
    expect(access.result).toMatchObject({ kind: 'text', content: 'remote user content' });
    await expect(manager.openExternalPreview('other-window', access.accessId)).rejects.toThrow(
      'expired',
    );
    await expect(
      manager.openExternal(workspaceId, join(outside, 'missing.txt'), 'window-1', true),
    ).rejects.toThrow();
    await manager.closeExternal('window-1', access.accessId);
    await manager.close();
  });

  test('rejects replaced files and releases all grants with their owner', async () => {
    const { manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-external-replacement-'));
    temporaryDirectories.push(outside);
    const path = join(await realpath(outside), 'fixture.txt');
    await writeFile(path, 'original');
    const access = await manager.openExternal(workspaceId, path, 'window-1');
    await rm(path);
    await writeFile(path, 'replacement');
    await expect(manager.externalTarget('window-1', access.accessId)).rejects.toThrow('changed');
    const next = await manager.openExternal(workspaceId, path, 'window-1');
    await manager.closePreviewOwner('window-1');
    await expect(manager.externalTarget('window-1', next.accessId)).rejects.toThrow('expired');
    await manager.close();
  });

  test('workspace removal revokes external access and preview descriptors', async () => {
    const { root, manager } = await createFixture();
    const path = join(await realpath(root), 'external.pdf');
    await writeFile(path, '%PDF-1.4\nexternal fixture');
    const access = await manager.openExternal(workspaceId, path, 'window-1');
    const preview = await manager.openExternalPreview('window-1', access.accessId);
    await manager.closeWorkspaceResources([workspaceId]);
    await expect(manager.externalTarget('window-1', access.accessId)).rejects.toThrow('expired');
    await expect(
      manager.readPreview('window-1', preview.resourceId, preview.version, 0, 1),
    ).rejects.toThrow('unavailable');
    await manager.close();
  });
});
