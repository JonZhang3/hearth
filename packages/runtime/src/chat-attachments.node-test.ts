import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash, randomUUID } from 'node:crypto';
import { mkdir, mkdtemp, writeFile, readFile, rm, stat, utimes } from 'node:fs/promises';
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

test('remote chunks preserve bytes, reject reordering, and keep conversation ownership', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-chunks-test-'));
  try {
    const store = new ChatAttachments(root);
    const threadId = 'remote-thread' as never;
    const uploadId = randomUUID();
    const common = { threadId, uploadId, name: 'payload.bin', totalBytes: 6, imageCapacity: 0 };
    assert.equal(
      await store.receiveChunk({ ...common, offset: 0, data: 'YWJj', finish: false }),
      null,
    );
    const imported = await store.receiveChunk({ ...common, offset: 3, data: 'ZGVm', finish: true });
    assert.equal(imported!.files[0]!.sizeBytes, 6);
    const [file] = await store.resolveFiles(threadId, imported!.files);
    assert.equal(await readFile(file!.path, 'utf8'), 'abcdef');
    await assert.rejects(store.resolveFiles('other-thread' as never, imported!.files));
    const next = { ...common, uploadId: randomUUID() };
    await store.receiveChunk({ ...next, offset: 0, data: 'YWJj', finish: false });
    await assert.rejects(
      store.receiveChunk({ ...next, offset: 2, data: 'ZGVm', finish: true }),
      /ordered/,
    );
    await assert.rejects(
      store.receiveChunk({ ...next, offset: 3, data: 'ZGVm', finish: true }),
      /cannot start/,
    );
    await assert.rejects(
      store.receiveChunk({ ...next, offset: 0, data: 'YWJj=', finish: true }),
      /Invalid/,
    );
    const empty = await store.receiveChunk({
      ...common,
      uploadId: randomUUID(),
      totalBytes: 0,
      offset: 0,
      data: '',
      finish: true,
    });
    assert.equal(empty!.files[0]!.sizeBytes, 0);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('forked documents own their copied assets after the source is collected', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-branch-assets-'));
  try {
    const store = new ChatAttachments(root);
    const source = 'source' as never;
    const target = 'target' as never;
    const png =
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aKuoAAAAASUVORK5CYII=';
    const image = await store.import(source, 'image.png', png);
    const filePath = join(root, 'notes.txt');
    await writeFile(filePath, 'Original attachment');
    const imported = await store.importPaths(source, [filePath], 0);
    const copy = await store.cloneDocument(source, target, {
      version: 1,
      contexts: [
        {
          id: randomUUID(),
          kind: 'browser',
          label: 'Screenshot',
          text: 'Selected element',
          browserAnnotation: {
            comment: '',
            targetLabel: 'Element',
            baseText: '',
            imageId: image.id,
          },
        },
      ],
      images: [image],
      files: imported.files,
    });
    assert.notEqual(copy!.images[0]!.id, image.id);
    assert.equal(copy!.contexts[0]!.browserAnnotation!.imageId, copy!.images[0]!.id);
    assert.notEqual(copy!.files![0]!.id, imported.files[0]!.id);
    const sourceDirectory = join(root, createHash('sha256').update(source).digest('hex'));
    await rm(sourceDirectory, { recursive: true, force: true });
    assert.equal((await store.read(target, copy!.images[0]!.id)).data, png);
    const [file] = await store.resolveFiles(target, copy!.files!);
    assert.equal(await readFile(file!.path, 'utf8'), 'Original attachment');
    await assert.rejects(
      store.cloneDocument(target, 'third' as never, { version: 1, contexts: [], images: [image] }),
      { code: 'ENOENT' },
    );
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('background collection protects live reads, changed references and cancellation', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-attachment-gc-'));
  const threadId = 'gc-thread' as never;
  const directory = join(root, createHash('sha256').update(threadId).digest('hex'));
  const id = randomUUID();
  const path = join(directory, id);
  try {
    await mkdir(directory);
    await writeFile(path, Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]));
    const old = new Date(Date.now() - 2 * 86_400_000);
    await utimes(path, old, old);
    const accessed = new ChatAttachments(root);
    await accessed.read(threadId, id);
    await accessed.collect([]);
    assert.ok(await stat(path));
    const restarted = new ChatAttachments(root);
    await restarted.collect([], { unchanged: () => false });
    assert.ok(await stat(path));
    const controller = new AbortController();
    controller.abort();
    await restarted.collect([], { signal: controller.signal });
    assert.ok(await stat(path));
    await restarted.collect([{ threadId, imageIds: [id], fileIds: [] }]);
    assert.ok(await stat(path));
    await restarted.collect([]);
    await assert.rejects(stat(path), { code: 'ENOENT' });
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('collection rechecks references at the atomic deletion boundary', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-attachment-gc-race-'));
  const directory = join(root, createHash('sha256').update('thread').digest('hex'));
  const id = randomUUID();
  const path = join(directory, id);
  try {
    await mkdir(directory);
    await writeFile(path, 'old orphan');
    const old = new Date(Date.now() - 2 * 86_400_000);
    await utimes(path, old, old);
    let checks = 0;
    await new ChatAttachments(root).collect([], { unchanged: () => ++checks < 3 });
    assert.ok(checks >= 3);
    assert.ok(await stat(path));
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
