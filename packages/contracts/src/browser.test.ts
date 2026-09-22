import { describe, expect, test } from 'bun:test';

import {
  BrowserAnnotationSchema,
  BrowserCaptureArtifactSchema,
  BrowserCaptureOptionsSchema,
  BrowserPickInputSchema,
} from './browser';

describe('Browser contracts', () => {
  test('keeps capture defaults backward compatible while exposing clipboard status', () => {
    expect(BrowserCaptureOptionsSchema.parse({})).toEqual({
      persist: true,
      copyToClipboard: false,
    });
    expect(
      BrowserCaptureArtifactSchema.parse({
        path: '/tmp/browser.png',
        dataUrl: 'data:image/png;base64,AA==',
        createdAt: new Date(0).toISOString(),
      }).clipboardCopied,
    ).toBeFalse();
  });

  test('validates structured multi-target annotations', () => {
    const result = BrowserAnnotationSchema.safeParse({
      id: 'annotation-1',
      pageUrl: 'https://example.com',
      pageTitle: 'Example',
      comment: 'Adjust spacing',
      elements: [],
      regions: [{ id: 'region-1', rect: { x: 10, y: 20, width: 100, height: 80 } }],
      strokes: [
        {
          id: 'stroke-1',
          color: '#2563eb',
          width: 4,
          points: [{ x: 12, y: 24 }],
          bounds: { x: 10, y: 20, width: 6, height: 8 },
        },
      ],
      styleChanges: [],
      screenshot: null,
      createdAt: new Date(0).toISOString(),
    });

    expect(result.success).toBeTrue();
  });

  test('starts annotation without page zoom or pixel ratio parameters', () => {
    const input = {
      tabId: 'browser-1',
      locale: 'zh-CN' as const,
      theme: { '--primary': 'oklch(0.553 0.195 38.402)' },
    };
    expect(BrowserPickInputSchema.parse(input)).toEqual(input);
  });
});
