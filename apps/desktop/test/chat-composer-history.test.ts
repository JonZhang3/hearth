import { expect, test } from 'bun:test';
import { ChatMessageSchema, type ChatMessage } from '@hearth/contracts';
import { $getRoot, $getSelection, $isRangeSelection, $setSelection, createEditor } from 'lexical';
import { recallComposerMessage } from '../src/renderer/features/chat/chat-composer-history';
import {
  ChatMentionNode,
  ChatSkillNode,
  composerPointOffset,
  readComposerReferences,
  restoreComposerDocument,
  selectComposerRange,
} from '../src/renderer/features/chat/chat-composer-nodes';

function message(content: string, fields: Partial<ChatMessage> = {}): ChatMessage {
  return ChatMessageSchema.parse({
    id: crypto.randomUUID(),
    threadId: crypto.randomUUID(),
    role: 'user',
    content,
    status: 'done',
    createdAt: '2026-10-01T00:00:00.000Z',
    updatedAt: '2026-10-01T00:00:00.000Z',
    ...fields,
  });
}

/** Exercises recall in a real Lexical update without requiring a DOM. */
function recall(
  messages: ChatMessage[],
  draft = '',
  eventFields: Partial<KeyboardEvent> = {},
  selection: 'collapsed' | 'range' | 'none' = 'collapsed',
) {
  const editor = createEditor({
    namespace: 'composer-history-test',
    nodes: [ChatMentionNode, ChatSkillNode],
    onError(error) {
      throw error;
    },
  });
  let prevented = false;
  const event = {
    key: 'ArrowUp',
    preventDefault() {
      prevented = true;
    },
    ...eventFields,
  } as KeyboardEvent;
  let handled = false;
  let caret: number | undefined;
  let references: ReturnType<typeof readComposerReferences> | undefined;
  editor.update(
    () => {
      restoreComposerDocument(draft);
      if (selection === 'none') $setSelection(null);
      else selectComposerRange(0, selection === 'range' ? draft.length : 0);
      handled = recallComposerMessage(event, messages);
      const selected = $getSelection();
      if ($isRangeSelection(selected) && selected.isCollapsed())
        caret = composerPointOffset(selected.anchor);
      references = readComposerReferences();
    },
    { discrete: true },
  );
  const text = editor.getEditorState().read(() => $getRoot().getTextContent());
  return { handled, prevented, text, caret, references };
}

test('recalls the latest user text, skipping assistant replies and agent notifications', () => {
  const result = recall([
    message('older'),
    message('latest\n\n用户消息'),
    message('reply', { role: 'assistant' }),
    message('notification', { source: 'agent-notification' }),
  ]);
  expect(result).toMatchObject({
    handled: true,
    prevented: true,
    text: 'latest\n\n用户消息',
    caret: 'latest\n\n用户消息'.length,
  });
});

test('restores reference and command text as plain text without historical metadata', () => {
  const result = recall([
    message('/review @src/main.ts', {
      document: {
        version: 1,
        images: [],
        contexts: [
          {
            id: crypto.randomUUID(),
            kind: 'file',
            label: 'src/main.ts',
            text: 'File: src/main.ts',
          },
        ],
        nativeCommand: 'review',
      },
    }),
  ]);
  expect(result.text).toBe('/review @src/main.ts');
  expect(result.references).toEqual({ contexts: [], ranges: [], skills: [] });
});

test('removes trailing line endings while preserving line breaks inside the message', () => {
  const text = 'first\n\n用户消息';
  for (const ending of ['\n', '\n\n', '\r\n', '\r\n\r\n', '\r'])
    expect(recall([message(text + ending)])).toMatchObject({
      handled: true,
      prevented: true,
      text,
      caret: text.length,
    });
});

test('preserves existing drafts, whitespace, and selected text', () => {
  for (const draft of ['draft', 'first\nsecond', ' ', '\n']) {
    const result = recall([message('latest')], draft);
    expect(result).toMatchObject({ handled: false, prevented: false, text: draft });
  }
  expect(recall([message('latest')], 'selected', {}, 'range').handled).toBe(false);
});

test('leaves modified arrow keys, other keys, and IME composition to existing handlers', () => {
  for (const event of [
    { key: 'ArrowDown' },
    { shiftKey: true },
    { metaKey: true },
    { ctrlKey: true },
    { altKey: true },
    { isComposing: true },
  ])
    expect(recall([message('latest')], '', event)).toMatchObject({
      handled: false,
      prevented: false,
      text: '',
    });
});

test('does not recall an older message when the latest user message has no text', () => {
  for (const content of ['', ' \n'])
    expect(recall([message('older'), message(content)])).toMatchObject({
      handled: false,
      prevented: false,
      text: '',
    });
});

test('does nothing without user history or an active editor selection', () => {
  expect(recall([]).handled).toBe(false);
  expect(recall([message('reply', { role: 'assistant' })]).handled).toBe(false);
  expect(recall([message('latest')], '', {}, 'none')).toMatchObject({
    handled: false,
    prevented: false,
    text: '',
  });
});
