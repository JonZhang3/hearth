import { expect, test } from 'bun:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { ChatActivitySchema } from '@hearth/contracts';
import { createInstance } from 'i18next';
import { I18nextProvider } from 'react-i18next';
import { TRANSLATION_CATALOGS } from '../src/i18n/resources';
import { ChatToolDetails, WebSearchTarget } from '../src/renderer/features/chat/chat-tool-details';

test('web result links reuse message link styling and escape provider labels', () => {
  const markup = renderToStaticMarkup(
    <WebSearchTarget value="https://example.com/docs" label="<img src=x onerror=alert(1)>" />,
  );
  expect(markup).toMatch(/class="[^"]*\bmarkdown-inline-link\b/);
  expect(markup).toContain('website-link-icon');
  expect(markup).toContain('href="https://example.com/docs"');
  expect(markup).toContain('&lt;img');
  expect(markup).not.toContain('<img src=x');
});

test('unsafe result addresses and opaque provider references stay noninteractive', () => {
  for (const value of ['javascript:alert(1)', 'file:///tmp/file', 'turn0view0']) {
    const markup = renderToStaticMarkup(<WebSearchTarget value={value} />);
    expect(markup).not.toContain('<a');
    expect(markup).toContain(value);
  }
});

test('historical web results render queries, titles and summaries without raw JSON', async () => {
  const i18n = createInstance();
  await i18n.init({
    lng: 'en',
    resources: TRANSLATION_CATALOGS,
    interpolation: { escapeValue: false },
  });
  const activity = ChatActivitySchema.parse({
    id: 'web',
    threadId: 'thread',
    kind: 'tool',
    eventType: 'item.completed',
    status: 'done',
    title: 'Searched',
    createdAt: '2026-10-15T00:00:00.000Z',
    updatedAt: '2026-10-15T00:00:00.000Z',
    payload: {
      toolName: 'webSearch',
      itemType: 'web-search',
      action: 'search',
      status: 'completed',
      data: {
        params: {
          item: {
            type: 'webSearch',
            query: 'search query',
            results: [
              {
                title: 'Result title',
                url: 'https://example.com',
                snippet: '<b>Literal summary</b>',
              },
            ],
          },
        },
      },
    },
  });
  const markup = renderToStaticMarkup(
    <I18nextProvider i18n={i18n}>
      <ChatToolDetails activity={activity} detail="" />
    </I18nextProvider>,
  );
  expect(markup).toContain('search query');
  expect(markup).toContain('Result title');
  expect(markup).toContain('&lt;b&gt;Literal summary&lt;/b&gt;');
  expect(markup).toContain('href="https://example.com"');
  expect(markup).not.toContain('"params"');
});
