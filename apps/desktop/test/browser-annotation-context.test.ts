import { describe, expect, test } from 'bun:test';
import { ChatDraftDocumentSchema, type BrowserAnnotation } from '@hearth/contracts';
import {
  createBrowserAnnotationChatContext,
  editBrowserAnnotationChatContext,
  browserAnnotationUrl,
  browserAnnotationSelectionForEdit,
  formatBrowserAnnotationsForAgent,
} from '../src/renderer/features/browser/browser-annotation-context';
import { resolveInlineRanges } from '../src/renderer/features/chat/chat-composer-document';

const annotation = {
  id: 'annotation-1',
  sourceTabId: 'browser-1',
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
    expect(edited.browserAnnotation?.sourceTabId).toBe('browser-1');
    expect(edited.browserAnnotation?.selection?.comment).toBe('Use less padding');
    expect(edited.browserAnnotation?.selection?.regions).toEqual(annotation.regions);
    expect(edited.text).toContain('Feedback: Use less padding');
    expect(edited.browserAnnotation?.pageUrl).toBe('https://example.com/page');
    expect(edited.text).toContain('Region 1: x=10, y=20, 100x80');
    expect(edited.text).not.toContain('Adjust spacing');
    expect(
      ChatDraftDocumentSchema.parse({ version: 1, contexts: [edited], images: [] }).contexts[0],
    ).toEqual(edited);
  });

  test('retains the selected DOM target without embedding screenshot bytes', () => {
    const selected = {
      ...annotation,
      elements: [
        {
          id: 'element-1',
          selector: 'div.card',
          domSelector: '#card',
          tagName: 'div',
          htmlPreview: '<div id="card"></div>',
          text: '',
          componentName: null,
          source: null,
          styles: '',
          rect: { x: 1, y: 2, width: 20, height: 10 },
        },
      ],
      regions: [],
      screenshot: {
        dataUrl: 'data:image/png;base64,YWJj',
        width: 100,
        height: 80,
        cropRect: { x: 0, y: 0, width: 100, height: 80 },
      },
    } satisfies BrowserAnnotation;
    const context = createBrowserAnnotationChatContext(selected);
    const parsed = ChatDraftDocumentSchema.parse({ version: 1, contexts: [context], images: [] });
    expect(parsed.contexts[0]?.browserAnnotation?.selection?.elements[0]?.domSelector).toBe(
      '#card',
    );
    expect(parsed.contexts[0]?.browserAnnotation?.selection).not.toHaveProperty('screenshot');
  });

  test('recovers an element selector from older Chat drafts on the same page', () => {
    const selected = {
      ...annotation,
      elements: [
        {
          id: 'element-1',
          selector: '#card',
          tagName: 'div',
          htmlPreview: '',
          text: 'Card',
          componentName: null,
          source: null,
          styles: '',
          rect: { x: 1, y: 2, width: 20, height: 10 },
        },
      ],
      regions: [],
    } satisfies BrowserAnnotation;
    const context = createBrowserAnnotationChatContext(selected);
    const legacy = {
      ...context,
      browserAnnotation: { ...context.browserAnnotation!, selection: undefined },
    };
    const restored = browserAnnotationSelectionForEdit(legacy, selected.pageUrl);
    expect(restored?.elements[0]?.selector).toBe('#card');
    expect(restored?.elements[0]?.rect).toEqual(selected.elements[0]?.rect);
    expect(browserAnnotationSelectionForEdit(legacy, 'https://example.com/other')).toBeNull();
  });

  test('uses the path in headings and strips query and fragment from the agent URL', () => {
    const page = {
      ...annotation,
      pageUrl: 'https://example.com:8443/page?token=secret#section',
      screenshot: {
        dataUrl: 'data:image/png;base64,YWJj',
        width: 1280,
        height: 720,
        cropRect: { x: 0, y: 0, width: 1280, height: 720 },
      },
    };
    expect(browserAnnotationUrl(page.pageUrl)).toBe('https://example.com:8443/page');
    expect(browserAnnotationUrl('https://user:secret@example.com/page')).toBe(
      'https://example.com/page',
    );
    const text = formatBrowserAnnotationsForAgent(
      [
        page,
        {
          ...page,
          id: 'annotation-2',
          comment: 'Move this',
          screenshot: {
            ...page.screenshot,
            width: 1024,
            height: 768,
          },
        },
      ],
      (index) => `[[SCREENSHOT_${index + 1}]]`,
    );
    expect(text).toContain('## Browser feedback: /page');
    expect(text).toContain('**URL:** https://example.com:8443/page');
    expect(text).toContain('**Browser tab id:** browser-1');
    expect(text).toContain('## Browser feedback: /page\n\n**URL:**');
    expect(text).toContain('### 2. region');
    expect(text).toContain(
      '**Viewport:** 1280x720\n**Screenshot:** [[SCREENSHOT_1]]\n\n**Feedback:**\n> Adjust spacing',
    );
    expect(text).toContain(
      '**Viewport:** 1024x768\n**Screenshot:** [[SCREENSHOT_2]]\n\n**Feedback:**\n> Move this',
    );
    expect(text).not.toContain('**Title:** Example\n**Viewport:**');
    expect(text.indexOf('[[SCREENSHOT_1]]')).toBeLessThan(text.indexOf('[[SCREENSHOT_2]]'));
    expect(text).not.toContain('secret');
    expect(text).not.toContain('#section');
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

  test('formats copied feedback as plain text without an unusable screenshot reference', () => {
    const screenshot = {
      dataUrl: 'data:image/png;base64,YWJj',
      width: 1,
      height: 1,
      cropRect: { x: 0, y: 0, width: 1, height: 1 },
    };
    const text = formatBrowserAnnotationsForAgent([
      { ...annotation, pageUrl: 'https://example.com/page?token=secret', screenshot },
      { ...annotation, id: 'annotation-2', comment: 'Second', screenshot },
    ]);
    expect(text).toContain('**URL:** https://example.com/page');
    expect(text).toContain('**Feedback:**\n> Second');
    expect(text).not.toContain('Screenshot:');
    expect(text).not.toContain('Viewport:');
    expect(text).not.toContain(screenshot.dataUrl);
    expect(text).not.toContain('secret');
  });

  test('formats element details and keeps feedback paragraphs within one annotation', () => {
    const selected = {
      ...annotation,
      comment: 'Tighten spacing.\n\n# Keep the button visible',
      elements: [
        {
          id: 'element-1',
          tagName: 'button',
          selector: 'button[data-label="Save `draft`"]',
          domSelector: 'main > button:nth-of-type(2)',
          htmlPreview: '',
          text: 'Save draft',
          componentName: 'SaveButton',
          source: { fileName: 'src/SaveButton.tsx', lineNumber: 42, columnNumber: 3 },
          styles:
            'className: primary\n\ncolor: rgb(255, 255, 255);\nposition: static;\nfont-size: 16px;\nbackground-image: url(https://example.com/private);',
          rect: { x: 12, y: 20, width: 100, height: 40 },
        },
      ],
      regions: [],
    } satisfies BrowserAnnotation;
    const text = formatBrowserAnnotationsForAgent([selected]);

    expect(text).toContain('### 1. SaveButton button "Save draft"');
    expect(text).toContain('**Selector:** ``button[data-label="Save `draft`"]``');
    expect(text).toContain('**Location:** `main > button:nth-of-type(2)`');
    expect(text).toContain('**Source:** src/SaveButton.tsx:42');
    expect(text).not.toContain('**Component:** SaveButton');
    expect(text).not.toContain('**Text:** Save draft');
    expect(text).toContain('**Classes:** `primary`');
    expect(text).toContain('**Computed styles:**\n- color: rgb(255, 255, 255)\n- font-size: 16px');
    expect(text).not.toContain('position: static');
    expect(text).not.toContain('private');
    expect(text).toContain('**Feedback:**\n> Tighten spacing.  \n>\n> # Keep the button visible');
    expect(text).not.toContain('\n# Keep the button visible');
  });

  test('separates screenshot fields from a preceding style list', () => {
    const selected = {
      ...annotation,
      screenshot: {
        dataUrl: 'data:image/png;base64,YWJj',
        width: 1280,
        height: 720,
        cropRect: { x: 0, y: 0, width: 1280, height: 720 },
      },
      elements: [
        {
          id: 'element-1',
          tagName: 'button',
          selector: '#save',
          htmlPreview: '',
          text: 'Save',
          componentName: null,
          source: null,
          styles: 'color: rgb(255, 255, 255);',
          rect: { x: 12, y: 20, width: 100, height: 40 },
        },
      ],
      regions: [],
    } satisfies BrowserAnnotation;
    const text = formatBrowserAnnotationsForAgent([selected], () => '/tmp/annotation.png');

    expect(text).toContain(
      '**Computed styles:**\n- color: rgb(255, 255, 255)\n\n**Viewport:** 1280x720\n**Screenshot:** /tmp/annotation.png',
    );
  });

  test('keeps detail that does not fit in the heading and identifies later elements', () => {
    const first = {
      id: 'element-1',
      tagName: 'button',
      selector: '#save',
      htmlPreview: '',
      text: 'Save this draft and continue editing it in the same workspace without closing the current page',
      componentName: 'SaveButton',
      source: null,
      styles: '',
      rect: { x: 12, y: 20, width: 100, height: 40 },
    };
    const second = { ...first, id: 'element-2', selector: '#cancel', text: 'Cancel' };
    const text = formatBrowserAnnotationsForAgent([{ ...annotation, elements: [first, second] }]);

    expect(text).toContain(`**Text:** ${first.text}`);
    expect(text).toContain('**Element 2:** button');
    expect(text).toContain('**Component:** SaveButton');
    expect(text).toContain('**Text:** Cancel');
  });

  test('separates annotations from different Browser tabs on the same page', () => {
    const text = formatBrowserAnnotationsForAgent([
      annotation,
      { ...annotation, id: 'annotation-2', sourceTabId: 'browser-2' },
    ]);
    expect(text.match(/## Browser feedback: \/page/g)).toHaveLength(2);
    expect(text).toContain('**Browser tab id:** browser-2');
  });
});
