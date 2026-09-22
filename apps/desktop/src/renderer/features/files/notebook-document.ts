import type { NotebookRunResult } from '@hearth/contracts';

interface NotebookCellRecord extends Record<string, unknown> {
  id?: string;
  execution_count?: number | null;
  outputs?: unknown[];
}

interface NotebookRoot extends Record<string, unknown> {
  cells: unknown[];
  nbformat?: number;
  nbformat_minor?: number;
}

/** Parses the editable Notebook root and rejects documents without a cells array. */
function parseNotebookRoot(content: string): NotebookRoot {
  const parsed = JSON.parse(content) as Record<string, unknown>;
  if (!Array.isArray(parsed.cells)) throw new Error('Notebook is missing a cells array.');
  return parsed as NotebookRoot;
}

/** Serializes one Notebook mutation using the same compact indentation as the viewer. */
function serializeNotebook(root: NotebookRoot): string {
  return JSON.stringify(root, null, 1);
}

/** Returns one object cell without allowing asynchronous output to target a non-cell value. */
function cellAt(root: NotebookRoot, index: number): NotebookCellRecord | undefined {
  const cell = root.cells[index];
  return cell && typeof cell === 'object' ? (cell as NotebookCellRecord) : undefined;
}

export interface EnsuredNotebookCell {
  content: string;
  cellId: string;
}

/** Gives an execution target a stable Jupyter Cell ID before asynchronous work begins. */
export function ensureNotebookCellId(
  content: string,
  index: number,
  createId: () => string = () => crypto.randomUUID(),
): EnsuredNotebookCell {
  const root = parseNotebookRoot(content);
  const cell = cellAt(root, index);
  if (!cell) throw new Error('Notebook cell no longer exists.');
  if (typeof cell.id === 'string' && cell.id.length > 0) return { content, cellId: cell.id };
  const cellId = createId();
  cell.id = cellId;
  if (root.nbformat === 4) root.nbformat_minor = Math.max(root.nbformat_minor ?? 0, 5);
  return { content: serializeNotebook(root), cellId };
}

/** Finds a current Cell by stable ID after edits, moves, or deletes during execution. */
export function findNotebookCellIndexById(content: string, cellId: string): number {
  const root = parseNotebookRoot(content);
  return root.cells.findIndex(
    (value) => value && typeof value === 'object' && (value as NotebookCellRecord).id === cellId,
  );
}

/** Merges one execution result into the latest Notebook and ignores a deleted target Cell. */
export function updateNotebookCellOutputsById(
  content: string,
  cellId: string,
  result: NotebookRunResult,
): string {
  const root = parseNotebookRoot(content);
  const index = root.cells.findIndex(
    (value) => value && typeof value === 'object' && (value as NotebookCellRecord).id === cellId,
  );
  const cell = index >= 0 ? cellAt(root, index) : undefined;
  if (!cell) return content;
  const output =
    result.stderr || result.error
      ? {
          output_type: 'error',
          ename: result.error ?? 'PythonError',
          evalue: result.stderr || result.error,
          traceback: [],
        }
      : { output_type: 'stream', name: 'stdout', text: result.stdout };
  cell.outputs = [output];
  cell.execution_count = (typeof cell.execution_count === 'number' ? cell.execution_count : 0) + 1;
  return serializeNotebook(root);
}
