import { describe, expect, test } from 'bun:test';
import {
  ChatActivitySchema,
  ProviderToolActivityPayloadSchema,
  ThreadIdSchema,
  TurnIdSchema,
} from '@hearth/contracts';
import {
  parseChatDiffLines,
  resolveChatToolFileChanges,
  summarizeChatDiff,
} from '../src/renderer/features/chat/chat-tool-diff';

describe('Chat tool diff presentation', () => {
  test('retains path-aware native file changes and computes compact statistics', () => {
    const tool = ProviderToolActivityPayloadSchema.parse({
      toolName: 'fileChange',
      toolCallId: 'change-1',
      itemType: 'file-change',
      action: 'edit',
      status: 'completed',
      changedFiles: ['src/app.ts'],
      detail: '@@ -4,2 +4,2 @@\n-old\n+new\n context',
      data: {
        item: { changes: [{ path: 'src/app.ts', diff: '@@ -4,2 +4,2 @@\n-old\n+new\n context' }] },
      },
    });
    const activity = ChatActivitySchema.parse({
      id: 'activity-1',
      threadId: ThreadIdSchema.parse('thread-1'),
      turnId: TurnIdSchema.parse('turn-1'),
      kind: 'diff',
      eventType: 'item.completed',
      status: 'done',
      title: 'Changed files',
      payload: tool,
      createdAt: '2026-09-15T00:00:00.000Z',
      updatedAt: '2026-09-15T00:00:00.000Z',
    });

    const changes = resolveChatToolFileChanges(activity, tool);
    expect(changes).toEqual([
      { path: 'src/app.ts', diff: '@@ -4,2 +4,2 @@\n-old\n+new\n context' },
    ]);
    expect(summarizeChatDiff(changes[0]!.diff)).toEqual({ additions: 1, deletions: 1 });
    expect(parseChatDiffLines(changes[0]!.diff)).toEqual([
      { kind: 'meta', content: '@@ -4,2 +4,2 @@' },
      { kind: 'deletion', content: '-old', oldLine: 4 },
      { kind: 'addition', content: '+new', newLine: 4 },
      { kind: 'context', content: ' context', oldLine: 5, newLine: 5 },
    ]);
  });

  test('keeps no-newline markers outside source line accounting', () => {
    expect(parseChatDiffLines('@@ -8 +8 @@\n-old\n\\ No newline at end of file\n+new')).toEqual([
      { kind: 'meta', content: '@@ -8 +8 @@' },
      { kind: 'deletion', content: '-old', oldLine: 8 },
      { kind: 'meta', content: '\\ No newline at end of file' },
      { kind: 'addition', content: '+new', newLine: 8 },
    ]);
  });
});
