import { constants, renameSync } from 'node:fs';
import { createHash, randomUUID } from 'node:crypto';
import {
  chmod,
  mkdir,
  open,
  readFile,
  readdir,
  rename,
  rm,
  stat,
  writeFile,
} from 'node:fs/promises';
import { basename, extname, isAbsolute, join } from 'node:path';
import {
  CHAT_FILE_MAX_BYTES,
  CHAT_IMAGE_MAX_BYTES,
  ChatFileSchema,
  ChatImageSchema,
  type ChatAttachmentImportResult,
  type ChatAttachmentUploadInput,
  type ChatDraftDocument,
  type ChatFile,
  type ChatImage,
  type ProviderImageInput,
  type ThreadId,
} from '@hearth/contracts';
import { KeyedOperationQueue } from './keyed-operation-queue.ts';
import { HearthRuntimeError } from './errors.ts';

const CHAT_FILE_COPY_CHUNK_BYTES = 128 * 1024;
const CHAT_FILE_STALE_UPLOAD_MS = 10 * 60 * 1000;

/** Detects supported images from bytes instead of trusting a filename or browser MIME type. */
export function detectChatImage(bytes: Uint8Array): ChatImage['mimeType'] {
  const data = Buffer.from(bytes);
  if (!data.length || data.length > CHAT_IMAGE_MAX_BYTES)
    throw new HearthRuntimeError('CHAT_IMAGE_SIZE', 'Images must be between 1 byte and 10 MiB.');
  if (data.subarray(0, 8).equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])))
    return 'image/png';
  if (data[0] === 255 && data[1] === 216 && data[2] === 255) return 'image/jpeg';
  if (/^GIF8[79]a$/.test(data.subarray(0, 6).toString('ascii'))) return 'image/gif';
  if (
    data.subarray(0, 4).toString('ascii') === 'RIFF' &&
    data.subarray(8, 12).toString('ascii') === 'WEBP'
  )
    return 'image/webp';
  throw new HearthRuntimeError('CHAT_IMAGE_TYPE', 'Choose a PNG, JPEG, GIF, or WebP image.');
}

/** Recognizes Provider-supported image bytes without treating other files as an error. */
function sniffChatImage(bytes: Uint8Array): ChatImage['mimeType'] | undefined {
  const data = Buffer.from(bytes);
  if (data.subarray(0, 8).equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])))
    return 'image/png';
  if (data[0] === 255 && data[1] === 216 && data[2] === 255) return 'image/jpeg';
  if (/^GIF8[79]a$/.test(data.subarray(0, 6).toString('ascii'))) return 'image/gif';
  if (
    data.subarray(0, 4).toString('ascii') === 'RIFF' &&
    data.subarray(8, 12).toString('ascii') === 'WEBP'
  )
    return 'image/webp';
  return undefined;
}

const FILE_MIME_TYPES: Record<string, string> = {
  '.csv': 'text/csv',
  '.html': 'text/html',
  '.json': 'application/json',
  '.md': 'text/markdown',
  '.pdf': 'application/pdf',
  '.txt': 'text/plain',
  '.xml': 'application/xml',
  '.zip': 'application/zip',
};

function fileMimeType(name: string): string {
  return FILE_MIME_TYPES[extname(name).toLowerCase()] ?? 'application/octet-stream';
}

function safeFileName(path: string): string {
  const name = basename(path)
    .replace(/[^\p{L}\p{N}._ -]/gu, '_')
    .trim();
  return name && name !== '.' && name !== '..' ? name.slice(0, 255) : 'upload';
}

/** Owns conversation-scoped attachments; caller-provided names never become filesystem paths. */
export class ChatAttachments {
  private readonly root: string;
  private readonly accessedDirectories = new Set<string>();
  private readonly chunkQueue = new KeyedOperationQueue<string>();
  private readonly chunkUploads = new Map<
    string,
    { name: string; totalBytes: number; offset: number }
  >();
  private readonly pendingUploads = new Map<string, ReturnType<typeof setTimeout>>();

  constructor(root: string) {
    this.root = root;
  }

