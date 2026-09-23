import { describe, expect, test } from 'bun:test';
import { ChatDraftDocumentSchema, type BrowserAnnotation } from '@hearth/contracts';
import {
  createBrowserAnnotationChatContext,
  editBrowserAnnotationChatContext,
} from '../src/renderer/features/browser/browser-annotation-context';
import { resolveInlineRanges } from '../src/renderer/features/chat/chat-composer-document';

const annotation = {
  id: 'annotation-1',
  pageUrl: 'https://example.com/page',
  pageTitle: 'Example',
  comment: 'Adjust spacing',
  elements: [],
  regions: [{ id: 'region-1', rect: { x: 10, y: 20, width: 100, height: 80 } }],
  strokes: [],
  styleChanges: [],
  screenshot: null,
  createdAt: new Date(0).toISOString(),
} satisfies BrowserAnnotation;

describe('Browser annotation Chat context', () => {
  test('keeps the comment, agent context, and screenshot link after editing', () => {
    const original = createBrowserAnnotationChatContext(annotation);
    const linked = {
      ...original,
      browserAnnotation: { ...original.browserAnnotation!, imageId: crypto.randomUUID() },
    };
    const edited = editBrowserAnnotationChatContext(linked, 'Use less padding');

    expect(edited.browserAnnotation?.comment).toBe('Use less padding');
    expect(edited.browserAnnotation?.imageId).toBe(linked.browserAnnotation.imageId);
    expect(edited.text).toContain('Comment: Use less padding');
    expect(edited.text).toContain('URL: https://example.com/page');
    expect(edited.text).toContain('Regions: 1');
    expect(edited.text).not.toContain('Adjust spacing');
    expect(
      ChatDraftDocumentSchema.parse({ version: 1, contexts: [edited], images: [] }).contexts[0],
    ).toEqual(edited);
  });

  test('does not infer an inline mention for an attached annotation', () => {
    const context = createBrowserAnnotationChatContext(annotation);
    expect(
      resolveInlineRanges(`@${context.label}`, {
        version: 1,
        contexts: [context],
        images: [],
      }),
    ).toEqual([]);
  });
});
