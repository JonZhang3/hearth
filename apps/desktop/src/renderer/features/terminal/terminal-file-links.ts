import type {
  IBufferCellPosition,
  IBufferLine,
  ILink,
  ILinkProvider,
  Terminal,
} from '@xterm/xterm';
import type { TerminalLinkClassification } from '@hearth/contracts';

type AvailableTerminalLink = Exclude<TerminalLinkClassification, { status: 'unavailable' }>;

const PATH_PATTERN =
  /(?:file:\/\/(?:\\[ \t]|[^\s"'<>])+|(?:~|\.{1,2})?[\\/](?:\\[ \t]|[^\s"'<>])+|[A-Za-z]:[\\/](?:\\[ \t]|[^\s"'<>])+|[\w.@+-]+[\\/](?:\\[ \t]|[^\s"'<>])+|[\w@+-][\w.@+-]*\.[A-Za-z0-9]{1,16})/g;
const QUOTED_PATH_PATTERN =
  /(["'])((?:file:\/\/|(?:~|\.{1,2})?[\\/]|[A-Za-z]:[\\/]|[\w.@+-]+[\\/])[^"']+)\1/g;
const TRAILING_PUNCTUATION = /[),.;!?]+$/;
const SOURCE_POSITION = /:(\d+)(?::(\d+))?$/;

export interface TerminalFileLink {
  text: string;
  pathText: string;
  line?: number;
  column?: number;
  startIndex: number;
}

/** Limits link activation to the primary mouse button so right-click remains a Terminal menu action. */
export function isPrimaryTerminalLinkActivation(event: Pick<MouseEvent, 'button'>): boolean {
  return event.button === 0;
}

/** Converts the minimal shell escaping accepted by the link scanner into a filesystem path. */
function unescapeTerminalPath(value: string): string {
  return value.replace(/\\([ \t])/g, '$1');
}

/** Builds one candidate while preserving its visible range in the Terminal buffer. */
function createFileLink(text: string, startIndex: number): TerminalFileLink | undefined {
  const raw = text.replace(TRAILING_PUNCTUATION, '');
  const position = SOURCE_POSITION.exec(raw);
  const visiblePath = position ? raw.slice(0, position.index) : raw;
  const pathText = unescapeTerminalPath(visiblePath);
  if (!pathText || (pathText.includes('://') && !pathText.startsWith('file://'))) return undefined;
  return {
    text: raw,
    pathText,
    startIndex,
    ...(position
      ? { line: Number(position[1]), ...(position[2] ? { column: Number(position[2]) } : {}) }
      : {}),
  };
}

/** Extracts path candidates while keeping optional source positions outside filesystem resolution. */
export function findTerminalFileLinks(text: string): TerminalFileLink[] {
  const quotedRanges: Array<{ start: number; end: number }> = [];
  const links: TerminalFileLink[] = [];
  for (const match of text.matchAll(QUOTED_PATH_PATTERN)) {
    const start = (match.index ?? 0) + 1;
    quotedRanges.push({ start: match.index ?? 0, end: (match.index ?? 0) + match[0].length });
    const link = createFileLink(match[2], start);
    if (link) links.push(link);
  }
  for (const match of text.matchAll(PATH_PATTERN)) {
    const start = match.index ?? 0;
    if (quotedRanges.some((range) => start >= range.start && start < range.end)) continue;
    const link = createFileLink(match[0], start);
    if (link) links.push(link);
  }
  return links.sort((left, right) => left.startIndex - right.startIndex);
}

/** Reconstructs rendered text while dropping only xterm's empty right-side padding cells. */
function terminalLineText(line: IBufferLine, columns: number): string {
  let text = '';
  let emptyCells = 0;
  for (let column = 0; column < Math.min(columns, line.length); column += 1) {
    const cell = line.getCell(column);
    if (!cell || cell.getWidth() === 0) continue;
    const chars = cell.getChars();
    if (!chars) {
      emptyCells += 1;
      continue;
    }
    if (emptyCells > 0) {
      text += ' '.repeat(emptyCells);
      emptyCells = 0;
    }
    text += chars;
  }
  return text;
}

/** Maps a UTF-16 string offset to the xterm cell that renders that character. */
function terminalCellPositionAt(
  lines: readonly IBufferLine[],
  lineTexts: readonly string[],
  logicalIndex: number,
  bufferStartLine: number,
  columns: number,
): IBufferCellPosition | undefined {
  let logicalOffset = 0;
  for (let row = 0; row < lines.length; row += 1) {
    const line = lines[row]!;
    const lineText = lineTexts[row] ?? '';
    if (logicalIndex >= logicalOffset + lineText.length) {
      logicalOffset += lineText.length;
      continue;
    }
    const lineIndex = logicalIndex - logicalOffset;
    let textOffset = 0;
    for (let column = 0; column < Math.min(columns, line.length); column += 1) {
      const cell = line.getCell(column);
      if (!cell || cell.getWidth() === 0) continue;
      const cellText = cell.getChars() || ' ';
      const cellTextLength = Math.min(cellText.length, lineText.length - textOffset);
      if (lineIndex < textOffset + cellTextLength) {
        return { x: column + 1, y: bufferStartLine + row + 1 };
      }
      textOffset += cellTextLength;
      if (textOffset >= lineText.length) break;
    }
    return undefined;
  }
  return undefined;
}

/** Resolves one link's inclusive range from logical text offsets to terminal cells. */
export function terminalLinkRange(
  lines: readonly IBufferLine[],
  bufferStartLine: number,
  startIndex: number,
  endIndex: number,
  columns: number,
): ILink['range'] | undefined {
  const lineTexts = lines.map((line) => terminalLineText(line, columns));
  const start = terminalCellPositionAt(lines, lineTexts, startIndex, bufferStartLine, columns);
  const end = terminalCellPositionAt(lines, lineTexts, endIndex, bufferStartLine, columns);
  return start && end ? { start, end } : undefined;
}

/** Registers an asynchronous local-file provider; unresolved candidates remain ordinary terminal text. */
export function createTerminalFileLinkProvider(input: {
  terminal: Terminal;
  pointerCursor(): boolean;
  resolve(pathText: string): Promise<TerminalLinkClassification>;
  activate(event: MouseEvent, link: TerminalFileLink, target: AvailableTerminalLink): void;
}): ILinkProvider {
  return {
    provideLinks(lineNumber, callback) {
      const buffer = input.terminal.buffer.active;
      const line = buffer.getLine(lineNumber - 1);
      if (!line) {
        callback(undefined);
        return;
      }
      let startLine = lineNumber - 1;
      while (startLine > 0 && buffer.getLine(startLine)?.isWrapped) startLine -= 1;
      let endLine = lineNumber - 1;
      while (buffer.getLine(endLine + 1)?.isWrapped) endLine += 1;
      const lines: IBufferLine[] = [];
      for (let index = startLine; index <= endLine; index += 1) {
        const logicalLine = buffer.getLine(index);
        if (logicalLine) lines.push(logicalLine);
      }
      const logicalText = lines
        .map((logicalLine) => terminalLineText(logicalLine, input.terminal.cols))
        .join('');
      const candidates = findTerminalFileLinks(logicalText).map((candidate) => ({
        candidate,
        range: terminalLinkRange(
          lines,
          startLine,
          candidate.startIndex,
          candidate.startIndex + candidate.text.length - 1,
          input.terminal.cols,
        ),
      }));
      void Promise.all(
        candidates.map(async ({ candidate, range }): Promise<ILink | undefined> => {
          if (!range) return undefined;
          const target = await input
            .resolve(candidate.pathText)
            .catch(() => ({ status: 'unavailable' as const }));
          if (target.status === 'unavailable') return undefined;
          return {
            text: candidate.text,
            range,
            decorations: { pointerCursor: input.pointerCursor(), underline: true },
            activate: (event) => input.activate(event, candidate, target),
          };
        }),
      ).then((links) => callback(links.filter((link): link is ILink => Boolean(link))));
    },
  };
}