  /** Stages bounded, ordered chunks and applies the same validation as native imports. */
  receiveChunk(input: ChatAttachmentUploadInput): Promise<ChatAttachmentImportResult | null> {
    const directory = this.uploadDirectory(input.threadId, input.uploadId);
    return this.chunkQueue.enqueue(directory, async () => {
      const bytes = Buffer.from(input.data, 'base64');
      if (bytes.length > 256 * 1024 || bytes.toString('base64') !== input.data)
        throw new HearthRuntimeError('CHAT_UPLOAD_DATA', 'Invalid attachment chunk.');
      let upload = this.chunkUploads.get(directory);
      if (!upload) {
        if (input.offset !== 0 || this.chunkUploads.size >= 8)
          throw new HearthRuntimeError('CHAT_UPLOAD_STATE', 'Attachment upload cannot start.');
        upload = { name: safeFileName(input.name), totalBytes: input.totalBytes, offset: 0 };
        await mkdir(directory, { recursive: true, mode: 0o700 });
        const handle = await open(join(directory, upload.name), 'wx', 0o600);
        await handle.close();
        this.chunkUploads.set(directory, upload);
      }
      try {
        if (
          upload.name !== safeFileName(input.name) ||
          upload.totalBytes !== input.totalBytes ||
          upload.offset !== input.offset ||
          input.offset + bytes.length > input.totalBytes ||
          (!input.finish && bytes.length === 0)
        )
          throw new HearthRuntimeError(
            'CHAT_UPLOAD_STATE',
            'Attachment chunks must be ordered and consistent.',
          );
        const path = join(directory, upload.name);
        const handle = await open(path, constants.O_WRONLY | (constants.O_NOFOLLOW ?? 0));
        try {
          const info = await handle.stat();
          if (!info.isFile() || info.size !== input.offset)
            throw new HearthRuntimeError('CHAT_UPLOAD_STATE', 'Attachment staging file changed.');
          let written = 0;
          while (written < bytes.length) {
            const result = await handle.write(
              bytes,
              written,
              bytes.length - written,
              input.offset + written,
            );
            if (!result.bytesWritten) throw new Error('Failed to stage attachment.');
            written += result.bytesWritten;
          }
        } finally {
          await handle.close();
        }
        upload.offset += bytes.length;
        this.refreshPendingUpload(directory);
        if (!input.finish) return null;
        if (upload.offset !== input.totalBytes)
          throw new HearthRuntimeError('CHAT_UPLOAD_STATE', 'Attachment upload is incomplete.');
        const result = await this.importPaths(input.threadId, [path], input.imageCapacity);
        this.clearPendingUpload(directory);
        this.chunkUploads.delete(directory);
        await rm(directory, { recursive: true, force: true });
        return result;
      } catch (error) {
        this.clearPendingUpload(directory);
        this.chunkUploads.delete(directory);
        await rm(directory, { recursive: true, force: true });
        throw error;
      }
    });
  }

  /** Derives a safe directory even when a persisted Thread identifier is not a UUID. */
  private directory(threadId: ThreadId, protect = true): string {
    const directory = join(this.root, createHash('sha256').update(threadId).digest('hex'));
    if (protect) this.accessedDirectories.add(directory);
    return directory;
  }

  private fileDirectory(threadId: ThreadId, id: string): string {
    return join(this.directory(threadId), 'files', ChatFileSchema.shape.id.parse(id));
  }

  private uploadDirectory(threadId: ThreadId, id: string): string {
    return join(this.directory(threadId), 'uploads', ChatFileSchema.shape.id.parse(id));
  }

  private schedulePendingUploadCleanup(path: string, delayMs: number): void {
    const previous = this.pendingUploads.get(path);
    if (previous) clearTimeout(previous);
    const timer = setTimeout(() => {
      this.pendingUploads.delete(path);
      this.chunkUploads.delete(path);
      void rm(path, { recursive: true, force: true }).catch(() => undefined);
    }, delayMs);
    timer.unref?.();
    this.pendingUploads.set(path, timer);
  }

  /** Refreshes cleanup while a staged file is making progress. */
  private refreshPendingUpload(path: string): void {
    this.schedulePendingUploadCleanup(path, CHAT_FILE_STALE_UPLOAD_MS);
  }

  private clearPendingUpload(path: string): void {
    const timer = this.pendingUploads.get(path);
    if (timer) clearTimeout(timer);
    this.pendingUploads.delete(path);
  }

