import { expect, test } from 'bun:test';
import { renderToStaticMarkup } from 'react-dom/server';

import { WebSearchTarget } from '../src/renderer/features/chat/chat-tool-details';

test('web result links preserve their URL and escape provider labels', () => {
  const markup = renderToStaticMarkup(
    <WebSearchTarget value="https://example.com/docs" label="<img src=x onerror=alert(1)>" />,
  );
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
