import { userErrorMessage } from '../../user-error-message';
import { useVirtualizer } from '@tanstack/react-virtual';
import {
  readNotebookViewerSessionState,
  writeNotebookViewerSessionState,
} from './file-viewer-session-state';
import DOMPurify from 'dompurify';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { Textarea } from '@hearth/ui/components/textarea';
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { WorkspaceId } from '@hearth/contracts';

import { resolveLanguageId } from './language';
import { MarkdownPreview } from './markdown-preview';
import { FileMonacoEditor } from './monaco-editor';
import {
  ensureNotebookCellId,
  findNotebookCellIndexById,
  updateNotebookCellOutputsById,
} from './notebook-document';
import { StaticCodeBlock } from './static-code-block';

type CellKind = 'code' | 'markdown' | 'raw';
interface NotebookCell {
  key: string;
  kind: CellKind;
  source: string;
  language: string;
  outputs: unknown[];
  executionCount: number | null;
}
interface ParsedNotebook {
  raw: Record<string, unknown>;
  cells: NotebookCell[];
  language: string;
  kernel: string;
  format: string;
}

function sourceText(value: unknown): string {
  return Array.isArray(value) ? value.map(String).join('') : String(value ?? '');
}

function parseNotebook(content: string): ParsedNotebook {
  const raw = JSON.parse(content) as Record<string, unknown>;
  if (!Array.isArray(raw.cells)) throw new Error('Notebook is missing a cells array.');
  const metadata =
    raw.metadata && typeof raw.metadata === 'object'
      ? (raw.metadata as Record<string, unknown>)
      : {};
  const languageInfo =
    metadata.language_info && typeof metadata.language_info === 'object'
      ? (metadata.language_info as Record<string, unknown>)
      : {};
  const kernelSpec =
    metadata.kernelspec && typeof metadata.kernelspec === 'object'
      ? (metadata.kernelspec as Record<string, unknown>)
      : {};
  const language =
    typeof languageInfo.name === 'string'
      ? languageInfo.name
      : typeof kernelSpec.language === 'string'
        ? kernelSpec.language
        : 'python';
  const cells: NotebookCell[] = raw.cells.flatMap((value, index): NotebookCell[] => {
    if (!value || typeof value !== 'object') return [];
    const cell = value as Record<string, unknown>;
    const kind = cell.cell_type;
    if (kind !== 'code' && kind !== 'markdown' && kind !== 'raw') return [];
    return [
      {
        key: typeof cell.id === 'string' ? cell.id : `cell-${index}`,
        kind,
        source: sourceText(cell.source),
        language,
        outputs: Array.isArray(cell.outputs) ? cell.outputs : [],
        executionCount: typeof cell.execution_count === 'number' ? cell.execution_count : null,
      },
    ];
  });
  return {
    raw,
    cells,
    language,
    kernel: typeof kernelSpec.display_name === 'string' ? kernelSpec.display_name : '',
    format: `${String(raw.nbformat ?? '?')}.${String(raw.nbformat_minor ?? '?')}`,
  };
}

function sourceLines(source: string): string[] {
  const parts = source.split(/(?<=\n)/);
  return parts.length > 0 ? parts : [''];
}

function updateCell(content: string, index: number, patch: Record<string, unknown>): string {
  const parsed = JSON.parse(content) as Record<string, unknown>;
  const cells = Array.isArray(parsed.cells) ? [...parsed.cells] : [];
  const cell =
    cells[index] && typeof cells[index] === 'object'
      ? (cells[index] as Record<string, unknown>)
      : {};
  cells[index] = { ...cell, ...patch };
  return JSON.stringify({ ...parsed, cells }, null, 1);
}

function mutateCells(content: string, mutation: (cells: unknown[]) => void): string {
  const parsed = JSON.parse(content) as Record<string, unknown>;
  const cells = Array.isArray(parsed.cells) ? [...parsed.cells] : [];
  mutation(cells);
  return JSON.stringify({ ...parsed, cells }, null, 1);
}

