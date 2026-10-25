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
import { CHAT_IMAGE_MAX_BYTES } from '@hearth/contracts';

test('large clipboard payloads validate without overflowing the stack', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-large-clipboard-'));
  try {
    const store = new ChatAttachments(root);
    const threadId = 'clipboard' as never;
    const bytes = Buffer.alloc(5 * 1024 * 1024, 1);
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]).copy(bytes);
    const image = await store.import(threadId, 'clipboard.png', bytes.toString('base64'));
    assert.equal(image.sizeBytes, bytes.length);
    assert.equal((await store.read(threadId, image.id)).data, bytes.toString('base64'));

    const video = Buffer.alloc(bytes.length, 1);
    video.write('ftypisom', 4, 'ascii');
    await assert.rejects(store.import(threadId, 'video.mp4', video.toString('base64')), {
      code: 'CHAT_IMAGE_TYPE',
    });
    const path = join(root, 'video.mp4');
    await writeFile(path, video);
    const imported = await store.importPaths(threadId, [path], 8);
    assert.equal(imported.images.length, 0);
    assert.equal(imported.files[0]?.sizeBytes, video.length);
    const [file] = await store.resolveFiles(threadId, imported.files);
    assert.deepEqual(await readFile(file!.path), video);

    for (const invalid of ['!!!!', 'Zg=', 'Zg===', 'Z g==', 'Zh==', 'Zg==AAAA'])
      await assert.rejects(store.import(threadId, 'invalid.png', invalid), {
        code: 'CHAT_IMAGE_ENCODING',
      });
    await assert.rejects(
      store.import(
        threadId,
        'oversized.png',
        Buffer.alloc(CHAT_IMAGE_MAX_BYTES + 1).toString('base64'),
      ),
      { code: 'CHAT_IMAGE_SIZE' },
    );
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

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

test('desktop uploader sends selected bytes in bounded chunks and validates file changes', async () => {
  const { uploadRemoteAttachments } = await import('./remote-attachments.ts');
  const root = await mkdtemp(join(tmpdir(), 'hearth-upload-test-'));
  try {
    const store = new ChatAttachments(join(root, 'remote'));
    const source = join(root, 'selected.bin');
    const bytes = Buffer.alloc(600_000, 0x65);
    await writeFile(source, bytes);
    const calls: any[] = [];
    const relay = {
      async request(method: string, input: any) {
        assert.equal(method, 'chat.attachments.upload');
        assert.ok(!('paths' in input));
        assert.ok(Buffer.from(input.data, 'base64').length <= 256 * 1024);
        calls.push(input);
        return store.receiveChunk(input);
      },
    };
    const threadId = 'upload-thread' as never;
    const result = await uploadRemoteAttachments(relay as never, {
      threadId,
      paths: [source],
      imageCapacity: 0,
    });
    assert.deepEqual(
      calls.map((call) => call.offset),
      [0, 262144, 524288],
    );
    const [file] = await store.resolveFiles(threadId, result.files);
    assert.deepEqual(await readFile(file!.path), bytes);
    calls.length = 0;
    const changing = {
      async request(method: string, input: any) {
        const result = await relay.request(method, input);
        await truncate(source, 1);
        return result;
      },
    };
    await assert.rejects(
      uploadRemoteAttachments(changing as never, { threadId, paths: [source], imageCapacity: 0 }),
      /changed/,
    );
    await assert.rejects(
      uploadRemoteAttachments(relay as never, {
        threadId,
        paths: ['relative.bin'],
        imageCapacity: 0,
      }),
      /absolute/,
    );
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

test('branch attachment copies deduplicate across documents and retain independent bytes', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-copy-cache-'));
  try {
    const store = new ChatAttachments(root);
    const source = 'source' as never,
      child = 'child' as never;
    const bytes = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10, 1, 2]);
    const image = await store.import(source, 'image.png', bytes.toString('base64'));
    const path = join(root, 'note.txt');
    await writeFile(path, 'file contents');
    const imported = await store.importPaths(source, [path], 0);
    const document = { version: 1 as const, contexts: [], images: [image], files: imported.files };
    const copies = { images: new Map(), files: new Map() };
    const first = await store.cloneDocument(source, child, document, copies);
    const second = await store.cloneDocument(source, child, { ...document, contexts: [] }, copies);
    assert.equal(first?.images[0]?.id, second?.images[0]?.id);
    assert.equal(first?.files?.[0]?.id, second?.files?.[0]?.id);
    assert.notEqual(first?.images[0]?.id, image.id);
    assert.equal((await store.read(child, first!.images[0]!.id)).data, bytes.toString('base64'));
    const [copied] = await store.resolveFiles(child, first!.files!);
    assert.equal(await readFile(copied!.path, 'utf8'), 'file contents');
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
