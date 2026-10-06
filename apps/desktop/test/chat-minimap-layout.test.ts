import { expect, test } from 'bun:test';
import { ChatActivitySchema, ChatMessageSchema } from '@hearth/contracts';
import type { ChatTimelineRow } from '../src/renderer/features/chat/chat-timeline';
import {
  buildMinimapLayout,
  minimapRowFailed,
  minimapThumbGeometry,
  minimapContentPosition,
  minimapPointerScrollTop,
} from '../src/renderer/features/chat/chat-minimap-layout';
import { chatMinimapScrollTop } from '../src/renderer/features/chat/chat-scroll';

function message(index: number, role: 'user' | 'assistant' = 'user'): ChatTimelineRow {
  const value = ChatMessageSchema.parse({
    id: `m-${index}`,
    threadId: 'minimap',
    role,
    content: `Question ${index}`,
    status: 'done',
    createdAt: '2026-10-06T00:00:00.000Z',
    updatedAt: '2026-10-06T00:00:00.000Z',
  });
  return {
    id: `message:${value.id}`,
    type: 'message',
    createdAt: value.createdAt,
    ordinal: index,
    value,
    terminal: false,
  };
}

test('all loaded history remains navigable and long history alone fills available space', () => {
  const rows = Array.from({ length: 100 }, (_, i) => message(i));
  const measurements = rows.map((_, i) => ({ start: 100 + i * 100, end: 190 + i * 100 }));
  const layout = buildMinimapLayout(rows, measurements, 550);
  expect(layout.height).toBe(550);
  expect(layout.groups.flatMap((group) => group.anchors).map((anchor) => anchor.index)).toEqual(
    rows.map((_, i) => i),
  );
  expect(layout.groups.at(-1)!.anchors.at(-1)!.number).toBe(100);
  expect(layout.groups.length).toBeGreaterThan(20);
});

test('a long reply does not inflate the distance between two questions or stretch the rail', () => {
  const rows = [message(0), message(1, 'assistant'), message(2)];
  const before = buildMinimapLayout(
    rows,
    [
      { start: 20, end: 40 },
      { start: 40, end: 440 },
      { start: 440, end: 460 },
    ],
    800,
  );
  const after = buildMinimapLayout(
    rows,
    [
      { start: 20, end: 40 },
      { start: 40, end: 8440 },
      { start: 8440, end: 8460 },
    ],
    800,
  );
  expect(before.height).toBe(36);
  expect(after.height).toBe(36);
  expect(before.groups.map((group) => group.position)).toEqual([6, 30]);
  expect(after.groups.map((group) => group.position)).toEqual([6, 30]);
  expect(after.bands.length).toBe(3);
});

test('dense anchors use disjoint hit bins without losing individual questions', () => {
  const rows = Array.from({ length: 6 }, (_, i) => message(i));
  const layout = buildMinimapLayout(
    rows,
    rows.map((_, i) => ({ start: i * 5, end: i * 5 + 2 })),
    20,
  );
  expect(layout.groups.map((group) => group.anchors.length)).toEqual([4, 2]);
  expect(layout.groups.map((group) => group.hitStart)).toEqual([0, 12]);
});

test('collapsed Provider items retain their density and failures remain visible', () => {
  const failed = message(0);
  if (failed.type !== 'message') throw new Error('fixture');
  failed.value.status = 'failed';
  const tool: ChatTimelineRow = {
    id: 'tool',
    type: 'tool-group',
    createdAt: failed.createdAt,
    ordinal: 2,
    live: false,
    members: [],
    values: Array.from({ length: 3 }, (_, index) =>
      ChatActivitySchema.parse({
        id: `read-${index}`,
        threadId: 'minimap',
        kind: 'tool',
        title: 'Read',
        status: 'done',
        eventType: 'item.updated',
        payload: {},
        createdAt: failed.createdAt,
        updatedAt: failed.createdAt,
      }),
    ),
    previewValues: [],
    summary: { actions: [], failed: true },
  };
  const fold: ChatTimelineRow = {
    id: 'fold',
    type: 'turn-fold',
    turnId: 'turn',
    createdAt: failed.createdAt,
    ordinal: 1,
    durationMs: null,
    hidden: [tool, failed],
  };
  expect(minimapRowFailed(fold)).toBe(true);
  expect(minimapRowFailed(tool)).toBe(true);
  const layout = buildMinimapLayout([message(1), fold, message(2)], [], 800);
  expect(layout.height).toBe(72);
  expect(layout.bands.filter((band) => band.kind === 'error').length).toBe(4);
});

test('estimated measurements work and aggregation bounds long-history DOM', () => {
  const rows = Array.from({ length: 1000 }, (_, i) => message(i, 'assistant'));
  const layout = buildMinimapLayout(
    rows,
    rows.map((_, i) => ({ start: i * 92, end: (i + 1) * 92 })),
    600,
  );
  expect(layout.bands.length).toBe(300);
  expect(buildMinimapLayout([message(0)], [], 800).height).toBe(12);
});

test('visible range and dragging use the same nonlinear structural mapping', () => {
  const layout = buildMinimapLayout(
    [message(0), message(1, 'assistant'), message(2)],
    [
      { start: 20, end: 120 },
      { start: 120, end: 8120 },
      { start: 8120, end: 8220 },
    ],
    800,
  );
  expect(minimapContentPosition(layout, 20, 9000)).toBe(0);
  expect(minimapContentPosition(layout, 120, 9000)).toBe(12);
  expect(minimapContentPosition(layout, 4120, 9000)).toBe(18);
  expect(minimapContentPosition(layout, 8120, 9000)).toBe(24);
  expect(minimapContentPosition(layout, 9000, 9000)).toBe(36);
  for (const offset of [0, 80, 2000, 4000, 7000, 8500]) {
    const geometry = minimapThumbGeometry(layout.height, 9000, 500, offset, layout);
    const pointer = geometry.top + geometry.height / 2;
    expect(minimapPointerScrollTop(layout, pointer, 9000, 500, 0.5)).toBeCloseTo(offset, 2);
  }
  expect(minimapPointerScrollTop(layout, -100, 9000, 500, 0.5)).toBe(0);
  expect(minimapPointerScrollTop(layout, 100, 9000, 500, 0.5)).toBe(8500);
});

test('standard scrollbar fallback preserves the minimum thumb and endpoint mapping', () => {
  const geometry = minimapThumbGeometry(600, 100000, 600, 99400);
  expect(geometry.height).toBe(24);
  expect(geometry.top).toBe(576);
  expect(chatMinimapScrollTop(600, 600, geometry.height, 24, 100000, 600)).toBe(99400);
  expect(minimapThumbGeometry(600, 600, 600, 0)).toEqual({ height: 600, top: 0, ratio: 0 });
});
