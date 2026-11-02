import { expect, test } from 'bun:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { createEditor, $getRoot, $createTextNode } from 'lexical';
import { ChatDraftDocumentSchema } from '@hearth/contracts';
import {
  ChatSkillNode,
  ChatMentionNode,
  readComposerReferences,
  restoreComposerDocument,
} from '../src/renderer/features/chat/chat-composer-nodes';
import {
  resolveInlineSkills,
  submittedComposerDocument,
} from '../src/renderer/features/chat/chat-composer-document';
import { ChatMarkdown } from '../src/renderer/features/chat/chat-markdown';

const document = ChatDraftDocumentSchema.parse({
  version: 1,
  contexts: [],
  images: [],
  inlineSkills: [{ invocation: 'review-agent', start: 0, end: 13 }],
});
const render = (content: string, doc = document) =>
  renderToStaticMarkup(
    <ChatMarkdown content={content} document={doc} streaming={false} onOpenFile={() => {}} />,
  );

test('submission schema retains Skill spans and user Markdown renders the Composer chip', () => {
  const editor = createEditor({
    nodes: [ChatSkillNode, ChatMentionNode],
    onError: (error) => {
      throw error;
    },
  });
  let chip = '';
  editor.update(
    () => {
      restoreComposerDocument('/review-agent');
      $getRoot()
        .getFirstChildOrThrow()
        .clear()
        .append(new ChatSkillNode('/review-agent'), $createTextNode(' '));
      expect(readComposerReferences().skills).toEqual(document.inlineSkills!);
      chip = renderToStaticMarkup(new ChatSkillNode('/review-agent').decorate());
    },
    { discrete: true },
  );
  expect(render('/review-agent')).toContain(chip);
  expect(chip).toContain('data-chat-skill="review-agent"');
});

test('restores persisted Skills as atomic nodes alongside ordinary slash text', () => {
  const editor = createEditor({
    nodes: [ChatSkillNode, ChatMentionNode],
    onError: (error) => {
      throw error;
    },
  });
  editor.update(
    () => {
      restoreComposerDocument('/review-agent /ordinary', document);
      expect($getRoot().getTextContent()).toBe('/review-agent /ordinary');
      expect(readComposerReferences().skills).toEqual(document.inlineSkills!);
      expect($getRoot().getFirstChildOrThrow().getFirstChild()).toBeInstanceOf(ChatSkillNode);
    },
    { discrete: true },
  );
});

test('does not turn ordinary slash commands or stale metadata into Skills', () => {
  expect(render('/ordinary')).not.toContain('data-chat-skill="review-agent"');
  expect(render('/review-agent', { version: 1, contexts: [], images: [] })).not.toContain(
    'data-chat-skill="review-agent"',
  );
  expect(
    resolveInlineSkills('/review-agent', {
      ...document,
      inlineSkills: [...document.inlineSkills!, ...document.inlineSkills!],
    }),
  ).toHaveLength(1);
});

test('keeps Skill spans aligned when leading draft whitespace is trimmed for sending', () => {
  const text = '  /review-agent ';
  const submitted = submittedComposerDocument(text, {
    ...document,
    inlineSkills: [{ invocation: 'review-agent', start: 2, end: 15 }],
  })!;
  expect(submitted.inlineSkills).toEqual(document.inlineSkills!);
  expect(render(text.trim(), submitted)).toContain('data-chat-skill="review-agent"');
});

test('does not render Skill metadata inside code or Markdown links', () => {
  for (const content of ['`/review-agent`', '[/review-agent](https://example.com)']) {
    const start = content.indexOf('/');
    expect(
      render(content, {
        ...document,
        inlineSkills: [{ invocation: 'review-agent', start, end: start + 13 }],
      }),
    ).not.toContain('data-chat-skill="review-agent"');
  }
});
