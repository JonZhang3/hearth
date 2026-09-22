import type { editor, IRange } from 'monaco-editor';

import { classifyClipboardText } from '../../../clipboard-text';

const PASTE_CHUNK_CODE_UNITS = 16 * 1024;

export interface MonacoClipboardMetadata {
  isFromEmptySelection?: boolean;
  mode?: string | null;
  multicursorText?: string[] | null;
}

interface MonacoPasteEditor extends Pick<
  editor.IStandaloneCodeEditor,
  | 'executeEdits'
  | 'getModel'
  | 'getSelection'
  | 'hasTextFocus'
  | 'pushUndoStop'
  | 'setPosition'
  | 'trigger'
> {}

export type MonacoPasteResult =
  | { status: 'pasted'; mode: 'direct' | 'chunked'; chunksWritten: number }
  | { status: 'rejected'; reason: 'too-large' | 'target-lost'; chunksWritten: number };

/** Resolves the Monaco paste payload retained by an in-application copy operation. */
export function resolveMonacoPastePayload(
  text: string,
  metadata: MonacoClipboardMetadata | null,
  emptySelectionClipboard: boolean,
): {
  text: string;
  pasteOnNewLine: boolean;
  multicursorText: string[] | null;
  mode: string | null;
} {
  return {
    text,
    pasteOnNewLine: emptySelectionClipboard && metadata?.isFromEmptySelection === true,
    multicursorText: metadata?.multicursorText ?? null,
    mode: metadata?.mode ?? null,
  };
}

/** Inserts a large paste incrementally while the original editor target remains active. */
async function pasteLargeText(
  instance: MonacoPasteEditor,
  text: string,
  isCurrent: () => boolean,
  chunkCodeUnits = PASTE_CHUNK_CODE_UNITS,
  yieldToEventLoop: () => Promise<void> = () =>
    new Promise<void>((resolve) => window.setTimeout(resolve)),
): Promise<MonacoPasteResult> {
  const model = instance.getModel();
  const selection = instance.getSelection();
  if (!model || !selection || !instance.hasTextFocus() || !isCurrent()) {
    return { status: 'rejected', reason: 'target-lost', chunksWritten: 0 };
  }

  let range: IRange = selection;
  let index = 0;
  let chunksWritten = 0;
  const boundedChunkCodeUnits = Math.max(1, chunkCodeUnits);
  instance.pushUndoStop();
  try {
    while (index < text.length) {
      if (instance.getModel() !== model || !instance.hasTextFocus() || !isCurrent()) {
        return { status: 'rejected', reason: 'target-lost', chunksWritten };
      }
      const chunk = text.slice(index, index + boundedChunkCodeUnits);
      const startOffset = model.getOffsetAt({
        lineNumber: range.startLineNumber,
        column: range.startColumn,
      });
      if (
        !instance.executeEdits('file-editor-large-paste', [
          { range, text: chunk, forceMoveMarkers: true },
        ])
      ) {
        return { status: 'rejected', reason: 'target-lost', chunksWritten };
      }
      const end = model.getPositionAt(startOffset + chunk.length);
      instance.setPosition(end);
      range = {
        startLineNumber: end.lineNumber,
        startColumn: end.column,
        endLineNumber: end.lineNumber,
        endColumn: end.column,
      };
      index += chunk.length;
      chunksWritten += 1;
      if (index < text.length) await yieldToEventLoop();
    }
    return { status: 'pasted', mode: 'chunked', chunksWritten };
  } finally {
    instance.pushUndoStop();
  }
}

/** Pastes already-bounded text through Monaco's direct or incremental edit path. */
export async function pasteMonacoText(
  instance: MonacoPasteEditor,
  text: string,
  options: {
    emptySelectionClipboard: boolean;
    isCurrent: () => boolean;
    metadata: MonacoClipboardMetadata | null;
    directMaxBytes?: number;
    maxBytes?: number;
    chunkCodeUnits?: number;
    yieldToEventLoop?: () => Promise<void>;
  },
): Promise<MonacoPasteResult> {
  const size = classifyClipboardText(text, options);
  if (size === 'too-large') return { status: 'rejected', reason: 'too-large', chunksWritten: 0 };
  if (!instance.getModel() || !instance.hasTextFocus() || !options.isCurrent()) {
    return { status: 'rejected', reason: 'target-lost', chunksWritten: 0 };
  }
  if (size === 'direct') {
    instance.trigger(
      'keyboard',
      'paste',
      resolveMonacoPastePayload(text, options.metadata, options.emptySelectionClipboard),
    );
    return { status: 'pasted', mode: 'direct', chunksWritten: 1 };
  }
  return pasteLargeText(
    instance,
    text,
    options.isCurrent,
    options.chunkCodeUnits,
    options.yieldToEventLoop,
  );
}