  /** Copies without buffering the whole file and rejects sources that change during import. */
  private async copyFileInChunks(
    source: string,
    destination: string,
    expectedBytes: number,
    onProgress: () => void,
  ): Promise<void> {
    const sourceHandle = await open(source, 'r');
    let destinationHandle: Awaited<ReturnType<typeof open>> | undefined;
    const buffer = Buffer.allocUnsafe(CHAT_FILE_COPY_CHUNK_BYTES);
    let offset = 0;
    try {
      destinationHandle = await open(destination, 'wx', 0o600);
      while (offset < expectedBytes) {
        const requestedBytes = Math.min(buffer.length, expectedBytes - offset);
        const { bytesRead } = await sourceHandle.read(buffer, 0, requestedBytes, offset);
        if (!bytesRead) break;
        let written = 0;
        while (written < bytesRead) {
          const result = await destinationHandle.write(
            buffer,
            written,
            bytesRead - written,
            offset + written,
          );
          if (!result.bytesWritten) throw new Error('Failed to write the selected file.');
          written += result.bytesWritten;
        }
        offset += bytesRead;
        onProgress();
        await new Promise<void>((resolve) => setImmediate(resolve));
      }
      const current = await sourceHandle.stat();
      if (offset !== expectedBytes || current.size !== expectedBytes)
        throw new HearthRuntimeError(
          'CHAT_FILE_CHANGED',
          'The selected file changed while it was being attached.',
        );
    } finally {
      await Promise.allSettled([
        sourceHandle.close(),
        ...(destinationHandle ? [destinationHandle.close()] : []),
      ]);
    }
  }

  /** Writes a validated image before exposing its durable identifier to the Composer. */
  async import(threadId: ThreadId, name: string, base64: string): Promise<ChatImage> {
    if (base64.length > Math.ceil(CHAT_IMAGE_MAX_BYTES / 3) * 4)
      throw new HearthRuntimeError('CHAT_IMAGE_SIZE', 'Images must be between 1 byte and 10 MiB.');
    const bytes = Buffer.from(base64, 'base64');
    // Canonical round-trip validation avoids regex stack exhaustion on large clipboard payloads.
    if (bytes.toString('base64') !== base64)
      throw new HearthRuntimeError('CHAT_IMAGE_ENCODING', 'Invalid image encoding.');
    return this.importImageBytes(threadId, name, bytes);
  }

  /** Imports a bounded regular image from native history without following file symlinks. */
  async importHistoryImage(threadId: ThreadId, name: string, path: string): Promise<ChatImage> {
    if (!isAbsolute(path) || basename(path) !== name)
      throw new HearthRuntimeError('CHAT_IMAGE_PATH', 'Invalid historical image path.');
    const handle = await open(
      path,
      constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
    );
    try {
      const info = await handle.stat();
      if (!info.isFile() || info.size < 1 || info.size > CHAT_IMAGE_MAX_BYTES)
        throw new HearthRuntimeError('CHAT_IMAGE_SIZE', 'Invalid historical image size or type.');
      // Reading at most the limit also bounds memory if the source grows after stat.
      const bytes = Buffer.alloc(info.size);
      let offset = 0;
      while (offset < bytes.length) {
        const result = await handle.read(bytes, offset, bytes.length - offset, offset);
        if (!result.bytesRead) break;
        offset += result.bytesRead;
      }
      const after = await handle.stat();
      if (offset !== bytes.length || after.size !== info.size || after.mtimeMs !== info.mtimeMs)
        throw new HearthRuntimeError(
          'CHAT_IMAGE_CHANGED',
          'Historical image changed during import.',
        );
      return await this.importImageBytes(threadId, name, bytes);
    } finally {
      await handle.close();
    }
  }

  private async importImageBytes(
    threadId: ThreadId,
    name: string,
    bytes: Uint8Array,
  ): Promise<ChatImage> {
    const image = ChatImageSchema.parse({
      id: randomUUID(),
      name,
      mimeType: detectChatImage(bytes),
      sizeBytes: bytes.length,
    });
    await mkdir(this.directory(threadId), { recursive: true });
    await writeFile(join(this.directory(threadId), image.id), bytes, { flag: 'wx', mode: 0o600 });
    return image;
  }

