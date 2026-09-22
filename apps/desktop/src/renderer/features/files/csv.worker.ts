type ParseMessage = { type: 'parse'; generation: number; content: string; delimiter: string };
type RowsMessage = {
  type: 'rows';
  generation: number;
  requestId: number;
  start: number;
  end: number;
};

let activeGeneration = 0;
let rows: string[][] = [];

/** Parses RFC 4180 fields off the Renderer thread and retains the large row matrix in this Worker. */
function parseCsv(source: string, delimiter: string): { rows: string[][]; maxColumns: number } {
  if (source.charCodeAt(0) === 0xfeff) source = source.slice(1);
  const parsedRows: string[][] = [];
  let row: string[] = [];
  let field = '';
  let inQuotes = false;
  let hasContent = false;
  let maxColumns = 0;
  const pushRow = (): void => {
    row.push(field);
    field = '';
    maxColumns = Math.max(maxColumns, row.length);
    parsedRows.push(row);
    row = [];
    hasContent = false;
  };
  for (let index = 0; index < source.length; index += 1) {
    const char = source[index]!;
    if (inQuotes) {
      if (char === '"') {
        if (source[index + 1] === '"') {
          field += '"';
          index += 1;
        } else inQuotes = false;
      } else field += char;
      continue;
    }
    if (char === '"' && field === '') {
      inQuotes = true;
      hasContent = true;
      continue;
    }
    if (char === delimiter) {
      row.push(field);
      field = '';
      hasContent = true;
      continue;
    }
    if (char === '\r' || char === '\n') {
      if (char === '\r' && source[index + 1] === '\n') index += 1;
      pushRow();
      continue;
    }
    field += char;
    hasContent = true;
  }
  if (field || row.length || hasContent) pushRow();
  return { rows: parsedRows, maxColumns };
}

self.onmessage = (event: MessageEvent<ParseMessage | RowsMessage>): void => {
  const message = event.data;
  if (message.type === 'parse') {
    activeGeneration = message.generation;
    try {
      const parsed = parseCsv(message.content, message.delimiter);
      rows = parsed.rows;
      const header = rows[0] ?? [];
      const widths = Array.from({ length: parsed.maxColumns }, (_, column) => {
        let maxLength = header[column]?.length ?? 0;
        for (let index = 1; index < Math.min(rows.length, 201); index += 1)
          maxLength = Math.max(maxLength, rows[index]?.[column]?.length ?? 0);
        return Math.min(320, Math.max(80, maxLength * 7 + 24));
      });
      self.postMessage({
        type: 'ready',
        generation: message.generation,
        rowCount: Math.max(0, rows.length - 1),
        columnCount: parsed.maxColumns,
        header,
        widths,
      });
    } catch (error) {
      self.postMessage({
        type: 'error',
        generation: message.generation,
        message: error instanceof Error ? error.message : String(error),
      });
    }
    return;
  }
  if (message.generation !== activeGeneration) return;
  self.postMessage({
    type: 'rows',
    generation: message.generation,
    requestId: message.requestId,
    start: message.start,
    rows: rows.slice(message.start + 1, message.end + 1),
  });
};

export {};
