import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash, randomUUID } from 'node:crypto';
import {
  mkdir,
  mkdtemp,
  writeFile,
  readFile,
  readdir,
  rm,
  stat,
  truncate,
  utimes,
} from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ChatAttachments } from './chat-attachments.ts';

test('image storage validates signatures and cannot read another conversation attachment', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-images-test-'));
  try {
    const store = new ChatAttachments(root);
    const png =
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aKuoAAAAASUVORK5CYII=';
    const first = 'first' as never;
    const image = await store.import(first, '../../image.png', png);
    assert.equal(image.mimeType, 'image/png');
    assert.equal((await store.read(first, image.id)).data, png);
    await assert.rejects(store.read('second' as never, image.id), { code: 'ENOENT' });
    await assert.rejects(store.read(first, '../outside'));
    await assert.rejects(
      store.import(first, 'fake.png', Buffer.from('not an image').toString('base64')),
      /PNG/,
    );
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('native attachment import separates images from files and keeps files conversation-owned', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-attachments-test-'));
  try {
    const source = join(root, 'source');
    await mkdir(source);
    const pngPath = join(source, 'pixel.png');
    const textPath = join(source, 'notes?.txt');
    const binaryPath = join(source, 'archive.bin');
    const binary = Buffer.alloc(128 * 1024 * 2 + 17, 0x5a);
    await writeFile(
      pngPath,
      Buffer.from(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aKuoAAAAASUVORK5CYII=',
        'base64',
      ),
    );
    await writeFile(textPath, 'hello attachment');
    await writeFile(binaryPath, binary);
    const store = new ChatAttachments(join(root, 'owned'));
    const threadId = 'first' as never;
    const result = await store.importPaths(threadId, [pngPath, textPath, binaryPath], 1);
    assert.equal(result.images.length, 1);
    assert.deepEqual(
      result.files.map(({ name, mimeType }) => ({ name, mimeType })),
      [
        { name: 'notes_.txt', mimeType: 'text/plain' },
        { name: 'archive.bin', mimeType: 'application/octet-stream' },
      ],
    );
    const [resolvedText, resolvedBinary] = await store.resolveFiles(threadId, result.files);
    assert.equal(await readFile(resolvedText!.path, 'utf8'), 'hello attachment');
    assert.deepEqual(await readFile(resolvedBinary!.path), binary);
    const threadDirectory = createHash('sha256').update(threadId).digest('hex');
    assert.deepEqual(await readdir(join(root, 'owned', threadDirectory, 'uploads')), []);
    await assert.rejects(store.resolveFiles('second' as never, result.files));
    await assert.rejects(store.importPaths(threadId, [pngPath], 0), /Attach up to 8 images/);

    const oversized = join(source, 'large.bin');
    await writeFile(oversized, '');
    await truncate(oversized, 50 * 1024 * 1024 + 1);
    await assert.rejects(store.importPaths(threadId, [oversized], 1), /50 MiB/);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('attachment collection removes incomplete uploads after ten minutes', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-attachment-cleanup-test-'));
  try {
    const threadId = 'first' as never;
    const threadDirectory = createHash('sha256').update(threadId).digest('hex');
    const uploadDirectory = join(root, threadDirectory, 'uploads', randomUUID());
    await mkdir(uploadDirectory, { recursive: true });
    await writeFile(join(uploadDirectory, 'partial.bin'), 'partial');
    const stale = new Date(Date.now() - 10 * 60 * 1000 - 1_000);
    await utimes(uploadDirectory, stale, stale);

    const store = new ChatAttachments(root);
    await store.collect([]);

    await assert.rejects(stat(uploadDirectory), { code: 'ENOENT' });
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