function outputText(output: unknown): string {
  if (!output || typeof output !== 'object') return '';
  const value = output as Record<string, unknown>;
  if (value.output_type === 'stream') return sourceText(value.text);
  if (value.output_type === 'error')
    return [value.ename, value.evalue, sourceText(value.traceback)].filter(Boolean).join('\n');
  if (value.data && typeof value.data === 'object') {
    const data = value.data as Record<string, unknown>;
    return sourceText(data['text/plain'] ?? data['application/json'] ?? '');
  }
  return '';
}

/** Renders safe Notebook output formats and falls back to bounded plain text. */
function NotebookOutput({ output }: { output: unknown }) {
  if (!output || typeof output !== 'object') return null;
  const value = output as Record<string, unknown>;
  const data =
    value.data && typeof value.data === 'object'
      ? (value.data as Record<string, unknown>)
      : undefined;
  if (data) {
    for (const mimeType of ['image/png', 'image/jpeg', 'image/gif', 'image/webp']) {
      const encoded = sourceText(data[mimeType]).replace(/\s/g, '');
      if (encoded)
        return (
          <img
            className="max-h-[480px] max-w-full object-contain p-3"
            src={`data:${mimeType};base64,${encoded}`}
            alt="Notebook output"
            loading="lazy"
          />
        );
    }
    const svg = sourceText(data['image/svg+xml']);
    if (svg)
      return (
        <div
          className="max-h-[480px] overflow-auto p-3"
          dangerouslySetInnerHTML={{
            __html: DOMPurify.sanitize(svg, { USE_PROFILES: { svg: true, svgFilters: true } }),
          }}
        />
      );
    const html = sourceText(data['text/html']);
    if (html)
      return (
        <iframe
          className="h-64 w-full border-0 bg-white"
          sandbox=""
          srcDoc={DOMPurify.sanitize(html)}
          title="Notebook HTML output"
        />
      );
  }
  const text = outputText(output);
  return text ? (
    <pre className="code-font-size max-h-[420px] overflow-auto whitespace-pre-wrap p-3">
      {text.slice(0, 2 * 1024 * 1024)}
    </pre>
  ) : null;
}

