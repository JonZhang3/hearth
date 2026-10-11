import { randomUUID } from 'node:crypto';
import { open } from 'node:fs/promises';
import { basename, isAbsolute } from 'node:path';
import {
  CHAT_FILE_MAX_BYTES,
  ChatAttachmentImportResultSchema,
  type ChatAttachmentImportResult,
  type ThreadId,
} from '@hearth/contracts';
import type { RemoteRpcClient } from './remote-rpc-client.ts';
import { HearthRuntimeError } from './errors.ts';

/** Reads only desktop-selected files and sends bytes to the conversation's owning host. */
export async function uploadRemoteAttachments(
  relay: Pick<RemoteRpcClient, 'request'>,
  input: { threadId: ThreadId; paths: string[]; imageCapacity: number },
): Promise<ChatAttachmentImportResult> {
  const result: ChatAttachmentImportResult = { images: [], files: [] };
  for (const path of input.paths) {
    if (!isAbsolute(path))
      throw new HearthRuntimeError('CHAT_FILE_PATH', 'Choose an absolute native file path.');
    const handle = await open(path, 'r');
    try {
      const info = await handle.stat();
      if (!info.isFile() || info.size > CHAT_FILE_MAX_BYTES)
        throw new HearthRuntimeError(
          'CHAT_FILE_SIZE',
          'Choose a regular file no larger than 50 MiB.',
        );
      const uploadId = randomUUID();
      const buffer = Buffer.allocUnsafe(256 * 1024);
      let offset = 0;
      do {
        const { bytesRead } = await handle.read(
          buffer,
          0,
          Math.min(buffer.length, info.size - offset),
          offset,
        );
        if (!bytesRead && offset < info.size)
          throw new HearthRuntimeError(
            'CHAT_FILE_CHANGED',
            'The selected file changed during upload.',
          );
        const finish = offset + bytesRead === info.size;
        if (finish) {
          const after = await handle.stat();
          if (
            after.size !== info.size ||
            after.mtimeMs !== info.mtimeMs ||
            after.ctimeMs !== info.ctimeMs
          )
            throw new HearthRuntimeError(
              'CHAT_FILE_CHANGED',
              'The selected file changed during upload.',
            );
        }
        const imported = await relay.request(
          'chat.attachments.upload',
          {
            threadId: input.threadId,
            uploadId,
            name: basename(path).slice(0, 255),
            totalBytes: info.size,
            offset,
            data: buffer.subarray(0, bytesRead).toString('base64'),
            finish,
            imageCapacity: Math.max(0, input.imageCapacity - result.images.length),
          },
          { id: `${uploadId}:${offset}`, timeoutMs: 120_000 },
        );
        offset += bytesRead;
        if (finish) {
          const attachment = ChatAttachmentImportResultSchema.parse(imported);
          result.images.push(...attachment.images);
          result.files.push(...attachment.files);
          break;
        }
      } while (offset < info.size);
    } finally {
      await handle.close();
    }
  }
  return result;
}
