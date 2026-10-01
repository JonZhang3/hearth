import type { ChatDraftDocument } from '@hearth/contracts';

/** Attachments and references are sendable even when there is no visible text. */
export function hasChatDraftContent(content: string, document?: ChatDraftDocument): boolean {
  return Boolean(
    content.trim() ||
    document?.images.length ||
    document?.files?.length ||
    document?.contexts.length,
  );
}
