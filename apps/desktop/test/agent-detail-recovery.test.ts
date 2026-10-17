import { expect, test } from 'bun:test';
import type { ChatAgentDetailSnapshot } from '@hearth/contracts';
import { recoverAgentDetail } from '../src/renderer/features/chat/agent-detail-recovery';

function page(start: number, end: number): ChatAgentDetailSnapshot {
  return {
    agent: { id: 'child' },
    snapshotSequence: 700,
    messages: Array.from({ length: end - start }, (_, index) => ({
      id: String(start + index),
      ordinal: start + index,
      content: 'updated',
    })),
    activities: [],
    page: {
      startCursor: start === end ? null : String(start),
      endCursor: start === end ? null : String(end - 1),
      hasOlder: start > 0,
      hasNewer: false,
    },
  } as unknown as ChatAgentDetailSnapshot;
}

test('recovery fills multiple missed pages and refreshes previously loaded records', async () => {
  const previous = page(0, 10);
  previous.messages[0]!.content = 'stale';
  const cursors: string[] = [];
  const result = await recoverAgentDetail(page(450, 650), previous, async (cursor) => {
    cursors.push(cursor);
    return page(Math.max(0, Number(cursor) - 200), Number(cursor));
  });
  expect(cursors).toEqual(['450', '250', '50']);
  expect(result.messages.map((item) => item.id)).toEqual(
    Array.from({ length: 650 }, (_, index) => String(index)),
  );
  expect(result.messages[0]!.content).toBe('updated');
  expect(result.page?.hasOlder).toBe(false);
});

test('an initially empty detail adopts the tail pagination boundary', async () => {
  const tail = page(450, 650);
  const result = await recoverAgentDetail(tail, page(0, 0), async () => {
    throw new Error('Unexpected history read');
  });
  expect(result).toBe(tail);
  expect(result.page?.startCursor).toBe('450');
  expect(result.page?.hasOlder).toBe(true);
});
