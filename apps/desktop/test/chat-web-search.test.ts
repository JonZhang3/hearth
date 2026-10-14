import { describe, expect, test } from 'bun:test';
import { ChatActivitySchema } from '@hearth/contracts';
import { normalizeProviderWebSearch, webSearchUrl } from '@hearth/core';
import { resolveChatToolPresentation } from '../src/renderer/features/chat/chat-tool-presentation';

const item = {
  type: 'webSearch',
  query: 'first ...',
  action: { type: 'search', queries: ['first', 'second', 'first'] },
  results: [
    {
      title: '<script>literal title</script>',
      url: 'https://example.com/docs',
      snippet: 'A summary',
    },
  ],
};

describe('Web tool timeline data', () => {
  test('preserves full queries and result metadata instead of the abbreviated query', () => {
    expect(normalizeProviderWebSearch(item)).toEqual({
      operation: 'search',
      queries: ['first', 'second'],
      results: item.results,
    });
  });

  test('supports initial search items, page opens and in-page find', () => {
    expect(normalizeProviderWebSearch({ type: 'webSearch', query: 'fallback' })?.queries).toEqual([
      'fallback',
    ]);
    expect(
      normalizeProviderWebSearch({
        type: 'webSearch',
        action: { type: 'openPage', url: 'https://example.com' },
      }),
    ).toMatchObject({ operation: 'openPage', queries: [], url: 'https://example.com' });
    expect(
      normalizeProviderWebSearch({
        type: 'webSearch',
        action: { type: 'findInPage', url: 'turn0view0', pattern: 'needle' },
      }),
    ).toMatchObject({ operation: 'findInPage', url: 'turn0view0', pattern: 'needle' });
    expect(
      normalizeProviderWebSearch({
        type: 'webSearch',
        results: [null, 1, {}, { title: 'Title only' }],
      })?.results,
    ).toEqual([{ title: 'Title only' }]);
    expect(normalizeProviderWebSearch({ type: 'commandExecution' })).toBeUndefined();
  });

  test('recovers both persisted live-event and imported-history shapes without mutating them', () => {
    for (const data of [{ params: { item } }, { item }]) {
      const activity = ChatActivitySchema.parse({
        id: 'web-1',
        threadId: 'thread-1',
        kind: 'tool',
        eventType: 'item.completed',
        status: 'done',
        title: 'Searched the web',
        createdAt: '2026-10-15T00:00:00.000Z',
        updatedAt: '2026-10-15T00:00:00.000Z',
        payload: {
          toolName: 'webSearch',
          itemType: 'web-search',
          action: 'search',
          status: 'completed',
          data,
        },
      });
      expect(resolveChatToolPresentation(activity)?.webSearch?.queries).toEqual([
        'first',
        'second',
      ]);
      expect(activity.payload.webSearch).toBeUndefined();
      activity.payload.webSearch = { operation: 'search', queries: ['normalized'], results: [] };
      expect(resolveChatToolPresentation(activity)?.webSearch?.queries).toEqual(['normalized']);
    }
  });

  test('only makes credential-free HTTP(S) website addresses clickable', () => {
    expect(webSearchUrl('https://example.com/a?q=b')).toBe('https://example.com/a?q=b');
    for (const url of [
      'javascript:alert(1)',
      'file:///tmp/test',
      'data:text/html,test',
      'https://user:password@example.com',
      'turn0view0',
      'search terms',
    ]) {
      expect(webSearchUrl(url)).toBeUndefined();
    }
  });
});

test('empty native starts do not invent a search operation or target', () => {
  const started = normalizeProviderWebSearch({
    type: 'webSearch',
    query: '',
    action: { type: 'other' },
  });
  expect(started).toEqual({ operation: 'unknown', queries: [], results: [] });
  expect(normalizeProviderWebSearch({ type: 'webSearch' })).toEqual(started);
  const completed = normalizeProviderWebSearch({
    type: 'webSearch',
    query: 'https://www.google.com',
    action: { type: 'openPage', url: 'https://www.google.com' },
  });
  expect(completed).toMatchObject({ operation: 'openPage', url: 'https://www.google.com' });
});

test('page-find summaries do not mistake the search pattern for a URL', () => {
  const web = normalizeProviderWebSearch({
    type: 'webSearch',
    query: "'-c'",
    action: { type: 'findInPage', url: null, pattern: '-c' },
  });
  expect(web).toMatchObject({ operation: 'findInPage', pattern: '-c' });
  expect(web?.url).toBeUndefined();
});
