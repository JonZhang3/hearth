import { expect, test } from 'bun:test';
import { createEditor, $getRoot, $getSelection, $isRangeSelection, $createTextNode } from 'lexical';
import {
  ChatMentionNode,
  ChatSkillNode,
  composerPointOffset,
  readComposerReferences,
  restoreComposerDocument,
  selectComposerRange,
} from '../src/renderer/features/chat/chat-composer-nodes';
import type { ChatContext } from '@hearth/contracts';

const context: ChatContext = {
  id: '87aff72d-755b-4cbb-9b10-6a1bd394ef34',
  kind: 'file',
  label: 'src/main.ts',
  text: 'File: src/main.ts',
};

/** Runs deterministic editor updates without mounting a browser surface. */
function editor() {
  return createEditor({
    namespace: 'composer-test',
    nodes: [ChatMentionNode, ChatSkillNode],
    onError: (error) => {
      throw error;
    },
  });
}

test('restores multiline text without adding paragraph separators', () => {
  const instance = editor();
  instance.update(
    () => {
      restoreComposerDocument('one\n\ntwo\nthree');
      expect($getRoot().getTextContent()).toBe('one\n\ntwo\nthree');
    },
    { discrete: true },
  );
});

test('inserts an atomic reference inside text and preserves suffix and cursor', () => {
  const instance = editor();
  instance.update(
    () => {
      restoreComposerDocument('before @mai after');
      selectComposerRange(7, 11).insertNodes([new ChatMentionNode(context), $createTextNode(' ')]);
      expect($getRoot().getTextContent()).toBe('before @src/main.ts  after');
      expect(readComposerReferences().ranges).toEqual([
        { contextId: context.id, start: 7, end: 19 },
      ]);
      const selection = $getSelection();
      expect($isRangeSelection(selection) && composerPointOffset(selection.anchor)).toBe(20);
    },
    { discrete: true },
  );
});

test('inserts an atomic Skill and keeps the cursor after its trailing space', () => {
  const instance = editor();
  instance.update(
    () => {
      restoreComposerDocument('/doc');
      selectComposerRange(0, 4).insertNodes([new ChatSkillNode('/docs'), $createTextNode(' ')]);
      expect($getRoot().getTextContent()).toBe('/docs ');
      const selection = $getSelection();
      expect($isRangeSelection(selection) && composerPointOffset(selection.anchor)).toBe(6);
    },
    { discrete: true },
  );
});

test('serialized editor state retains the Skill invocation', () => {
  const instance = editor();
  instance.update(
    () => {
      restoreComposerDocument('');
      $getRoot().getFirstChildOrThrow().append(new ChatSkillNode('/docs'));
    },
    { discrete: true },
  );
  const saved = instance.getEditorState().toJSON();
  instance.setEditorState(instance.parseEditorState(saved));
  instance.getEditorState().read(() => expect($getRoot().getTextContent()).toBe('/docs'));
});

test('replaces a trigger spanning multiple text nodes', () => {
  const instance = editor();
  instance.update(
    () => {
      restoreComposerDocument('');
      $getRoot()
        .getFirstChildOrThrow()
        .selectEnd()
        .insertNodes([
          $createTextNode('@ma'),
          $createTextNode('in').toggleFormat('bold'),
          $createTextNode(' suffix'),
        ]);
      selectComposerRange(0, 5).insertNodes([new ChatMentionNode(context)]);
      expect($getRoot().getTextContent()).toBe('@src/main.ts suffix');
    },
    { discrete: true },
  );
});

test('range deletion removes an entire reference and its surrounding selected text', () => {
  const instance = editor();
  instance.update(
    () => {
      restoreComposerDocument('before @src/main.ts after', {
        version: 1,
        images: [],
        contexts: [context],
      });
      selectComposerRange(0, 20).removeText();
      expect($getRoot().getTextContent()).toBe('after');
      expect(readComposerReferences().ranges).toEqual([]);
    },
    { discrete: true },
  );
});

test('serialized editor state retains reference identity and type for undo and restore', () => {
  const instance = editor();
  instance.update(
    () => restoreComposerDocument('@src/main.ts', { version: 1, images: [], contexts: [context] }),
    { discrete: true },
  );
  const saved = instance.getEditorState().toJSON();
  instance.setEditorState(instance.parseEditorState(saved));
  instance
    .getEditorState()
    .read(() => expect(readComposerReferences().contexts).toEqual([context]));
});

test('token boundary selection never places the caret inside its serialized path', () => {
  const instance = editor();
  instance.update(
    () => {
      restoreComposerDocument('@src/main.ts', { version: 1, images: [], contexts: [context] });
      const end = selectComposerRange(12);
      expect(end.anchor.type).toBe('element');
      expect(composerPointOffset(end.anchor)).toBe(12);
      const start = selectComposerRange(0);
      expect(composerPointOffset(start.anchor)).toBe(0);
    },
    { discrete: true },
  );
});