/** Provides editable, virtualized Notebook cells while mounting Monaco only for the active code cell. */
export function NotebookViewer({
  workspaceId,
  relativePath,
  modelPath,
  stateKey,
  content,
  onChange,
  onSave,
  readOnly = false,
  externalPath,
}: {
  workspaceId: WorkspaceId;
  relativePath: string;
  modelPath: string;
  stateKey: string;
  content: string;
  onChange: (update: string | ((currentContent: string) => string)) => string;
  onSave: () => Promise<boolean>;
  readOnly?: boolean;
  externalPath?: string;
}) {
  const restored = useMemo(() => readNotebookViewerSessionState(stateKey), [stateKey]);
  const scrollRef = useRef<HTMLDivElement>(null);
  const [activeCell, setActiveCell] = useState<string | undefined>(restored?.activeCell);
  const [running, setRunning] = useState<string>();
  const [trusted, setTrusted] = useState(restored?.trusted ?? false);
  const [pendingRun, setPendingRun] = useState<string>();
  const [error, setError] = useState<string>();
  const runningRef = useRef<string | undefined>(undefined);
  const sessionRef = useRef({ activeCell, trusted });
  sessionRef.current = { activeCell, trusted };
  useLayoutEffect(() => {
    if (restored?.scrollTop) scrollRef.current?.scrollTo({ top: restored.scrollTop });
    return () =>
      writeNotebookViewerSessionState(stateKey, {
        ...sessionRef.current,
        scrollTop: scrollRef.current?.scrollTop ?? 0,
      });
  }, [restored, stateKey]);
  const parsed = useMemo(() => {
    try {
      return { value: parseNotebook(content), error: undefined };
    } catch (reason) {
      return { value: undefined, error: userErrorMessage(reason, 'userErrors.notebook') };
    }
  }, [content]);
  const cells = parsed.value?.cells ?? [];
  const virtualizer = useVirtualizer({
    count: cells.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 220,
    overscan: 3,
    getItemKey: (index) => cells[index]?.key ?? index,
  });

  if (parsed.error || !parsed.value)
    return (
      <div className="flex h-full items-center justify-center p-4 text-sm text-destructive">
        {parsed.error}
      </div>
    );
  const notebook = parsed.value;
  const changeSource = (index: number, source: string): void => {
    if (readOnly) return;
    onChange((current) => updateCell(current, index, { source: sourceLines(source) }));
  };
  const changeKind = (index: number, kind: CellKind): void => {
    if (readOnly) return;
    onChange((current) =>
      updateCell(current, index, {
        cell_type: kind,
        ...(kind === 'code' ? { outputs: [], execution_count: null } : {}),
      }),
    );
  };
  const runCell = async (target: number | string, skipTrust = false): Promise<void> => {
    if (readOnly || runningRef.current !== undefined) return;
    let cellId = typeof target === 'string' ? target : '';
    if (typeof target === 'number') {
      const previousKey = cells[target]?.key;
      onChange((current) => {
        const ensured = ensureNotebookCellId(current, target);
        cellId = ensured.cellId;
        return ensured.content;
      });
      if (activeCell === previousKey) setActiveCell(cellId);
    }
    const latestContent = onChange((current) => current);
    const latestNotebook = parseNotebook(latestContent);
    const index = latestNotebook.cells.findIndex((candidate) => candidate.key === cellId);
    const cell = latestNotebook.cells[index];
    if (!cell || cell.kind !== 'code') return;
    if (!trusted && !skipTrust) {
      setPendingRun(cellId);
      return;
    }
    runningRef.current = cellId;
    setRunning(cellId);
    setError(undefined);
    try {
      if (!(await onSave())) return;
      const contentAfterSave = onChange((current) => current);
      if (findNotebookCellIndexById(contentAfterSave, cellId) < 0) return;
      const result = await window.hearth.notebook.runPythonCell({
        workspaceId,
        relativePath,
        code: cell.source,
        preamble: latestNotebook.cells
          .slice(0, index)
          .filter((item) => item.kind === 'code')
          .map((item) => item.source)
          .join('\n\n'),
      });
      onChange((current) => updateNotebookCellOutputsById(current, cellId, result));
    } catch (reason) {
      setError(userErrorMessage(reason, 'userErrors.notebook'));
    } finally {
      runningRef.current = undefined;
      setRunning(undefined);
    }
  };

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex items-center gap-3 border-b px-3 py-2 text-xs text-muted-foreground">
        <span className="font-medium text-foreground">{relativePath.split('/').at(-1)}</span>
        <span>{cells.length} cells</span>
        <span>{notebook.language}</span>
        {notebook.kernel ? <span>{notebook.kernel}</span> : null}
        <span className="ml-auto">nbformat {notebook.format}</span>
        {error ? <span className="text-destructive">{error}</span> : null}
      </div>
      <div ref={scrollRef} className="min-h-0 flex-1 overflow-auto">
        <div className="relative" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((virtualCell) => {
            const cell = cells[virtualCell.index]!;
            const active = activeCell === cell.key;
            return (
              <section
                key={cell.key}
                ref={virtualizer.measureElement}
                data-index={virtualCell.index}
                className="absolute left-0 top-0 w-full px-4 py-2"
                style={{ transform: `translateY(${virtualCell.start}px)` }}
              >
                <div className="overflow-hidden rounded-md border bg-background">
                  <div className="flex items-center gap-1 border-b px-2 py-1">
                    <Select
                      disabled={readOnly}
                      className="w-28"
                      value={cell.kind}
                      onValueChange={(value) => changeKind(virtualCell.index, value as CellKind)}
                    >
                      <SelectTrigger size="sm" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent className="w-full">
                        <SelectGroup>
                          <SelectItem value="code">Code</SelectItem>
                          <SelectItem value="markdown">Markdown</SelectItem>
                          <SelectItem value="raw">Raw</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    {cell.kind === 'code' ? (
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={readOnly || running !== undefined}
                        onClick={() => void runCell(virtualCell.index)}
                      >
                        {running === cell.key ? 'Running…' : 'Run'}
                      </Button>
                    ) : null}
                    <div className="ml-auto flex items-center gap-1">
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={readOnly || virtualCell.index === 0}
                        onClick={() =>
                          onChange((current) =>
                            mutateCells(current, (items) => {
                              const [item] = items.splice(virtualCell.index, 1);
                              items.splice(virtualCell.index - 1, 0, item);
                            }),
                          )
                        }
                      >
                        Up
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={readOnly || virtualCell.index === cells.length - 1}
                        onClick={() =>
                          onChange((current) =>
                            mutateCells(current, (items) => {
                              const [item] = items.splice(virtualCell.index, 1);
                              items.splice(virtualCell.index + 1, 0, item);
                            }),
                          )
                        }
                      >
                        Down
                      </Button>
                      <Button
                        disabled={readOnly}
                        variant="ghost"
                        size="sm"
                        onClick={() =>
                          onChange((current) =>
                            mutateCells(current, (items) => {
                              items.splice(virtualCell.index, 1);
                            }),
                          )
                        }
                      >
                        Delete
                      </Button>
                    </div>
                  </div>
                  {cell.kind === 'code' ? (
                    active ? (
                      <div className="h-[min(520px,40vh)]">
                        <FileMonacoEditor
                          modelPath={`${modelPath}?cell=${encodeURIComponent(cell.key)}`}
                          language={resolveLanguageId(cell.language)}
                          content={cell.source}
                          readOnly={readOnly}
                          workspaceFileContext={!externalPath}
                          onChange={(value) => changeSource(virtualCell.index, value)}
                        />
                      </div>
                    ) : (
                      <pre
                        role="button"
                        tabIndex={0}
                        className="code-font-size max-h-80 cursor-text overflow-auto whitespace-pre p-3 font-mono"
                        onClick={() => setActiveCell(cell.key)}
                        onKeyDown={(event) => {
                          if (event.key === 'Enter') setActiveCell(cell.key);
                        }}
                      >
                        <StaticCodeBlock
                          code={cell.source
                            .slice(0, 64 * 1024)
                            .split('\n')
                            .slice(0, 200)
                            .map((line) => line.slice(0, 8 * 1024))
                            .join('\n')}
                          language={cell.language}
                        />
                      </pre>
                    )
                  ) : cell.kind === 'markdown' && !active ? (
                    <div onDoubleClick={() => setActiveCell(cell.key)}>
                      <MarkdownPreview
                        workspaceId={workspaceId}
                        relativePath={relativePath}
                        externalPath={externalPath}
                        content={cell.source}
                      />
                    </div>
                  ) : (
                    <Textarea
                      readOnly={readOnly}
                      className="code-font-size min-h-32 rounded-none border-0 bg-transparent font-mono shadow-none"
                      value={cell.source}
                      onFocus={() => setActiveCell(cell.key)}
                      onChange={(event) => changeSource(virtualCell.index, event.target.value)}
                    />
                  )}
                  {cell.outputs.length > 0 ? (
                    <div className="border-t">
                      {cell.outputs.map((output, index) => (
                        <NotebookOutput output={output} key={index} />
                      ))}
                    </div>
                  ) : null}
                </div>
              </section>
            );
          })}
        </div>
      </div>
      <div className="border-t p-2">
        <Button
          disabled={readOnly}
          variant="outline"
          size="sm"
          onClick={() =>
            onChange((current) =>
              mutateCells(current, (items) =>
                items.push({
                  id: crypto.randomUUID(),
                  cell_type: 'code',
                  metadata: {},
                  source: [],
                  outputs: [],
                  execution_count: null,
                }),
              ),
            )
          }
        >
          Add cell
        </Button>
      </div>
      <Dialog
        open={pendingRun !== undefined}
        onOpenChange={(open) => {
          if (!open) setPendingRun(undefined);
        }}
      >
        <DialogContent showCloseButton={false}>
          <DialogHeader>
            <DialogTitle>Run Notebook Code?</DialogTitle>
            <DialogDescription>
              Notebook cells execute local Python from the notebook folder. Only run files you
              trust.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button disabled={readOnly} variant="outline" onClick={() => setPendingRun(undefined)}>
              Cancel
            </Button>
            <Button
              disabled={readOnly}
              onClick={() => {
                const cellId = pendingRun;
                setTrusted(true);
                setPendingRun(undefined);
                if (cellId !== undefined) void runCell(cellId, true);
              }}
            >
              Run cell
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
