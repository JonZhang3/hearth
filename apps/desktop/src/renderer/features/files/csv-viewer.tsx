import { userErrorMessage } from '../../user-error-message';
import { useVirtualizer } from '@tanstack/react-virtual';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useAppStore } from '../../store/app-store';
import CsvWorker from './csv.worker?worker';
import {
  readFileScrollSessionState,
  writeFileScrollSessionState,
} from './file-viewer-session-state';

const ROW_HEIGHT = 28;
const OVERSCAN = 12;
const DEFAULT_CSV_FONT_SIZE = 14;
const CELL_HORIZONTAL_PADDING = 24;
const MIN_COLUMN_WIDTH = 80;
const MAX_COLUMN_WIDTH = 320;

interface CsvMeta {
  rowCount: number;
  columnCount: number;
  header: string[];
  widths: number[];
}

/** Scales the worker's default-size width estimate with the active UI font size. */
function scaleColumnWidth(width: number, uiFontSize: number): number {
  const contentWidth = Math.max(0, width - CELL_HORIZONTAL_PADDING);
  const scaledWidth = contentWidth * (uiFontSize / DEFAULT_CSV_FONT_SIZE) + CELL_HORIZONTAL_PADDING;
  return Math.min(MAX_COLUMN_WIDTH, Math.max(MIN_COLUMN_WIDTH, Math.round(scaledWidth)));
}

/** Displays large delimited files without parsing or retaining the full row matrix in React. */
export function CsvViewer({
  content,
  filePath,
  stateKey,
}: {
  content: string;
  filePath: string;
  stateKey: string;
}) {
  const uiFontSize = useAppStore((state) => state.uiFontSize);
  const scrollRef = useRef<HTMLDivElement>(null);
  const workerRef = useRef<Worker | null>(null);
  const generationRef = useRef(0);
  const requestRef = useRef(0);
  const [meta, setMeta] = useState<CsvMeta | null>(null);
  const [rows, setRows] = useState<Map<number, string[]>>(() => new Map());
  const [error, setError] = useState<string>();
  const restoredScrollRef = useRef(false);

  useEffect(
    () => () =>
      writeFileScrollSessionState(stateKey, {
        left: scrollRef.current?.scrollLeft ?? 0,
        top: scrollRef.current?.scrollTop ?? 0,
      }),
    [stateKey],
  );

  useEffect(() => {
    const worker = new CsvWorker();
    workerRef.current = worker;
    const generation = ++generationRef.current;
    setMeta(null);
    setRows(new Map());
    setError(undefined);
    worker.onmessage = (event: MessageEvent<Record<string, unknown>>) => {
      if (event.data.generation !== generation) return;
      if (event.data.type === 'ready') setMeta(event.data as unknown as CsvMeta);
      if (event.data.type === 'error')
        setError(userErrorMessage(event.data.message, 'userErrors.preview'));
      if (event.data.type === 'rows') {
        const start = Number(event.data.start);
        const incoming = event.data.rows as string[][];
        setRows((current) => {
          const next = new Map(current);
          incoming.forEach((row, index) => next.set(start + index, row));
          while (next.size > 600) next.delete(next.keys().next().value!);
          return next;
        });
      }
    };
    const sniff =
      content
        .slice(0, 64 * 1024)
        .split(/\r?\n/)
        .find((line) => line.trim()) ?? '';
    const delimiter =
      filePath.toLowerCase().endsWith('.tsv') ||
      (sniff.match(/\t/g)?.length ?? 0) > (sniff.match(/,/g)?.length ?? 0)
        ? '\t'
        : ',';
    worker.postMessage({ type: 'parse', generation, content, delimiter });
    return () => {
      worker.terminate();
      if (workerRef.current === worker) workerRef.current = null;
    };
  }, [content, filePath]);

  const virtualizer = useVirtualizer({
    count: meta?.rowCount ?? 0,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: OVERSCAN,
  });
  useLayoutEffect(() => {
    if (!meta || restoredScrollRef.current) return;
    restoredScrollRef.current = true;
    const restored = readFileScrollSessionState(stateKey);
    if (restored) scrollRef.current?.scrollTo(restored);
  }, [meta, stateKey]);
  const virtualRows = virtualizer.getVirtualItems();
  const start = virtualRows[0]?.index ?? 0;
  const end = (virtualRows.at(-1)?.index ?? -1) + 1;
  useEffect(() => {
    if (!meta || end <= start) return;
    workerRef.current?.postMessage({
      type: 'rows',
      generation: generationRef.current,
      requestId: ++requestRef.current,
      start,
      end,
    });
  }, [end, meta, start]);

  const grid = useMemo(
    () =>
      `48px ${(meta?.widths ?? []).map((width) => `${scaleColumnWidth(width, uiFontSize)}px`).join(' ')}`,
    [meta?.widths, uiFontSize],
  );
  if (error)
    return (
      <div className="flex h-full items-center justify-center p-4 text-sm text-destructive">
        {error}
      </div>
    );
  if (!meta)
    return (
      <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
        Parsing table…
      </div>
    );
  if (meta.rowCount === 0 && meta.header.length === 0)
    return (
      <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
        Empty file
      </div>
    );

  return (
    <div
      ref={scrollRef}
      className="relative h-full overflow-auto font-mono leading-none [font-size:var(--ui-font-size)]"
    >
      <div
        role="table"
        aria-rowcount={meta.rowCount + 1}
        aria-colcount={meta.columnCount + 1}
        className="inline-block min-w-full"
        style={{ width: 'max-content' }}
      >
        <div
          role="row"
          className="sticky top-0 grid bg-muted"
          style={{ gridTemplateColumns: grid, height: ROW_HEIGHT }}
        >
          <div
            role="columnheader"
            className="sticky left-0 flex items-center justify-end border-r px-2"
          >
            #
          </div>
          {Array.from({ length: meta.columnCount }, (_, index) => (
            <div
              role="columnheader"
              className="truncate border-r px-2 py-1.5 font-medium"
              key={index}
              title={meta.header[index] ?? ''}
            >
              {meta.header[index] ?? ''}
            </div>
          ))}
        </div>
        <div className="relative" style={{ height: virtualizer.getTotalSize() }}>
          {virtualRows.map((virtualRow) => {
            const row = rows.get(virtualRow.index) ?? [];
            return (
              <div
                role="row"
                key={virtualRow.key}
                className="absolute left-0 top-0 grid hover:bg-state-hover"
                style={{
                  gridTemplateColumns: grid,
                  height: ROW_HEIGHT,
                  transform: `translateY(${virtualRow.start}px)`,
                }}
              >
                <div
                  role="rowheader"
                  className="sticky left-0 flex items-center justify-end border-r bg-background px-2 text-muted-foreground"
                >
                  {virtualRow.index + 1}
                </div>
                {Array.from({ length: meta.columnCount }, (_, index) => (
                  <div
                    role="cell"
                    className="truncate border-r px-2 py-1.5"
                    key={index}
                    title={row[index] ?? ''}
                  >
                    {row[index] ?? ''}
                  </div>
                ))}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
