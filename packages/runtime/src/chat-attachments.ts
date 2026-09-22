import { createHash, randomUUID } from 'node:crypto';
import { mkdir, readFile, readdir, stat, unlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import {
  CHAT_IMAGE_MAX_BYTES,
  ChatImageSchema,
  type ChatImage,
  type ProviderImageInput,
  type ThreadId,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';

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

/** Owns conversation-scoped image files; caller-provided names never become filesystem paths. */
export class ChatAttachments {
  private readonly root: string;
  constructor(root: string) {
    this.root = root;
  }

  /** Derives a safe directory even when a persisted Thread identifier is not a UUID. */
  private directory(threadId: ThreadId): string {
    return join(this.root, createHash('sha256').update(threadId).digest('hex'));
  }

  /** Writes a validated image before exposing its durable identifier to the Composer. */
  async import(threadId: ThreadId, name: string, base64: string): Promise<ChatImage> {
    if (!/^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/.test(base64))
      throw new HearthRuntimeError('CHAT_IMAGE_ENCODING', 'Invalid image encoding.');
    const bytes = Buffer.from(base64, 'base64');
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

  /** Resolves only an image owned by the requested conversation. */
  async read(threadId: ThreadId, id: string): Promise<ProviderImageInput> {
    ChatImageSchema.shape.id.parse(id);
    const bytes = await readFile(join(this.directory(threadId), id));
    return { mimeType: detectChatImage(bytes), data: bytes.toString('base64') };
  }

  /** Removes only old unreferenced owned files, allowing a day for unflushed imports to settle. */
  async collect(references: Array<{ threadId: ThreadId; imageIds: string[] }>): Promise<void> {
    const retained = new Set(
      references.flatMap(({ threadId, imageIds }) =>
        imageIds.map((id) => join(this.directory(threadId), id)),
      ),
    );
    const directories = await readdir(this.root, { withFileTypes: true }).catch(
      (error: NodeJS.ErrnoException) => {
        if (error.code === 'ENOENT') return [];
        throw error;
      },
    );
    for (const directory of directories) {
      if (!directory.isDirectory() || !/^[a-f0-9]{64}$/.test(directory.name)) continue;
      for (const entry of await readdir(join(this.root, directory.name), { withFileTypes: true })) {
        if (!entry.isFile() || !ChatImageSchema.shape.id.safeParse(entry.name).success) continue;
        const path = join(this.root, directory.name, entry.name);
        if (!retained.has(path) && (await stat(path)).mtimeMs < Date.now() - 86_400_000)
          await unlink(path);
      }
    }
  }
}