  /** Copies a native selection into conversation-owned storage before exposing metadata. */
  async importPaths(
    threadId: ThreadId,
    paths: readonly string[],
    imageCapacity: number,
  ): Promise<ChatAttachmentImportResult> {
    const pending = await Promise.all(
      paths.map(async (path) => {
        const info = await stat(path);
        if (!info.isFile())
          throw new HearthRuntimeError('CHAT_FILE_TYPE', 'Choose regular files, not directories.');
        if (info.size > CHAT_FILE_MAX_BYTES)
          throw new HearthRuntimeError('CHAT_FILE_SIZE', 'Files must be no larger than 50 MiB.');
        const handle = await open(path, 'r');
        try {
          const header = Buffer.alloc(Math.min(12, info.size));
          if (header.length) await handle.read(header, 0, header.length, 0);
          const imageType = sniffChatImage(header);
          if (imageType && info.size > CHAT_IMAGE_MAX_BYTES)
            throw new HearthRuntimeError(
              'CHAT_IMAGE_SIZE',
              'Images must be between 1 byte and 10 MiB.',
            );
          return { path, info, imageType, name: safeFileName(path) };
        } finally {
          await handle.close();
        }
      }),
    );
    if (pending.filter((item) => Boolean(item.imageType)).length > imageCapacity)
      throw new HearthRuntimeError('CHAT_IMAGE_COUNT', 'Attach up to 8 images.');
    const images: ChatImage[] = [];
    const files: ChatFile[] = [];
    const created: string[] = [];
    try {
      for (const item of pending) {
        if (item.imageType) {
          const image = await this.importImageBytes(threadId, item.name, await readFile(item.path));
          images.push(image);
          created.push(join(this.directory(threadId), image.id));
          continue;
        }
        const file = ChatFileSchema.parse({
          id: randomUUID(),
          name: item.name,
          mimeType: fileMimeType(item.name),
          sizeBytes: item.info.size,
        });
        const uploadDirectory = this.uploadDirectory(threadId, file.id);
        const directory = this.fileDirectory(threadId, file.id);
        await mkdir(uploadDirectory, { recursive: true });
        this.refreshPendingUpload(uploadDirectory);
        const destination = join(uploadDirectory, file.name);
        try {
          await this.copyFileInChunks(item.path, destination, file.sizeBytes, () =>
            this.refreshPendingUpload(uploadDirectory),
          );
          await chmod(destination, 0o600);
          this.clearPendingUpload(uploadDirectory);
          await mkdir(join(this.directory(threadId), 'files'), { recursive: true });
          await rename(uploadDirectory, directory);
        } catch (error) {
          this.clearPendingUpload(uploadDirectory);
          await rm(uploadDirectory, { recursive: true, force: true });
          throw error;
        }
        files.push(file);
        created.push(directory);
      }
      return { images, files };
    } catch (error) {
      await Promise.all(created.map((path) => rm(path, { recursive: true, force: true })));
      throw error;
    }
  }

  /** Copies owned assets so deleting another conversation cannot break this document. */
  async cloneDocument(
    source: ThreadId,
    target: ThreadId,
    document?: ChatDraftDocument,
    copies?: { images: Map<string, Promise<ChatImage>>; files: Map<string, Promise<ChatFile>> },
  ): Promise<ChatDraftDocument | undefined> {
    if (!document) return undefined;
    const images: ChatImage[] = [];
    const files: ChatFile[] = [];
    // Serialize within a document to bound image decoding and file-copy memory.
    for (const image of document.images) {
      const key = JSON.stringify([source, target, image.id]);
      let copy = copies?.images.get(key);
      if (!copy) {
        copy = this.read(source, image.id).then((bytes) =>
          this.import(target, image.name, bytes.data),
        );
        copies?.images.set(key, copy);
      }
      images.push(await copy);
    }
    for (const file of document.files ?? []) {
      const key = JSON.stringify([source, target, file.id]);
      let copy = copies?.files.get(key);
      if (!copy) {
        copy = this.resolveFiles(source, [file]).then(async ([resolved]) => {
          const imported = await this.importPaths(target, [resolved!.path], 0);
          const result = imported.files?.[0];
          if (!result)
            throw new HearthRuntimeError(
              'CHAT_FILE_UNAVAILABLE',
              'The attachment could not be copied.',
            );
          return result;
        });
        copies?.files.set(key, copy);
      }
      files.push(await copy);
    }
    const imageIds = new Map(document.images.map((image, index) => [image.id, images[index]!.id]));
    const contexts = document.contexts.map((context) =>
      context.browserAnnotation?.imageId && imageIds.has(context.browserAnnotation.imageId)
        ? {
            ...context,
            browserAnnotation: {
              ...context.browserAnnotation,
              imageId: imageIds.get(context.browserAnnotation.imageId)!,
            },
          }
        : context,
    );
    return { ...document, contexts, images, files: document.files ? files : undefined };
  }

  /** Resolves only files owned by the requested conversation and ignores Renderer-supplied paths. */
  async resolveFiles(
    threadId: ThreadId,
    files: readonly ChatFile[],
  ): Promise<Array<{ file: ChatFile; path: string }>> {
    return Promise.all(
      files.map(async ({ id }) => {
        const directory = this.fileDirectory(threadId, id);
        const entries = await readdir(directory, { withFileTypes: true });
        const entry = entries.find((candidate) => candidate.isFile());
        if (!entry)
          throw new HearthRuntimeError('CHAT_FILE_UNAVAILABLE', 'An attached file is unavailable.');
        const path = join(directory, entry.name);
        const info = await stat(path);
        return {
          path,
          file: ChatFileSchema.parse({
            id,
            name: entry.name,
            mimeType: fileMimeType(entry.name),
            sizeBytes: info.size,
          }),
        };
      }),
    );
  }

