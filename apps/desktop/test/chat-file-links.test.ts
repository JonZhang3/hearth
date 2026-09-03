import { describe, expect, test } from 'bun:test';
import { resolveChatFileLink } from '../src/renderer/features/chat/chat-file-links';

describe('Chat file links', () => {
  const workspace = '/Users/jon/Developer/Hearth';

  test('resolves Workspace-relative paths with source positions', () => {
    expect(resolveChatFileLink('packages/ui/src/index.ts:42:7', workspace)).toEqual({
      path: '/Users/jon/Developer/Hearth/packages/ui/src/index.ts',
      relativePath: 'packages/ui/src/index.ts',
      line: 42,
      column: 7,
      openable: true,
    });
  });

  test('supports file URLs and keeps outside-Workspace files non-openable', () => {
    expect(resolveChatFileLink('file:///Users/jon/Other/file.ts#L8C2', workspace)).toEqual({
      path: '/Users/jon/Other/file.ts',
      line: 8,
      column: 2,
      openable: false,
    });
  });

  test('does not reinterpret web links as files', () => {
    expect(resolveChatFileLink('https://example.com/file.ts', workspace)).toBeUndefined();
  });
});
