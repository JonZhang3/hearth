import {
  CHAT_IMAGE_MAX_BYTES,
  type ChatAttachmentImportResult,
  type ThreadId,
} from '@hearth/contracts';

/** Clipboard images have no native path; ordinary files use the existing native import bridge. */
export async function importChatPastedAttachments(
  threadId: ThreadId,
  files: readonly File[],
  imageCapacity: number,
  imageLimitMessage: string,
): Promise<ChatAttachmentImportResult> {
  const images = files.filter((file) => file.type.startsWith('image/'));
  const ordinaryFiles = files.filter((file) => !file.type.startsWith('image/'));
  if (images.length > imageCapacity || images.some((file) => file.size > CHAT_IMAGE_MAX_BYTES))
    throw new Error(imageLimitMessage);
  const imported = ordinaryFiles.length
    ? await window.hearth.chat.importAttachments(
        threadId,
        ordinaryFiles,
        imageCapacity - images.length,
      )
    : ({ images: [], files: [] } as ChatAttachmentImportResult);
  for (const file of images) {
    const data = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result).split(',')[1] ?? '');
      reader.onerror = () => reject(reader.error);
      reader.readAsDataURL(file);
    });
    const result = await window.hearth.chat.action(threadId, {
      action: 'image.import',
      name: file.name || 'image',
      data,
    });
    if (result.action === 'image.import') imported.images.push(result.image);
  }
  return imported;
}