  /** Resolves only an image owned by the requested conversation. */
  async read(threadId: ThreadId, id: string): Promise<ProviderImageInput> {
    ChatImageSchema.shape.id.parse(id);
    const bytes = await readFile(join(this.directory(threadId), id));
    return { mimeType: detectChatImage(bytes), data: bytes.toString('base64') };
  }

  /** Removes only old unreferenced owned files, allowing a day for unflushed imports to settle. */
  async collect(
    references: Array<{ threadId: ThreadId; imageIds: string[]; fileIds: string[] }>,
    options: { signal?: AbortSignal; unchanged?: () => boolean } = {},
  ): Promise<void> {
    const cutoff = Date.now();
    const valid = () => !options.signal?.aborted && (options.unchanged?.() ?? true);
    // Claim a candidate in the same event-loop turn as the last revision/access check.
    // Only the atomic rename is synchronous; recursive deletion stays off the event loop.
    const remove = async (path: string, directory: string) => {
      if (!valid() || this.accessedDirectories.has(directory)) return;
      const quarantine = join(this.root, `.gc-${randomUUID()}`);
      try {
        renameSync(path, quarantine);
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code === 'ENOENT') return;
        throw error;
      }
      this.clearPendingUpload(path);
      await rm(quarantine, { recursive: true, force: true });
    };
    const retainedImages = new Set<string>();
    const retainedFiles = new Set<string>();
    for (let index = 0; index < references.length; index++) {
      if (!valid()) return;
      const { threadId, imageIds, fileIds } = references[index]!;
      const directory = this.directory(threadId, false);
      for (const id of imageIds) retainedImages.add(join(directory, id));
      for (const id of fileIds) retainedFiles.add(join(directory, 'files', id));
      if (index % 64 === 63) await new Promise<void>((resolve) => setImmediate(resolve));
    }
    if (!valid()) return;
    const directories = await readdir(this.root, { withFileTypes: true }).catch(
      (error: NodeJS.ErrnoException) => {
        if (error.code === 'ENOENT') return [];
        throw error;
      },
    );
    for (const directory of directories) {
      if (!valid()) return;
      if (/^\.gc-[a-f0-9-]{36}$/.test(directory.name)) {
        await rm(join(this.root, directory.name), { recursive: true, force: true });
        continue;
      }
      if (!directory.isDirectory() || !/^[a-f0-9]{64}$/.test(directory.name)) continue;
      const threadDirectory = join(this.root, directory.name);
      if (this.accessedDirectories.has(threadDirectory)) continue;
      await new Promise<void>((resolve) => setImmediate(resolve));
      for (const entry of await readdir(threadDirectory, { withFileTypes: true })) {
        if (!valid()) return;
        if (entry.name === 'uploads' && entry.isDirectory()) {
          for (const upload of await readdir(join(threadDirectory, 'uploads'), {
            withFileTypes: true,
          })) {
            if (!upload.isDirectory() || !ChatFileSchema.shape.id.safeParse(upload.name).success)
              continue;
            const path = join(threadDirectory, 'uploads', upload.name);
            if (this.chunkUploads.has(path)) continue;
            const remainingMs = (await stat(path)).mtimeMs + CHAT_FILE_STALE_UPLOAD_MS - cutoff;
            if (
              !valid() ||
              this.accessedDirectories.has(threadDirectory) ||
              this.chunkUploads.has(path)
            )
              continue;
            if (remainingMs <= 0) {
              await remove(path, threadDirectory);
            } else {
              this.schedulePendingUploadCleanup(path, remainingMs);
            }
          }
          continue;
        }
        if (entry.name === 'files' && entry.isDirectory()) {
          for (const fileDirectory of await readdir(join(threadDirectory, 'files'), {
            withFileTypes: true,
          })) {
            if (
              !fileDirectory.isDirectory() ||
              !ChatFileSchema.shape.id.safeParse(fileDirectory.name).success
            )
              continue;
            const path = join(threadDirectory, 'files', fileDirectory.name);
            if (!retainedFiles.has(path) && (await stat(path)).mtimeMs < cutoff - 86_400_000)
              await remove(path, threadDirectory);
          }
          continue;
        }
        if (!entry.isFile() || !ChatImageSchema.shape.id.safeParse(entry.name).success) continue;
        const path = join(threadDirectory, entry.name);
        if (!retainedImages.has(path) && (await stat(path)).mtimeMs < cutoff - 86_400_000)
          await remove(path, threadDirectory);
      }
    }
  }
}
