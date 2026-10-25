import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { ChatMarkdown } from '../src/renderer/features/chat/chat-markdown';
import { MarkdownPreview } from '../src/renderer/features/files/markdown-preview';
import '../src/renderer/index.css';

const root = createRoot(document.getElementById('root')!);
const calls = new Map<string, number>();
let resolveTitle: ((result: { title: string } | null) => void) | undefined;
const icon =
  'data:image/svg+xml;base64,' +
  btoa(
    '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16" fill="red"/></svg>',
  );
Object.assign(window, {
  hearth: {
    readWebsiteFavicon: async (origin: string, rejectedUrls: string[] = []) => {
      calls.set(origin, (calls.get(origin) ?? 0) + 1);
      if (origin === 'https://missing.example') return null;
      if (origin === 'https://queued.example' && (calls.get(origin) ?? 0) < 3)
        return { status: 'pending' };
      const url = `${origin}/favicon.ico`;
      if (origin === 'https://invalid.example' && rejectedUrls.includes(url)) return null;
      if (origin === 'https://corrupt.example' && rejectedUrls.includes(url))
        return { url: `${origin}/assets/icon.svg`, dataUrl: icon };
      return {
        url,
        dataUrl:
          origin === 'https://invalid.example' || origin === 'https://corrupt.example'
            ? 'data:image/png;base64,AAAA'
            : icon,
      };
    },
    readWebsiteTitle: () =>
      new Promise<{ title: string } | null>((resolve) => {
        resolveTitle = resolve;
      }),
  },
});
const onOpenFile = () => {};
const userDocument = { version: 1 as const, contexts: [], images: [] };
function render(content: string, user = false, streaming = !user) {
  flushSync(() =>
    root.render(
      <TooltipProvider>
        <ChatMarkdown
          content={content}
          streaming={streaming}
          codeBlockStateKey="favicon-fixture"
          document={user ? userDocument : undefined}
          onOpenFile={onOpenFile}
        />
      </TooltipProvider>,
    ),
  );
}
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
async function wait(check: () => boolean) {
  const deadline = Date.now() + 5000;
  while (!check()) {
    if (Date.now() > deadline) throw new Error('Favicon fixture timed out');
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
}
const image = () => document.querySelector<HTMLImageElement>('.website-link-icon img');

async function run() {
  // Streaming updates must preserve the image DOM node and never expose the fallback again.
  render('[Website](https://example.com) start');
  await wait(() => !!image()?.naturalWidth);
  const original = image();
  for (let index = 0; index < 20; index++) {
    render('[Website](https://example.com) start ' + index);
    assert(image() === original, 'Streaming update remounted the favicon');
    assert(!document.querySelector('.website-link-icon svg'), 'Streaming update exposed fallback');
  }
  render('[Website](https://example.com) complete', false, false);
  assert(image() === original, 'Completion remounted the favicon');

  // Virtualized messages and different roles must reuse an already decoded icon synchronously.
  flushSync(() => root.render(null));
  render('https://example.com/path?private=query', true);
  assert(!!image(), 'Remounted user message exposed fallback');
  render('https://example.com/path?private=query\nUpdated user content', true);
  assert(!!image(), 'User content update exposed fallback');
  await new Promise((resolve) => setTimeout(resolve, 20));
  assert(calls.get('https://example.com') === 1, 'Same origin fetched more than once');

  // File preview content changes must also retain its link image.
  const preview = (suffix: string) =>
    flushSync(() =>
      root.render(
        <MarkdownPreview
          workspaceId={WorkspaceIdSchema.parse('fixture')}
          relativePath="README.md"
          content={'[Website](https://example.com) ' + suffix}
        />,
      ),
    );
  preview('first');
  const previewImage = image();
  assert(previewImage, 'Markdown preview did not reuse decoded favicon');
  preview('second');
  assert(image() === previewImage, 'Markdown preview update remounted the favicon');

  for (const origin of ['https://missing.example', 'https://invalid.example']) {
    render(`[Website](${origin})`);
    await wait(() => calls.has(origin));
    await new Promise((resolve) => setTimeout(resolve, 30));
    assert(
      !image() && !!document.querySelector('.website-link-icon svg'),
      'Unavailable image lost fallback',
    );
    flushSync(() => root.render(null));
    render(`[Website](${origin})`);
    assert(!image(), 'Unavailable image retried on remount');
  }
  for (const origin of ['https://queued.example', 'https://corrupt.example']) {
    render(`[Website](${origin})`);
    await wait(() => !!image()?.naturalWidth);
    assert(
      !document.querySelector('.website-link-icon svg'),
      'Queued or alternative image retained fallback',
    );
    assert((calls.get(origin) ?? 0) >= 2, 'Did not exercise continuation');
  }
  render('[Website](https://example.com)');
  assert(image(), 'Switching origins retained a stale fallback');
  image()!.dispatchEvent(new Event('error'));
  await wait(() => !image());
  flushSync(() => root.render(null));
  render('[Website](https://example.com)');
  assert(
    !image() && !!document.querySelector('.website-link-icon svg'),
    'Failed image retried on remount',
  );
  assert(calls.get('https://example.com') === 1, 'Failed image triggered another bridge read');
  document.getElementById('root')!.style.width = '240px';
  for (const title of [
    null,
    'A long website title that should continue along the surrounding text and wrap naturally',
  ]) {
    const url = `https://example.com/long/path/with/many/segments/and-details?query=${title ? 'title' : 'missing'}`;
    render(`请查看 ${url} 然后继续。`, true);
    await wait(() => !!document.querySelector('[aria-busy="true"]'));
    const assertFlow = () => {
      const link = document.querySelector('.markdown-website-link')!;
      const paragraph = link.closest('p')!;
      const range = document.createRange();
      range.selectNodeContents(paragraph.firstChild!);
      const before = range.getBoundingClientRect();
      range.selectNodeContents(link.querySelector('.markdown-inline-link-label')!);
      const lines = [...range.getClientRects()].filter((rect) => rect.width > 0);
      assert(Math.abs(lines[0]!.top - before.top) < 1, 'Website label left the current text line');
      assert(new Set(lines.map((rect) => rect.top)).size > 1, 'Long website label did not wrap');
      assert(
        paragraph.scrollWidth <= paragraph.clientWidth,
        'Website label overflowed the message',
      );
      const icon = link.querySelector('.website-link-icon')!.getBoundingClientRect();
      assert(
        icon.top < lines[0]!.bottom && icon.bottom > lines[0]!.top,
        'Website icon left the first line',
      );
    };
    for (const size of [11, 14, 16]) {
      document.documentElement.style.setProperty('--ui-font-size', `${size}px`);
      await new Promise(requestAnimationFrame);
      assertFlow();
    }
    resolveTitle!(title ? { title } : null);
    await wait(() => !document.querySelector('[aria-busy="true"]'));
    await new Promise(requestAnimationFrame);
    assertFlow();
  }
  document.documentElement.style.removeProperty('--ui-font-size');
  console.log('WEBSITE_FAVICON:PASS ' + JSON.stringify(Object.fromEntries(calls)));
}
run().catch((error) => console.log('WEBSITE_FAVICON:FAIL ' + error.stack));
