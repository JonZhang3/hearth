import { parseUserAttachmentEnvelope } from '@hearth/core';

export interface UserMentionedFile {
  name: string;
}

export interface UserContentPresentation {
  content: string;
  mentionedFiles: UserMentionedFile[];
  wrapped: boolean;
}

/** Projects attachment metadata into display-only filenames; local paths never enter UI controls. */
export function chatUserContent(content: string): UserContentPresentation {
  const parsed = parseUserAttachmentEnvelope(content);
  let body = parsed.content;
  const mentionedFiles = [...new Set(parsed.mentionedFiles.map((file) => file.name))].map(
    (name) => ({ name }),
  );
  const wrapped = parsed.wrapped;
  // Native Claude history can retain paste markers around otherwise ordinary user text.
  if (body.includes('<pasted_content')) {
    body = body
      .replace(/<pasted_content(?:\s+id="[^"]*")?>\n?/g, '')
      .replace(/\n?<\/pasted_content(?:\s+id="[^"]*")?>/g, '');
  }
  return { content: body, mentionedFiles, wrapped };
}
