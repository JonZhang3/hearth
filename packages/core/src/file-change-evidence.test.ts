import { expect, test } from 'bun:test';
import type { ChatActivity } from '@hearth/contracts';
import { meaningfulFileDiffs, visibleFileChangeActivities } from './file-change-evidence';

test('distinguishes notification paths, unchanged contents and metadata-only changes', () => {
  expect(
    meaningfulFileDiffs([
      { file: 'a' },
      { file: 'b', before: 'same', after: 'same', additions: 1 },
    ]),
  ).toEqual([]);
  expect(
    meaningfulFileDiffs([
      { file: 'empty', status: 'added' },
      { file: 'mode', patch: 'old mode 100644\nnew mode 100755\n' },
    ]),
  ).toHaveLength(2);
});

test('legacy cumulative summaries replace rather than append and never inherit a turn', () => {
  const activity = (id: string, session: string, diff: unknown[]) =>
    ({
      id,
      threadId: 'thread',
      turnId: 'wrong',
      logicalTurnId: 'wrong',
      eventType: 'opencode.diff.updated',
      updatedAt: id,
      payload: { properties: { sessionID: session, diff } },
    }) as unknown as ChatActivity;
  const first = activity('1', 'native', [{ file: 'a', additions: 1 }]);
  const latest = activity('2', 'native', [{ file: 'b', additions: 2 }]);
  const other = activity('3', 'other', [{ file: 'c', additions: 1 }]);
  const visible = visibleFileChangeActivities([first, latest, other]);
  expect(visible.map((a) => a.id)).toEqual(['2', '3']);
  expect(visible.every((a) => a.turnId === undefined && a.logicalTurnId === undefined)).toBe(true);
  expect(visibleFileChangeActivities([first, latest, activity('4', 'native', [])])).toEqual([]);
});
