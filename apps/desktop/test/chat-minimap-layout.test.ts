import { expect, test } from 'bun:test';
import { ChatActivitySchema, ChatMessageSchema } from '@hearth/contracts';
import type { ChatTimelineRow } from '../src/renderer/features/chat/chat-timeline';
import {
  buildMinimapLayout,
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

test('long history preserves every question in an independently scrollable rail', () => {
  const rows = Array.from({ length: 100 }, (_, i) => message(i));
  const measurements = rows.map((_, i) => ({ start: 100 + i * 100, end: 190 + i * 100 }));
  const layout = buildMinimapLayout(rows, measurements, 550);
  expect(layout.height).toBe(1000);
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
  expect(after.height).toBe(before.height);
  expect(after.groups.map((group) => group.position)).toEqual(
    before.groups.map((group) => group.position),
  );
});

test('short viewports preserve individual question targets and fixed spacing', () => {
  const rows = Array.from({ length: 6 }, (_, i) => message(i));
  const layout = buildMinimapLayout(
    rows,
    rows.map((_, i) => ({ start: i * 5, end: i * 5 + 2 })),
    20,
  );
  expect(layout.groups.flatMap((group) => group.anchors).map((anchor) => anchor.index)).toEqual([
    0, 1, 2, 3, 4, 5,
  ]);
  for (let index = 1; index < layout.groups.length; index++)
    expect(layout.groups[index]!.hitStart - layout.groups[index - 1]!.hitStart).toBe(10);
});

test('tool activity and collapsed replies do not change question spacing', () => {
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
  const layout = buildMinimapLayout([message(1), fold, message(2)], [], 800);
  const expanded = buildMinimapLayout(
    [message(1), tool, message(3, 'assistant'), message(2)],
    [],
    800,
  );
  expect(layout.height).toBe(expanded.height);
  expect(layout.groups.map((group) => group.position)).toEqual(
    expanded.groups.map((group) => group.position),
  );
});

test('long history never merges question targets', () => {
  const rows = Array.from({ length: 1000 }, (_, i) => message(i));
  const layout = buildMinimapLayout(
    rows,
    rows.map((_, i) => ({ start: i * 92, end: (i + 1) * 92 })),
    600,
  );
  expect(layout.groups).toHaveLength(rows.length);
  expect(layout.groups.flatMap((group) => group.anchors)).toHaveLength(rows.length);
  const gap = layout.groups[1]!.position - layout.groups[0]!.position;
  for (let index = 2; index < layout.groups.length; index++)
    expect(layout.groups[index]!.position - layout.groups[index - 1]!.position).toBeCloseTo(gap);
  expect(buildMinimapLayout([message(0, 'assistant')], [], 800).groups).toEqual([]);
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
  expect(minimapContentPosition(layout, 120, 9000)).toBe(5);
  expect(minimapContentPosition(layout, 4120, 9000)).toBe(7.5);
  expect(minimapContentPosition(layout, 8120, 9000)).toBe(10);
  expect(minimapContentPosition(layout, 9000, 9000)).toBe(20);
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

test('uneven turns produce equal question spacing', () => {
  const rows = [
    message(0),
    message(1, 'assistant'),
    message(2, 'assistant'),
    message(3),
    message(4),
    message(5, 'assistant'),
    message(6),
  ];
  const layout = buildMinimapLayout(rows, [], 600);
  const gaps = layout.groups
    .slice(1)
    .map((group, index) => group.position - layout.groups[index]!.position);
  expect(new Set(gaps).size).toBe(1);
  expect(layout.groups.map((group) => group.anchors[0]!.index)).toEqual([0, 3, 4, 6]);
});
