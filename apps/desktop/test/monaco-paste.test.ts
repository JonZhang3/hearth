import { describe, expect, mock, test } from 'bun:test';

import { pasteMonacoText } from '../src/renderer/features/files/monaco-paste';

function createEditor() {
  let focused = true;
  let content = '';
  const trigger = mock(() => undefined);
  const executeEdits = mock(
    (
      _source: string,
      edits: Array<{ range: { startColumn: number; endColumn: number }; text: string }>,
    ) => {
      const edit = edits[0]!;
      content = `${content.slice(0, edit.range.startColumn - 1)}${edit.text}${content.slice(edit.range.endColumn - 1)}`;
      return true;
    },
  );
  const pushUndoStop = mock(() => true);
  const model = {
    getOffsetAt: (position: { column: number }) => position.column - 1,
    getPositionAt: (offset: number) => ({ lineNumber: 1, column: offset + 1 }),
  };
  const editor = {
    executeEdits,
    getModel: () => model,
    getSelection: () => ({ startLineNumber: 1, startColumn: 1, endLineNumber: 1, endColumn: 1 }),
    hasTextFocus: () => focused,
    pushUndoStop,
    setPosition: mock(() => undefined),
    trigger,
  };
  return {
    content: () => content,
    editor: editor as never,
    executeEdits,
    pushUndoStop,
    setFocused: (value: boolean) => {
      focused = value;
    },
    trigger,
  };
}

describe('Monaco Clipboard paste policy', () => {
  test('uses Monaco paste semantics and retained copy metadata for direct text', async () => {
    const handle = createEditor();
    const result = await pasteMonacoText(handle.editor, 'line', {
      emptySelectionClipboard: true,
      isCurrent: () => true,
      metadata: { isFromEmptySelection: true, mode: 'typescript', multicursorText: ['a', 'b'] },
    });

    expect(result).toEqual({ status: 'pasted', mode: 'direct', chunksWritten: 1 });
    expect(handle.trigger).toHaveBeenCalledWith('keyboard', 'paste', {
      text: 'line',
      pasteOnNewLine: true,
      multicursorText: ['a', 'b'],
      mode: 'typescript',
    });
  });

  test('inserts large text in one undo group with event-loop yields', async () => {
    const handle = createEditor();
    const yieldToEventLoop = mock(async () => undefined);
    const result = await pasteMonacoText(handle.editor, 'abcdef', {
      chunkCodeUnits: 2,
      directMaxBytes: 4,
      emptySelectionClipboard: false,
      isCurrent: () => true,
      maxBytes: 8,
      metadata: null,
      yieldToEventLoop,
    });

    expect(result).toEqual({ status: 'pasted', mode: 'chunked', chunksWritten: 3 });
    expect(handle.content()).toBe('abcdef');
    expect(handle.executeEdits).toHaveBeenCalledTimes(3);
    expect(handle.pushUndoStop).toHaveBeenCalledTimes(2);
    expect(yieldToEventLoop).toHaveBeenCalledTimes(2);
  });

  test('rejects text over the total byte limit without editing', async () => {
    const handle = createEditor();
    const result = await pasteMonacoText(handle.editor, 'abcdef', {
      directMaxBytes: 4,
      emptySelectionClipboard: false,
      isCurrent: () => true,
      maxBytes: 5,
      metadata: null,
    });

    expect(result).toEqual({ status: 'rejected', reason: 'too-large', chunksWritten: 0 });
    expect(handle.executeEdits).not.toHaveBeenCalled();
    expect(handle.trigger).not.toHaveBeenCalled();
  });

  test('stops chunking when the editor target changes', async () => {
    const handle = createEditor();
    let current = true;
    const result = await pasteMonacoText(handle.editor, 'abcdef', {
      chunkCodeUnits: 2,
      directMaxBytes: 1,
      emptySelectionClipboard: false,
      isCurrent: () => current,
      maxBytes: 8,
      metadata: null,
      yieldToEventLoop: async () => {
        current = false;
      },
    });

    expect(result).toEqual({ status: 'rejected', reason: 'target-lost', chunksWritten: 1 });
    expect(handle.executeEdits).toHaveBeenCalledTimes(1);
    expect(handle.pushUndoStop).toHaveBeenCalledTimes(2);
  });

  test('does not paste after text focus is lost', async () => {
    const handle = createEditor();
    handle.setFocused(false);
    const result = await pasteMonacoText(handle.editor, 'text', {
      emptySelectionClipboard: false,
      isCurrent: () => true,
      metadata: null,
    });

    expect(result).toEqual({ status: 'rejected', reason: 'target-lost', chunksWritten: 0 });
    expect(handle.trigger).not.toHaveBeenCalled();
  });
});
