import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProjectIdSchema } from '@hearth/contracts';
import { ProjectIconCache } from './project-icon-cache';

const directories: string[] = [];

function temporaryDirectory(): string {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-project-icon-'));
  directories.push(directory);
  return directory;
}

function png(width: number, height: number, marker: number): Buffer {
  const bytes = Buffer.alloc(25);
  Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]).copy(bytes);
  bytes.writeUInt32BE(width, 16);
  bytes.writeUInt32BE(height, 20);
  bytes[24] = marker;
  return bytes;
}

afterEach(() => {
  for (const directory of directories.splice(0))
    rmSync(directory, { recursive: true, force: true });
});

describe('Project automatic icon snapshots', () => {
  test('prefers priority directories and reads the immutable cached bytes', async () => {
    const root = temporaryDirectory();
    const cache = new ProjectIconCache(join(temporaryDirectory(), 'icons'));
    mkdirSync(join(root, 'public'));
    writeFileSync(join(root, 'logo.png'), png(16, 16, 1));
    writeFileSync(join(root, 'public', 'favicon.png'), png(16, 16, 2));
    const projectId = ProjectIdSchema.parse('project-icon-priority');

    const metadata = await cache.discoverAndWrite({ id: projectId, rootPath: root, vcs: 'none' });
    expect(metadata?.source).toBe('local');
    const initial = await cache.read({ id: projectId, automaticIcon: metadata });
    expect(Buffer.from(initial!.data, 'base64')[24]).toBe(2);

    writeFileSync(join(root, 'public', 'favicon.png'), png(16, 16, 3));
    const unchanged = await cache.read({ id: projectId, automaticIcon: metadata });
    expect(Buffer.from(unchanged!.data, 'base64')[24]).toBe(2);
  });

  test('skips an invalid higher-priority candidate and removes cached data', async () => {
    const root = temporaryDirectory();
    const cacheRoot = join(temporaryDirectory(), 'icons');
    const cache = new ProjectIconCache(cacheRoot);
    mkdirSync(join(root, 'public'));
    writeFileSync(join(root, 'public', 'favicon.png'), png(16, 8, 1));
    writeFileSync(join(root, 'public', 'icon.png'), png(16, 16, 2));
    const projectId = ProjectIdSchema.parse('project-icon-invalid');

    const metadata = await cache.discoverAndWrite({ id: projectId, rootPath: root, vcs: 'none' });
    expect(
      Buffer.from(
        (await cache.read({ id: projectId, automaticIcon: metadata }))!.data,
        'base64',
      )[24],
    ).toBe(2);
    await cache.remove(projectId);
    expect(await cache.read({ id: projectId, automaticIcon: metadata })).toBeNull();
  });
});
