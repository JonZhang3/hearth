import { describe, expect, test } from 'bun:test';
import type { GitFileArea, GitFileChange } from '@hearth/contracts';

import { getClosingChangeRowOffsets } from '../src/renderer/features/source-control/source-control-change-motion';
import { projectSourceControlRows } from '../src/renderer/features/source-control/source-control-tree-model';

const entries: GitFileChange[] = [
  { area: 'unstaged', path: 'src/a.ts', status: 'modified' },
  { area: 'unstaged', path: 'src/b.ts', status: 'modified' },
  { area: 'untracked', path: 'new.ts', status: 'unknown' },
  { area: 'staged', path: 'staged.ts', status: 'modified' },
];

describe('Changes concurrent collapse geometry', () => {
  const longEntries: GitFileChange[] = [
    ...Array.from({ length: 30 }, (_, index): GitFileChange => ({
      area: 'conflict',
      path: `conflict-${index}.ts`,
      status: 'modified',
    })),
    ...Array.from({ length: 25 }, (_, index): GitFileChange => ({
      area: 'unstaged',
      path: `unstaged-${index}.ts`,
      status: 'modified',
    })),
    ...Array.from({ length: 2 }, (_, index): GitFileChange => ({
      area: 'staged',
      path: `staged-${index}.ts`,
      status: 'modified',
    })),
  ];

  for (const mode of ['tree', 'list'] as const) {
    for (const scenario of [
      {
        name: 'clamps the surviving top-row anchor',
        scrollTop: 992,
        height: 320,
        finalScrollTop: 800,
      },
      {
        name: 'clamps when the top-row anchor exits',
        scrollTop: 1027,
        height: 320,
        finalScrollTop: 800,
      },
      {
        name: 'preserves a surviving anchor and its fractional row offset',
        scrollTop: 1827,
        height: 64,
        finalScrollTop: 1027,
      },
      { name: 'keeps an unchanged scroll position', scrollTop: 0, height: 320, finalScrollTop: 0 },
    ]) {
      test(`${mode}: ${scenario.name} without a second movement phase`, () => {
        const rows = projectSourceControlRows(longEntries, mode, new Set(), new Set());
        const closing = new Set<GitFileArea>(['unstaged']);
        const finalRows = projectSourceControlRows(longEntries, mode, new Set(), closing);
        const offsets = getClosingChangeRowOffsets(rows, closing, 32, scenario);

        finalRows.forEach((row, index) => {
          const originalIndex = rows.findIndex((original) => original.id === row.id);
          const animatedTop = originalIndex * 32 - scenario.scrollTop + offsets.get(row.id)!;
          expect(animatedTop).toBe(index * 32 - scenario.finalScrollTop);
        });
        if (scenario.scrollTop === 992) {
          expect(32 * 32 - scenario.finalScrollTop).toBe(224);
          const staged = finalRows.find((row) => row.kind === 'area' && row.area === 'staged')!;
          expect(offsets.get(staged.id)).toBe(-608);
        }
      });
    }

    test(`${mode}: surviving rows reach the final projection before exiting rows are removed`, () => {
      const rows = projectSourceControlRows(entries, mode, new Set(), new Set());
      const closing = new Set<GitFileArea>(['unstaged', 'untracked']);
      const finalRows = projectSourceControlRows(entries, mode, new Set(), closing);
      const offsets = getClosingChangeRowOffsets(rows, closing, 32);

      finalRows.forEach((row, index) => {
        const originalIndex = rows.findIndex((original) => original.id === row.id);
        expect(originalIndex * 32 + offsets.get(row.id)!).toBe(index * 32);
      });
      for (const row of rows) {
        if (row.kind !== 'area' && closing.has(row.area)) {
          expect(offsets.has(row.id)).toBeFalse();
        }
      }
    });
  }

  test('counts only visible descendants of directories that are already collapsed', () => {
    const paths = new Set(['unstaged:src']);
    const rows = projectSourceControlRows(entries, 'tree', paths, new Set());
    const offsets = getClosingChangeRowOffsets(rows, new Set(['unstaged']), 32);
    const untracked = rows.find((row) => row.kind === 'area' && row.area === 'untracked')!;
    expect(offsets.get(untracked.id)).toBe(-32);
  });

  test('reopening one group restores its space while another group continues closing', () => {
    const rows = projectSourceControlRows(entries, 'list', new Set(), new Set());
    const offsets = getClosingChangeRowOffsets(rows, new Set(['untracked']), 32);
    expect(offsets.get('file:unstaged:src/a.ts')).toBe(0);
    const staged = rows.find((row) => row.kind === 'area' && row.area === 'staged')!;
    expect(offsets.get(staged.id)).toBe(-32);
  });
});
