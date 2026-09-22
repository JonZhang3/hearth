import { describe, expect, test } from 'bun:test';

import {
  ensureNotebookCellId,
  updateNotebookCellOutputsById,
} from '../src/renderer/features/files/notebook-document';

function notebook(cells: Record<string, unknown>[]): string {
  return JSON.stringify({ cells, metadata: {}, nbformat: 4, nbformat_minor: 4 });
}

describe('Notebook document mutations', () => {
  test('assigns a stable Cell ID and upgrades the supported minor format', () => {
    const result = ensureNotebookCellId(
      notebook([{ cell_type: 'code', source: [], outputs: [], execution_count: null }]),
      0,
      () => 'cell-id',
    );
    const parsed = JSON.parse(result.content) as {
      cells: Array<{ id?: string }>;
      nbformat_minor: number;
    };
    expect(result.cellId).toBe('cell-id');
    expect(parsed.cells[0]?.id).toBe('cell-id');
    expect(parsed.nbformat_minor).toBe(5);
  });

  test('merges output into the latest moved Cell without reverting other edits', () => {
    const current = notebook([
      { id: 'other', cell_type: 'markdown', source: ['latest edit'] },
      {
        id: 'target',
        cell_type: 'code',
        source: ['changed while running'],
        outputs: [],
        execution_count: 3,
      },
    ]);
    const updated = updateNotebookCellOutputsById(current, 'target', {
      stdout: 'done',
      stderr: '',
      exitCode: 0,
    });
    const parsed = JSON.parse(updated) as { cells: Array<Record<string, unknown>> };
    expect(parsed.cells[0]?.source).toEqual(['latest edit']);
    expect(parsed.cells[1]).toMatchObject({
      source: ['changed while running'],
      execution_count: 4,
    });
    expect(parsed.cells[1]?.outputs).toEqual([
      { output_type: 'stream', name: 'stdout', text: 'done' },
    ]);
  });

  test('ignores a late result after the target Cell is deleted', () => {
    const current = notebook([{ id: 'other', cell_type: 'markdown', source: ['keep'] }]);
    expect(
      updateNotebookCellOutputsById(current, 'deleted', {
        stdout: 'late',
        stderr: '',
        exitCode: 0,
      }),
    ).toBe(current);
  });
});
