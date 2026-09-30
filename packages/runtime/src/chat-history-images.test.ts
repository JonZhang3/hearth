import { afterEach, expect, test } from 'bun:test';
import { mkdtemp, mkdir, rm, writeFile, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ThreadIdSchema } from '@hearth/contracts';
import { ChatAttachments } from './chat-attachments';

const roots: string[] = [];
afterEach(async () => {
  await Promise.all(roots.splice(0).map((root) => rm(root, { recursive: true, force: true })));
});
const png = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jWZkAAAAASUVORK5CYII=',
  'base64',
);
async function fixture() {
  const root = await mkdtemp(join(tmpdir(), 'chat-history-image-'));
  roots.push(root);
  const path = join(root, 'photo.png');
  await writeFile(path, png);
  return {
    root,
    path,
    attachments: new ChatAttachments(join(root, 'owned')),
    threadId: ThreadIdSchema.parse('history'),
  };
}

test('imports a native image into durable owned storage before the original is removed', async () => {
  const { path, attachments, threadId } = await fixture();
  const image = await attachments.importHistoryImage(threadId, 'photo.png', path);
  await rm(path);
  expect(image).toMatchObject({ name: 'photo.png', mimeType: 'image/png', sizeBytes: png.length });
  expect(await attachments.read(threadId, image.id)).toEqual({
    mimeType: 'image/png',
    data: png.toString('base64'),
  });
});

test('rejects missing, non-image, directory, symlink, mismatched and oversized sources', async () => {
  const { root, path, attachments, threadId } = await fixture();
  const link = join(root, 'link.png');
  await symlink(path, link);
  const directory = join(root, 'dir');
  await mkdir(directory);
  const text = join(root, 'text.png');
  await writeFile(text, 'not an image');
  const large = join(root, 'large.png');
  await writeFile(large, Buffer.alloc(10 * 1024 * 1024 + 1));
  for (const [name, source] of [
    ['missing.png', join(root, 'missing.png')],
    ['link.png', link],
    ['dir', directory],
    ['text.png', text],
    ['wrong.png', path],
    ['large.png', large],
  ])
    await expect(attachments.importHistoryImage(threadId, name!, source!)).rejects.toThrow();
});
