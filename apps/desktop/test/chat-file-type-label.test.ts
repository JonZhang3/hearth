import { expect, test } from 'bun:test';

import { chatFileTypeLabel } from '../src/renderer/features/chat/chat-file-type-label';

test('uses the attachment extension as a compact uppercase type', () => {
  expect(
    chatFileTypeLabel({
      name: '附件_软件开发项目确认书_补充完整稿.docx',
      mimeType: 'application/octet-stream',
    }),
  ).toBe('DOCX');
  expect(chatFileTypeLabel({ name: 'report.Pdf', mimeType: 'application/pdf' })).toBe('PDF');
});

test('falls back to a stable MIME label or generic file label', () => {
  expect(chatFileTypeLabel({ name: 'README', mimeType: 'text/markdown' })).toBe('MD');
  expect(chatFileTypeLabel({ name: '.env', mimeType: 'application/octet-stream' })).toBe('FILE');
});
